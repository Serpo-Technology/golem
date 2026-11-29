package senses

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// APISenseSpec configures one arbitrary HTTP/JSON API polled as a labeled
// sensory channel (service health checks, metrics endpoints, CI/build feeds).
// Every response reduces to normalized key=value observations so the daemon's
// Predictor and Calibrator learn baseline steady-state shapes and wake on
// status changes, error spikes, or missing fields.
type APISenseSpec struct {
	Name      string
	Channel   string
	URL       string
	Method    string
	Headers   map[string]string
	Fields    []string
	Poll      time.Duration
	Timeout   time.Duration
	DeltaOnly bool // suppress unchanged observations between polls
	Trusted   bool
}

// APISense implements Sense for a polled HTTP/JSON API endpoint.
type APISense struct {
	spec APISenseSpec
}

// NewAPISense constructs an APISense from spec.
func NewAPISense(spec APISenseSpec) *APISense {
	return &APISense{spec: spec}
}

func (a *APISense) Name() string {
	if strings.TrimSpace(a.spec.Name) != "" {
		return strings.TrimSpace(a.spec.Name)
	}
	return a.Channel()
}

func (a *APISense) Channel() string {
	if ch := strings.TrimSpace(a.spec.Channel); ch != "" {
		return ch
	}
	return "api"
}

func (a *APISense) Kind() string  { return "api-poll" }
func (a *APISense) Trusted() bool { return a.spec.Trusted }

// Start polls the configured HTTP endpoint until ctx is cancelled.
func (a *APISense) Start(ctx context.Context, emitFn func(Observation)) error {
	ch := a.Channel()
	poll := a.spec.Poll
	if poll <= 0 {
		poll = defaultAPIPoll
	}
	timeout := a.spec.Timeout
	if timeout <= 0 {
		timeout = defaultAPITimeout
	}
	method := strings.ToUpper(strings.TrimSpace(a.spec.Method))
	if method == "" {
		method = http.MethodGet
	}
	client := &http.Client{Timeout: timeout}
	lastSeen := map[string]bool{}

	pollOnce := func() {
		req, err := http.NewRequestWithContext(ctx, method, a.spec.URL, nil)
		if err != nil {
			emitFn(Observation{
				Channel: ch,
				Content: fmt.Sprintf("%s error=%s", ch, clipAPI(err.Error())),
				At:      time.Now(),
			})
			return
		}
		req.Header.Set("User-Agent", webUserAgent)
		req.Header.Set("Accept", "application/json, text/plain;q=0.5")
		for k, v := range a.spec.Headers {
			req.Header.Set(k, expandEnvValue(v))
		}
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			emitFn(Observation{
				Channel: ch,
				Content: fmt.Sprintf("%s error=%s", ch, clipAPI(err.Error())),
				At:      time.Now(),
			})
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, apiBodyCap))
		now := time.Now()
		lines := ExtractJSONObservations(ch, resp.StatusCode, body, a.spec.Fields)
		if !a.spec.DeltaOnly {
			for _, line := range lines {
				emitFn(Observation{Channel: ch, Content: line, At: now})
			}
			return
		}
		// DeltaOnly mode emits lines whose value changed since the previous poll,
		// always passing non-2xx status lines through so outages stay visible.
		nextSeen := make(map[string]bool, len(lines))
		for _, line := range lines {
			nextSeen[line] = true
			if resp.StatusCode >= 400 || resp.StatusCode < 100 || !lastSeen[line] {
				emitFn(Observation{Channel: ch, Content: line, At: now})
			}
		}
		lastSeen = nextSeen
	}

	pollOnce()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			pollOnce()
		}
	}
}

// expandEnvValue substitutes ${VAR} placeholders from the process environment
// so API tokens and webhook secrets never need to be stored in config files.
func expandEnvValue(s string) string {
	if !strings.Contains(s, "${") {
		return s
	}
	return os.Expand(s, os.Getenv)
}

const (
	defaultAPIPoll    = 60 * time.Second
	defaultAPITimeout = 10 * time.Second
	apiBodyCap        = 512 * 1024
	maxAPIFields      = 16
	apiLineCap        = 240
)

// APISensor polls one configured HTTP/JSON API endpoint on its poll interval
// and emits normalized observations onto out without ever blocking.
func APISensor(spec APISenseSpec, out chan Observation, stop <-chan struct{}, dropped *atomic.Int64) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-stop
		cancel()
	}()
	_ = NewAPISense(spec).Start(ctx, func(o Observation) {
		emit(out, dropped, o)
	})
}

// ExtractJSONObservations turns one HTTP response into concise, normalized
// sensory lines. Dotted field paths ("service.status", "metrics.queue") pick
// specific values; when fields is empty, sorted top-level JSON scalars are
// emitted up to maxAPIFields. Non-2xx responses always emit an explicit status
// line so outages spike surprise immediately.
func ExtractJSONObservations(channel string, statusCode int, body []byte, fields []string) []string {
	ch := strings.TrimSpace(channel)
	if ch == "" {
		ch = "api"
	}
	if statusCode >= 400 || statusCode < 100 {
		return []string{fmt.Sprintf("%s http_status=%d", ch, statusCode)}
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return []string{fmt.Sprintf("%s http_status=%d", ch, statusCode)}
	}

	var parsed any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		// Plain-text health endpoint (e.g. "ok" or "degraded").
		first := strings.SplitN(trimmed, "\n", 2)[0]
		return []string{fmt.Sprintf("%s http_status=%d body=%s", ch, statusCode, clipAPI(strings.TrimSpace(first)))}
	}

	if len(fields) > 0 {
		out := make([]string, 0, len(fields))
		for _, path := range fields {
			path = strings.TrimSpace(path)
			if path == "" {
				continue
			}
			val, ok := lookupJSONPath(parsed, path)
			if !ok {
				out = append(out, fmt.Sprintf("%s %s=missing", ch, path))
				continue
			}
			out = append(out, fmt.Sprintf("%s %s=%s", ch, path, formatJSONScalar(val)))
		}
		if len(out) > 0 {
			return out
		}
	}

	obj, ok := parsed.(map[string]any)
	if !ok {
		return []string{fmt.Sprintf("%s value=%s", ch, formatJSONScalar(parsed))}
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		val := obj[k]
		if _, isMap := val.(map[string]any); isMap {
			continue
		}
		if _, isSlice := val.([]any); isSlice {
			continue
		}
		out = append(out, fmt.Sprintf("%s %s=%s", ch, k, formatJSONScalar(val)))
		if len(out) >= maxAPIFields {
			break
		}
	}
	if len(out) == 0 {
		return []string{fmt.Sprintf("%s http_status=%d", ch, statusCode)}
	}
	return out
}

func lookupJSONPath(root any, path string) (any, bool) {
	cur := root
	for _, seg := range strings.Split(path, ".") {
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[seg]
			if !ok {
				return nil, false
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(seg)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false
			}
			cur = node[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

func formatJSONScalar(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case string:
		return clipAPI(strings.TrimSpace(x))
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return clipAPI(fmt.Sprint(x))
		}
		return clipAPI(string(b))
	}
}

func clipAPI(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > apiLineCap {
		return s[:apiLineCap]
	}
	return s
}
