package senses

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestRegistryRunsAPISenseWithEnvAndDeltaOnly(t *testing.T) {
	t.Setenv("GOLEM_TEST_API_TOKEN", "secret-token-42")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-token-42" {
			http.Error(w, "bad token", http.StatusUnauthorized)
			return
		}
		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n <= 2 {
			_, _ = w.Write([]byte(`{"state":"green","queue":2}`))
		} else {
			_, _ = w.Write([]byte(`{"state":"degraded","queue":2}`))
		}
	}))
	defer srv.Close()

	reg := NewRegistry()
	reg.Register(NewAPISense(APISenseSpec{
		Name:      "ci-health",
		Channel:   "api:ci",
		URL:       srv.URL,
		Headers:   map[string]string{"Authorization": "Bearer ${GOLEM_TEST_API_TOKEN}"},
		Fields:    []string{"state", "queue"},
		Poll:      25 * time.Millisecond,
		Timeout:   2 * time.Second,
		DeltaOnly: true,
		Trusted:   false,
	}))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(chan Observation, 16)
	reg.StartAll(ctx, out, nil)

	var got []string
	deadline := time.After(2 * time.Second)
	for len(got) < 3 {
		select {
		case o := <-out:
			got = append(got, o.Content)
		case <-deadline:
			t.Fatalf("timed out waiting for delta observations, got %v", got)
		}
	}
	// Poll 1 emits state=green and queue=2; poll 2 is identical so suppressed;
	// poll 3 changes only state=degraded, so only that third line emits.
	if got[0] != "api:ci state=green" || got[1] != "api:ci queue=2" || got[2] != "api:ci state=degraded" {
		t.Fatalf("unexpected delta sequence: %v", got)
	}

	snap := reg.Snapshot()
	if len(snap) != 1 || snap[0].Name != "ci-health" || snap[0].Kind != "api-poll" || snap[0].Emitted < 3 {
		t.Fatalf("unexpected registry snapshot: %+v", snap)
	}
}

func TestWebhookSenseAuthenticatesAndEmits(t *testing.T) {
	t.Setenv("GOLEM_TEST_WEBHOOK_SECRET", "hook-secret-9")
	wh := NewWebhookSense(WebhookSenseSpec{
		Name:    "deploy-hook",
		Channel: "hook:deploy",
		Listen:  "127.0.0.1:0",
		Secret:  "${GOLEM_TEST_WEBHOOK_SECRET}",
		Fields:  []string{"service", "status"},
		Trusted: false,
	})
	reg := NewRegistry()
	reg.Register(wh)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(chan Observation, 8)
	reg.StartAll(ctx, out, nil)

	// Wait briefly for listener to bind.
	deadline := time.Now().Add(2 * time.Second)
	for wh.Addr() == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if wh.Addr() == "" {
		t.Fatalf("webhook sense did not bind listener")
	}

	// Unauthenticated request is rejected.
	resp, err := http.Post("http://"+wh.Addr()+"/sense/ci", "application/json", bytes.NewBufferString(`{"service":"web","status":"ok"}`))
	if err != nil {
		t.Fatalf("unauth post failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing secret, got %d", resp.StatusCode)
	}

	// Authenticated request emits observations on channel hook:deploy:ci.
	req, _ := http.NewRequest(http.MethodPost, "http://"+wh.Addr()+"/sense/ci", bytes.NewBufferString(`{"service":"web","status":"failed"}`))
	req.Header.Set("Authorization", "Bearer hook-secret-9")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("auth post failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for valid secret, got %d", resp.StatusCode)
	}

	var got []Observation
	timer := time.After(2 * time.Second)
	for len(got) < 2 {
		select {
		case o := <-out:
			got = append(got, o)
		case <-timer:
			t.Fatalf("timed out waiting for webhook observations, got %v", got)
		}
	}
	if got[0].Channel != "hook:deploy:ci" || got[0].Content != "hook:deploy:ci service=web" ||
		got[1].Content != "hook:deploy:ci status=failed" {
		t.Fatalf("unexpected webhook observations: %+v", got)
	}
}
