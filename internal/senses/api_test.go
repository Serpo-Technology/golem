package senses

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func TestExtractJSONObservationsFieldsAndErrors(t *testing.T) {
	body := []byte(`{"status":"ok","metrics":{"error_rate":0.02,"queue":14},"nodes":[{"state":"ready"}]}`)

	got := ExtractJSONObservations("api:payments", 200, body, []string{"status", "metrics.queue", "nodes.0.state", "missing.key"})
	want := []string{
		"api:payments status=ok",
		"api:payments metrics.queue=14",
		"api:payments nodes.0.state=ready",
		"api:payments missing.key=missing",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractJSONObservations fields = %v, want %v", got, want)
	}

	// Default top-level scalar extraction when Fields is omitted.
	top := ExtractJSONObservations("api:ci", 200, []byte(`{"build":"green","duration":42,"nested":{"skip":true}}`), nil)
	wantTop := []string{"api:ci build=green", "api:ci duration=42"}
	if !reflect.DeepEqual(top, wantTop) {
		t.Fatalf("ExtractJSONObservations default = %v, want %v", top, wantTop)
	}

	// Non-2xx emits explicit status observation.
	errOut := ExtractJSONObservations("api:payments", 503, []byte(`{"error":"down"}`), []string{"status"})
	if !reflect.DeepEqual(errOut, []string{"api:payments http_status=503"}) {
		t.Fatalf("expected 503 status observation, got %v", errOut)
	}

	// Plain-text health endpoint fallback.
	plain := ExtractJSONObservations("api:health", 200, []byte("ok\nextra"), nil)
	if !reflect.DeepEqual(plain, []string{"api:health http_status=200 body=ok"}) {
		t.Fatalf("unexpected plain-text observation: %v", plain)
	}
}

func TestAPISensorPollsEndpointAndEmitsObservations(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Sense-Test") != "1" {
			http.Error(w, "missing header", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"service":"api","healthy":true}`))
	}))
	defer srv.Close()

	out := make(chan Observation, 8)
	stop := make(chan struct{})
	var dropped atomic.Int64

	go APISensor(APISenseSpec{
		Channel: "api:status",
		URL:     srv.URL,
		Headers: map[string]string{"X-Sense-Test": "1"},
		Fields:  []string{"service", "healthy"},
		Poll:    5 * time.Second,
		Timeout: 2 * time.Second,
	}, out, stop, &dropped)
	defer close(stop)

	var got []string
	deadline := time.After(2 * time.Second)
	for len(got) < 2 {
		select {
		case o := <-out:
			if o.Channel != "api:status" {
				t.Fatalf("unexpected channel %q", o.Channel)
			}
			got = append(got, o.Content)
		case <-deadline:
			t.Fatalf("timed out waiting for API observations, got %v", got)
		}
	}
	want := []string{"api:status service=api", "api:status healthy=true"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("API sensor emitted %v, want %v", got, want)
	}
}
