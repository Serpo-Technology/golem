package senses

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// WebhookSenseSpec configures a local HTTP push receiver that turns incoming
// JSON or plain-text webhook payloads into normalized sensory Observations.
// Keep Listen bound to loopback (for example "127.0.0.1:7780") or behind an
// authenticated proxy, and set Secret (which supports ${ENV_VAR} expansion) so
// unauthenticated senders are rejected.
type WebhookSenseSpec struct {
	Name    string
	Channel string
	Listen  string
	Secret  string
	Fields  []string
	Trusted bool
}

// WebhookSense implements Sense for push-based external APIs and webhooks.
type WebhookSense struct {
	spec WebhookSenseSpec
	addr string
}

// NewWebhookSense constructs a WebhookSense for the given specification.
func NewWebhookSense(spec WebhookSenseSpec) *WebhookSense {
	return &WebhookSense{spec: spec}
}

func (w *WebhookSense) Name() string {
	if strings.TrimSpace(w.spec.Name) != "" {
		return strings.TrimSpace(w.spec.Name)
	}
	return "webhook:" + w.Channel()
}

func (w *WebhookSense) Channel() string {
	if ch := strings.TrimSpace(w.spec.Channel); ch != "" {
		return ch
	}
	return "webhook"
}

func (w *WebhookSense) Kind() string  { return "api-webhook" }
func (w *WebhookSense) Trusted() bool { return w.spec.Trusted }

// Addr returns the actual bound TCP address once Start has opened its listener.
func (w *WebhookSense) Addr() string { return w.addr }

// Start binds the HTTP listener and serves POST /sense or POST /sense/<channel>
// until ctx is cancelled.
func (w *WebhookSense) Start(ctx context.Context, emitFn func(Observation)) error {
	listen := strings.TrimSpace(w.spec.Listen)
	if listen == "" {
		return errors.New("webhook sense requires a listen address")
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	w.addr = ln.Addr().String()

	mux := http.NewServeMux()
	mux.HandleFunc("/sense", w.handle(emitFn))
	mux.HandleFunc("/sense/", w.handle(emitFn))

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (w *WebhookSense) handle(emitFn func(Observation)) http.HandlerFunc {
	secret := expandEnvValue(strings.TrimSpace(w.spec.Secret))
	defaultCh := w.Channel()
	return func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(rw, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if secret != "" {
			got := strings.TrimSpace(r.Header.Get("X-Sense-Secret"))
			if got == "" {
				auth := strings.TrimSpace(r.Header.Get("Authorization"))
				if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
					got = strings.TrimSpace(auth[7:])
				}
			}
			if subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
				http.Error(rw, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		ch := defaultCh
		if suffix := strings.Trim(strings.TrimPrefix(r.URL.Path, "/sense"), "/"); suffix != "" {
			ch = defaultCh + ":" + suffix
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, apiBodyCap))
		if err != nil {
			http.Error(rw, "read error", http.StatusBadRequest)
			return
		}
		lines := ExtractJSONObservations(ch, http.StatusOK, body, w.spec.Fields)
		now := time.Now()
		for _, line := range lines {
			emitFn(Observation{Channel: ch, Content: line, At: now})
		}
		rw.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(rw, `{"ok":true,"emitted":%d}`+"\n", len(lines))
	}
}
