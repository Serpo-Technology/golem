package daemon

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"golem/internal/memory"
	"golem/internal/senses"
)

// groundCueAction binds a cue phrase to a shell action fragment in memory so
// decide(cue) returns that command with weight w.
func groundCueAction(t *testing.T, s *memory.Store, cue, cmd string, w float64) {
	t.Helper()
	now := time.Now()
	cueFrag := &memory.Fragment{
		Kind:     memory.KindEpisodic,
		Channel:  "ops",
		Content:  cue,
		Template: cue,
		Weight:   1.0,
		Time:     now,
	}
	if _, err := s.Encode(cueFrag); err != nil {
		t.Fatal(err)
	}
	actFrag := &memory.Fragment{
		Kind:     memory.KindEpisodic,
		Channel:  "shell",
		Content:  senses.ActionPrefix + cmd,
		Template: senses.ActionPrefix + cmd,
		Weight:   1.0,
		Time:     now,
	}
	if _, err := s.Encode(actFrag); err != nil {
		t.Fatal(err)
	}
	if err := s.LinkRel(cueFrag.ID, actFrag.ID, memory.RelTemporal, w); err != nil {
		t.Fatal(err)
	}
}

func TestMultiStepPlanExecutesInOrderWithPreconditionCheck(t *testing.T) {
	d, s := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf
	d.cfg.ExecuteEnabled = true
	d.cfg.ExecuteAllowlist = []string{"true", "echo"}

	say(t, d, "if the service is ready, drain connections, take service api offline, patch it, verify health, otherwise roll back the patch")

	groundCueAction(t, s, "the service is ready", "true", 0.9)
	groundCueAction(t, s, "drain connections", "echo drained", 0.9)
	groundCueAction(t, s, "take service api offline", "echo offline", 0.9)
	groundCueAction(t, s, "patch service api", "echo patched", 0.9)
	groundCueAction(t, s, "verify health", "echo healthy", 0.9)
	groundCueAction(t, s, "roll back patch", "echo rolled-back", 0.9)

	procs := d.RecallProcedures("service api")
	if len(procs) != 1 {
		t.Fatalf("expected 1 stored procedure, got %d", len(procs))
	}
	plan := d.compileOperationalPlan(procs[0], false)
	if plan.Conflict || plan.Blocked || plan.Ungrounded {
		t.Fatalf("expected clean compiled plan, got %+v", plan)
	}
	res := d.executeOperationalPlan(plan)
	if !res.OK || res.Skipped || res.RollbackRan {
		t.Fatalf("expected clean successful execution, got %+v", res)
	}
	if len(res.StepResults) != 4 {
		t.Fatalf("expected 4 executed steps, got %d", len(res.StepResults))
	}
	wantOuts := []string{"ok: drained", "ok: offline", "ok: patched", "ok: healthy"}
	for i, w := range wantOuts {
		if res.StepResults[i].Outcome != w {
			t.Fatalf("step %d outcome = %q, want %q", i, res.StepResults[i].Outcome, w)
		}
	}
	if kind := d.epistemicKindOf(procs[0].RootID); kind != EpistemicExecuted {
		t.Fatalf("executed procedure should be tagged %q, got %q", EpistemicExecuted, kind)
	}

	// Conversational trigger by the architect works end-to-end.
	resp := say(t, d, "run procedure for service api")
	if !strings.Contains(resp.Say, "Completed 4 steps") {
		t.Fatalf("unexpected conversational run reply: %q", resp.Say)
	}
}

func TestMultiStepPlanSkipsWhenPreconditionNotMet(t *testing.T) {
	d, s := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf
	d.cfg.ExecuteEnabled = true
	d.cfg.ExecuteAllowlist = []string{"false", "true", "echo"}

	// "if" guard fails -> must skip all mutating steps.
	say(t, d, "if the disk is full, drain connections, restart nginx")
	groundCueAction(t, s, "the disk is full", "false", 0.9)
	groundCueAction(t, s, "drain connections", "echo drain", 0.9)
	groundCueAction(t, s, "restart nginx", "echo restart", 0.9)

	procs := d.RecallProcedures("nginx")
	if len(procs) != 1 {
		t.Fatalf("expected 1 procedure, got %d", len(procs))
	}
	res := d.executeOperationalPlan(d.compileOperationalPlan(procs[0], false))
	if !res.OK || !res.Skipped || len(res.StepResults) != 0 {
		t.Fatalf("expected skipped plan with 0 steps run, got %+v", res)
	}

	// "unless" guard holds (true) -> must skip action too.
	say(t, d, "unless the worker is healthy, alert the operator")
	groundCueAction(t, s, "the worker is healthy", "true", 0.9)
	groundCueAction(t, s, "alert operator", "echo alerted", 0.9)

	uProcs := d.RecallProcedures("worker")
	if len(uProcs) != 1 {
		t.Fatalf("expected 1 unless procedure, got %d", len(uProcs))
	}
	uRes := d.executeOperationalPlan(d.compileOperationalPlan(uProcs[0], false))
	if !uRes.OK || !uRes.Skipped || len(uRes.StepResults) != 0 {
		t.Fatalf("expected unless guard to skip when healthy, got %+v", uRes)
	}
}

