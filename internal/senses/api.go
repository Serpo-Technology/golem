package senses

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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
	Channel    string
	URL        string
	Method     string
	Headers    map[string]string
	Fields     []string
	Poll       time.Duration
	Timeout    time.Duration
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
	ch := strings.TrimSpace(spec.Channel)
	if ch == "" {
		ch = "api"
	}
	poll := spec.Poll
	if poll <= 0 {
		poll = defaultAPIPoll
	}
	timeout := spec.Timeout
	if timeout <= 0 {
		timeout = defaultAPITimeout
	}
	method := strings.ToUpper(strings.TrimSpace(spec.Method))
	if method == "" {
		method = http.MethodGet
	}
	client := &http.Client{Timeout: timeout}

	pollOnce := func() {
		req, err := http.NewRequest(method, spec.URL, nil)
		if err != nil {
			emit(out, dropped, Observation{
				Channel: ch,
				Content: fmt.Sprintf("%s error=%s", ch, clipAPI(err.Error())),
				At:      time.Now(),
			})
			return
		}
		req.Header.Set("User-Agent", webUserAgent)
		req.Header.Set("Accept", "application/json, text/plain;q=0.5")
		for k, v := range spec.Headers {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			emit(out, dropped, Observation{
				Channel: ch,
				Content: fmt.Sprintf("%s error=%s", ch, clipAPI(err.Error())),
				At:      time.Now(),
			})
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, apiBodyCap))
		now := time.Now()
		for _, line := range ExtractJSONObservations(ch, resp.StatusCode, body, spec.Fields) {
			emit(out, dropped, Observation{Channel: ch, Content: line, At: now})
		}
	}

	pollOnce()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
			pollOnce()
		}
	}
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
