package daemon

import (
	"bytes"
	"strings"
	"testing"

	"golem/internal/memory"
)

func TestProcedureGraphStorageAndSleepSurvival(t *testing.T) {
	d, s := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf

	resp := say(t, d, "if the disk is full, drain connections, take service api offline, patch it, verify health, otherwise roll back the patch")
	if !resp.OK {
		t.Fatalf("teaching procedure failed: %+v", resp)
	}

	// Verify auditable graph edges exist right after teaching.
	stepEdges, err := s.LinksByRel(memory.RelStep)
	if err != nil || len(stepEdges) != 4 {
		t.Fatalf("expected 4 RelStep edges, got %d (err=%v)", len(stepEdges), err)
	}
	condEdges, err := s.LinksByRel(memory.RelPrecondition)
	if err != nil || len(condEdges) != 1 {
		t.Fatalf("expected 1 RelPrecondition edge, got %d (err=%v)", len(condEdges), err)
	}
	fbEdges, err := s.LinksByRel(memory.RelFallback)
	if err != nil || len(fbEdges) != 1 {
		t.Fatalf("expected 1 RelFallback edge, got %d (err=%v)", len(fbEdges), err)
	}

	// Run 60 nights of consolidated sleep with no rehearsal.
	for i := 0; i < 60; i++ {
		d.sleepCycle()
	}

	// Verify graph structure survived 60 nights intact.
	procs := d.RecallProcedures("service api")
	if len(procs) != 1 {
		t.Fatalf("expected 1 recalled procedure after 60 nights, got %d", len(procs))
	}
	p := procs[0]
	if !strings.Contains(p.Condition, "disk is full") {
		t.Fatalf("condition lost after sleep: %q", p.Condition)
	}
	wantSteps := []string{
		"drain connections",
		"take service api offline",
		"patch service api",
		"verify health",
	}
	if len(p.Steps) != len(wantSteps) {
		t.Fatalf("steps after 60 nights = %v, want %v", p.Steps, wantSteps)
	}
	for i, w := range wantSteps {
		if p.Steps[i] != w {
			t.Fatalf("step %d = %q, want %q", i, p.Steps[i], w)
		}
	}
	if !strings.Contains(p.Fallback, "roll back") {
		t.Fatalf("fallback lost after sleep: %q", p.Fallback)
	}

	// Conversational recall by condition and by target/action.
	byCond := say(t, d, "what do you do if the disk is full?")
	if !strings.Contains(byCond.Say, "drain connections") ||
		!strings.Contains(byCond.Say, "patch service api") ||
		!strings.Contains(byCond.Say, "otherwise roll back") {
		t.Fatalf("unexpected recall by condition: %q", byCond.Say)
	}

	byHow := say(t, d, "how do you patch service api?")
	if !strings.Contains(byHow.Say, "take service api offline") ||
		!strings.Contains(byHow.Say, "verify health") {
		t.Fatalf("unexpected recall by target: %q", byHow.Say)
	}
}

func TestProcedureUnlessAndEffectRecall(t *testing.T) {
	d, _ := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf

	say(t, d, "unless the service is healthy, alert the operator")
	say(t, d, "the cache is stale, so rebuild the index")

	for i := 0; i < 20; i++ {
		d.sleepCycle()
	}

	unlessProcs := d.RecallProcedures("service healthy")
	if len(unlessProcs) != 1 || !unlessProcs[0].Unless {
		t.Fatalf("expected stored unless rule after sleep, got %+v", unlessProcs)
	}
	ans := say(t, d, "what do you do when the service is healthy?")
	if !strings.HasPrefix(ans.Say, "Unless ") || !strings.Contains(ans.Say, "alert operator") {
		t.Fatalf("unexpected unless recall: %q", ans.Say)
	}

	effectProcs := d.RecallProcedures("rebuild index")
	if len(effectProcs) != 1 || !effectProcs[0].Effect {
		t.Fatalf("expected stored effect rule after sleep, got %+v", effectProcs)
	}
	how := say(t, d, "how do you rebuild the index?")
	if !strings.Contains(how.Say, "therefore") || !strings.Contains(how.Say, "rebuild index") {
		t.Fatalf("unexpected effect recall: %q", how.Say)
	}
}

func TestProcedureRecallDeclinesUnknown(t *testing.T) {
	d, _ := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf

	say(t, d, "drain connections, restart nginx")

	ans := say(t, d, "how do you fly a submarine?")
	if !strings.Contains(strings.ToLower(ans.Say), "do not know") {
		t.Fatalf("expected honest ignorance for unknown procedure, got %q", ans.Say)
	}
}