func TestMultiStepPlanRollsBackOnStepFailure(t *testing.T) {
	d, s := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf
	d.cfg.ExecuteEnabled = true
	d.cfg.ExecuteAllowlist = []string{"echo", "false"}

	say(t, d, "drain connections, patch api, verify health, announce ready, otherwise roll back the patch")
	groundCueAction(t, s, "drain connections", "echo drained", 0.9)
	groundCueAction(t, s, "patch api", "echo patched", 0.9)
	groundCueAction(t, s, "verify health", "false", 0.9)
	groundCueAction(t, s, "announce ready", "echo ready", 0.9)
	groundCueAction(t, s, "roll back patch", "echo rolled-back", 0.9)

	procs := d.RecallProcedures("patch api")
	if len(procs) != 1 {
		t.Fatalf("expected 1 procedure, got %d", len(procs))
	}
	res := d.executeOperationalPlan(d.compileOperationalPlan(procs[0], false))
	if res.OK {
		t.Fatal("expected failed plan when verify step fails")
	}
	if res.FailedStep != 2 || len(res.StepResults) != 3 {
		t.Fatalf("expected halt at step index 2 (3 steps attempted, step 4 skipped), got failed=%d len=%d",
			res.FailedStep, len(res.StepResults))
	}
	if !res.RollbackRan || !res.RollbackOK || res.RollbackOut != "ok: rolled-back" {
		t.Fatalf("expected automatic rollback to succeed, got ran=%v ok=%v out=%q",
			res.RollbackRan, res.RollbackOK, res.RollbackOut)
	}
}

func TestMultiStepPlanACCConflictVetoPauses(t *testing.T) {
	d, s := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf
	d.cfg.ExecuteEnabled = true
	d.cfg.ExecuteAllowlist = []string{"echo"}

	say(t, d, "drain connections, restart api")
	groundCueAction(t, s, "drain connections", "echo drained", 0.9)
	// Two competing equally weighted commands for step 2 -> ACC conflict veto!
	groundCueAction(t, s, "restart api", "echo restart-graceful", 0.8)
	groundCueAction(t, s, "restart api", "echo restart-force", 0.8)

	procs := d.RecallProcedures("restart api")
	plan := d.compileOperationalPlan(procs[0], false)
	if !plan.Conflict || !strings.Contains(plan.Question, "ambiguous") {
		t.Fatalf("expected ACC conflict veto on ambiguous step, got %+v", plan)
	}
	res := d.executeOperationalPlan(plan)
	if !res.Vetoed || len(res.StepResults) != 0 {
		t.Fatalf("vetoed plan must not execute any step, got %+v", res)
	}
}

func TestMultiStepPlanEnforcesPolicyClaimsAndAuthority(t *testing.T) {
	d, s := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf
	d.cfg.ExecuteEnabled = true
	d.cfg.ExecuteAllowlist = []string{"echo", "rm -rf"} // denylist must still veto rm -rf

	say(t, d, "drain connections, wipe disk")
	groundCueAction(t, s, "drain connections", "echo drained", 0.9)
	groundCueAction(t, s, "wipe disk", "rm -rf /tmp/golem-never", 0.9)

	procs := d.RecallProcedures("wipe disk")
	res := d.executeOperationalPlan(d.compileOperationalPlan(procs[0], false))
	if !res.Blocked || !strings.Contains(res.Message, "denylisted") || len(res.StepResults) != 0 {
		t.Fatalf("denylisted step must block entire plan before step 0, got %+v", res)
	}

	// Unallowlisted step also blocks before step 0.
	say(t, d, "drain connections, restart worker")
	groundCueAction(t, s, "restart worker", "printf hi", 0.9)
	wProcs := d.RecallProcedures("restart worker")
	wRes := d.executeOperationalPlan(d.compileOperationalPlan(wProcs[0], false))
	if !wRes.Blocked || !strings.Contains(wRes.Message, "not allowlisted") || len(wRes.StepResults) != 0 {
		t.Fatalf("unallowlisted step must block entire plan, got %+v", wRes)
	}

	// Conflicting effector claim defers execution cleanly.
	d.cfg.ExecuteAllowlist = []string{"echo"}
	say(t, d, "drain connections, touch lockfile")
	groundCueAction(t, s, "touch lockfile", "echo ok > /tmp/golem-plan-claim-test", 0.9)
	lProcs := d.RecallProcedures("touch lockfile")
	lPlan := d.compileOperationalPlan(lProcs[0], false)
	d.running = map[uint64]*actionRun{
		1: {cmd: "busy", claims: lPlan.Claims},
	}
	busyRes := d.executeOperationalPlan(lPlan)
	if !busyRes.Busy || len(busyRes.StepResults) != 0 {
		t.Fatalf("busy effector claim must defer plan, got %+v", busyRes)
	}
	d.running = nil

	// Untrusted --source peer cannot trigger procedure execution.
	peerResp := sayAs(t, d, "peer_x", "run procedure for wipe disk")
	if !strings.Contains(strings.ToLower(peerResp.Say), "only the architect") {
		t.Fatalf("peer must be refused from running procedures, got %q", peerResp.Say)
	}
}
