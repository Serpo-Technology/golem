package grammar

import (
	"strings"
	"testing"

	"golem/internal/limbic"
)

func TestCompoundMultiStepProcedure(t *testing.T) {
	p := Builtin()
	f := p.ParseHint("drain connections, take service api offline, patch it, verify health", "en", nil)
	if !f.IsCompound() {
		t.Fatalf("expected compound frame, got %+v", f)
	}
	if f.Clause != ClauseSequence {
		t.Fatalf("clause = %q, want %q", f.Clause, ClauseSequence)
	}
	if f.Force != ForceCommand {
		t.Fatalf("force = %q, want %q", f.Force, ForceCommand)
	}
	if len(f.Steps) != 4 {
		t.Fatalf("got %d steps, want 4: %+v", len(f.Steps), f.Steps)
	}
	if got := f.Steps[0].Action.Phrase; got != "drain" {
		t.Fatalf("step 0 action = %q, want drain", got)
	}
	if got := f.Steps[0].Target.Phrase; got != "connections" {
		t.Fatalf("step 0 target = %q, want connections", got)
	}
	if got := f.Steps[1].Action.Phrase; got != "take offline" {
		t.Fatalf("step 1 action = %q, want 'take offline'", got)
	}
	if got := f.Steps[1].Target.Phrase; got != "service api" {
		t.Fatalf("step 1 target = %q, want 'service api'", got)
	}
	// Step 2 ("patch it") must resolve the pronoun to step 1's target entity.
	if got := f.Steps[2].Action.Phrase; got != "patch" {
		t.Fatalf("step 2 action = %q, want patch", got)
	}
	if got := f.Steps[2].Target.Phrase; got != "service api" {
		t.Fatalf("step 2 target = %q, want 'service api' via anaphora", got)
	}
	if got := f.Steps[3].Action.Phrase; got != "verify" {
		t.Fatalf("step 3 action = %q, want verify", got)
	}
	if got := f.Steps[3].Target.Phrase; got != "health" {
		t.Fatalf("step 3 target = %q, want health", got)
	}

	got := Realize(f, limbic.State{})
	want := "Drain connections, then take service api offline, then patch service api, then verify health."
	if got != want {
		t.Fatalf("Realize = %q, want %q", got, want)
	}
}

func TestCompoundConditionalAndFallback(t *testing.T) {
	p := Builtin()
	f := p.ParseHint("if the disk is full, drain connections and restart nginx, otherwise alert operator", "en", nil)
	if !f.IsCompound() {
		t.Fatalf("expected compound frame, got %+v", f)
	}
	if f.Cond == nil || !strings.Contains(f.Cond.Raw, "disk is full") {
		t.Fatalf("expected disk-is-full condition, got %+v", f.Cond)
	}
	if f.Unless {
		t.Fatalf("expected Unless=false for 'if'")
	}
	if len(f.Steps) != 2 {
		t.Fatalf("expected 2 nested steps, got %d: %+v", len(f.Steps), f.Steps)
	}
	if f.Fallback == nil || f.Fallback.Action.Phrase != "alert" || f.Fallback.Target.Phrase != "operator" {
		t.Fatalf("expected fallback 'alert operator', got %+v", f.Fallback)
	}
	got := Realize(f, limbic.State{})
	if !strings.HasPrefix(got, "If ") || !strings.Contains(got, "drain connections") ||
		!strings.Contains(got, "restart nginx") || !strings.Contains(got, "otherwise alert operator") {
		t.Fatalf("unexpected realized conditional+fallback: %q", got)
	}

	u := p.ParseHint("unless the service is healthy, alert the operator", "en", nil)
	if !u.IsCompound() || u.Cond == nil || !u.Unless {
		t.Fatalf("expected unless conditional, got %+v", u)
	}
	gotU := Realize(u, limbic.State{})
	if !strings.HasPrefix(gotU, "Unless ") || !strings.Contains(gotU, "alert operator") {
		t.Fatalf("unexpected realized unless: %q", gotU)
	}
}

func TestCompoundTurkishConditional(t *testing.T) {
	p := Builtin()
	f := p.ParseHint("eğer disk dolu, nginx yeniden başlat", "tr", nil)
	if !f.IsCompound() || f.Cond == nil {
		t.Fatalf("expected Turkish conditional frame, got %+v", f)
	}
	f.Lang = "tr"
	got := Realize(f, limbic.State{})
	if !strings.HasPrefix(got, "Eğer ") {
		t.Fatalf("expected Turkish realization starting with 'Eğer ', got %q", got)
	}
}

func TestCompoundCauseAndEffect(t *testing.T) {
	p := Builtin()
	c := p.ParseHint("the service crashed because the disk is full", "en", nil)
	if !c.IsCompound() || c.Clause != ClauseCause || c.Cause == nil {
		t.Fatalf("expected causal compound frame, got %+v", c)
	}
	gotC := Realize(c, limbic.State{})
	if !strings.Contains(gotC, "because") {
		t.Fatalf("expected 'because' in causal realization, got %q", gotC)
	}

	e := p.ParseHint("the disk is full, so restart nginx", "en", nil)
	if !e.IsCompound() || e.Clause != ClauseEffect || e.Cause == nil {
		t.Fatalf("expected effect compound frame, got %+v", e)
	}
	if e.Action.Phrase != "restart" || e.Target.Phrase != "nginx" {
		t.Fatalf("expected effect action 'restart' target 'nginx', got %+v", e)
	}
	gotE := Realize(e, limbic.State{})
	if !strings.Contains(gotE, "therefore") || !strings.Contains(gotE, "restart nginx") {
		t.Fatalf("unexpected effect realization: %q", gotE)
	}
}

func TestCompoundSingleClauseGuards(t *testing.T) {
	p := Builtin()
	cases := []struct {
		lang string
		text string
	}{
		{"en", "if so"},
		{"en", "what else"},
		{"en", "and then"},
		{"en", "No, the dog chased the rabbit"},
		{"en", "a cat, a dog"},
		{"en", "the number if the number is above the count else the count"},
		{"en", "suppose the wolf chased the cat"},
		{"tr", "make test'ten sonra ne gelir"},
	}
	for _, tc := range cases {
		f := p.ParseHint(tc.text, tc.lang, nil)
		if f.IsCompound() {
			t.Errorf("%q (%s) must stay single-clause, got compound %+v", tc.text, tc.lang, f)
		}
	}
}
