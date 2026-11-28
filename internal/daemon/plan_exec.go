package daemon

import (
	"fmt"
	"strings"
	"time"

	"golem/internal/events"
	"golem/internal/grammar"
	"golem/internal/memory"
	"golem/internal/pipeline"
)

// Verified multi-step operational execution.
//
// Builds directly on graph-stored procedures (procedure.go) and single-step
// basal-ganglia decisions (decision.go) + policy gates (execute.go):
//   precondition check -> ordered steps -> verify -> rollback on failure
//
// Before any command executes, every step (including precondition check and
// fallback/rollback) is resolved through decide() and gated by:
//   1. ACC conflict veto (any ambiguous step pauses the entire plan and asks)
//   2. Groundedness (any ungrounded step admits ignorance instead of guessing)
//   3. Policy gates (ExecuteEnabled, destructive denylist, per-stage allowlist)
//   4. Optional graduation gate (for autonomous runs without direct command)
//   5. Effector claims (atomic union of pipeline claims held across the plan)

// PlanStep is one resolved operational command inside a multi-step plan.
type PlanStep struct {
	Cue     string
	Command string
	Status  string
	Allowed bool
	Reason  string
	Claims  []string
}

// OperationalPlan is a compiled, pre-flighted multi-step execution plan
// derived from a graph-stored procedure.
type OperationalPlan struct {
	Procedure     StoredProcedure
	Check         *PlanStep
	Steps         []PlanStep
	Rollback      *PlanStep
	Claims        []string
	Conflict      bool
	Question      string
	Ungrounded    bool
	MissingStep   string
	NeedsApproval bool
	ApprovalStep  string
	Blocked       bool
	BlockReason   string
	BlockCommand  string
}

// StepOutcome records the execution result of one step in an OperationalPlan.
type StepOutcome struct {
	Cue     string
	Command string
	Ran     bool
	OK      bool
	Outcome string
}

// PlanResult summarizes one execution (or pre-flight block/veto) of an
// OperationalPlan.
type PlanResult struct {
	OK          bool
	Skipped     bool
	Vetoed      bool
	Blocked     bool
	Busy        bool
	CheckResult *StepOutcome
	StepResults []StepOutcome
	FailedStep  int
	RollbackRan bool
	RollbackOK  bool
	RollbackOut string
	Message     string
}

// compileOperationalPlan resolves every clause of a StoredProcedure through
// decide() and mayExecute(), collecting effector claims and surfacing any ACC
// conflict, ungrounded step, graduation gap, or policy block up front.
func (d *Daemon) compileOperationalPlan(proc StoredProcedure, requireGraduated bool) OperationalPlan {
	plan := OperationalPlan{Procedure: proc}
	claimSeen := map[string]bool{}
	addClaims := func(cs []string) {
		for _, c := range cs {
			if !claimSeen[c] {
				claimSeen[c] = true
				plan.Claims = append(plan.Claims, c)
			}
		}
	}

	resolveOne := func(cue string, required bool) (*PlanStep, bool) {
		dec, err := d.decide(cue)
		if err != nil {
			plan.Blocked = true
			plan.BlockReason = err.Error()
			return nil, false
		}
		if dec.Conflict {
			plan.Conflict = true
			plan.Question = dec.Question
			return nil, false
		}
		if dec.Proposed == nil {
			if required {
				plan.Ungrounded = true
				plan.MissingStep = cue
			}
			return nil, false
		}
		cmd := dec.Proposed.Command
		allowed, reason := d.mayExecute(cmd)
		if requireGraduated && dec.Status != memory.HabitGraduated {
			plan.NeedsApproval = true
			plan.ApprovalStep = cue
		}
		if !allowed && !plan.Blocked {
			plan.Blocked = true
			plan.BlockReason = reason
			plan.BlockCommand = cmd
		}
		claims := pipeline.ClaimsOf(cmd)
		addClaims(claims)
		return &PlanStep{
			Cue:     cue,
			Command: cmd,
			Status:  dec.Status,
			Allowed: allowed,
			Reason:  reason,
			Claims:  claims,
		}, true
	}

	// 1. Optional precondition check (only required to be grounded if a check
	// command exists; an ungrounded prose condition still lets explicit runs
	// note it, while a grounded check is enforced before any mutating step).
	if proc.Condition != "" {
		if st, ok := resolveOne(proc.Condition, false); ok {
			plan.Check = st
		} else if plan.Conflict || plan.Blocked {
			return plan
		}
	}

	// 2. Every ordered step must be grounded, unambiguous, and policy-cleared.
	if len(proc.Steps) == 0 {
		plan.Ungrounded = true
		plan.MissingStep = proc.Raw
		return plan
	}
	for _, stepCue := range proc.Steps {
		st, ok := resolveOne(stepCue, true)
		if !ok {
			return plan
		}
		plan.Steps = append(plan.Steps, *st)
	}

	// 3. Optional fallback / rollback branch.
	if proc.Fallback != "" {
		if st, ok := resolveOne(proc.Fallback, false); ok {
			plan.Rollback = st
		}
	}
	return plan
}

// executeOperationalPlan runs a compiled multi-step OperationalPlan under
// effector claims, checking the precondition first, stopping immediately on
// any failed step, and running the rollback branch automatically if available.
func (d *Daemon) executeOperationalPlan(plan OperationalPlan) PlanResult {
	now := time.Now()
	cueLabel := plan.Procedure.Raw
	if cueLabel == "" && len(plan.Steps) > 0 {
		cueLabel = plan.Steps[0].Cue
	}

	// Pre-flight gates: never execute a single command if any gate fails.
	if plan.Conflict {
		d.event(events.Event{Ev: "plan_veto", Cue: cueLabel, Outcome: plan.Question})
		_ = d.store.Audit(now.Unix(), "plan_veto", cueLabel, plan.Question)
		return PlanResult{Vetoed: true, Message: plan.Question}
	}
	if plan.Ungrounded {
		msg := fmt.Sprintf("I do not know how to run %q yet.", plan.MissingStep)
		_ = d.store.Audit(now.Unix(), "plan_ungrounded", cueLabel, msg)
		return PlanResult{Blocked: true, Message: msg}
	}
	if plan.NeedsApproval {
		msg := fmt.Sprintf("Step %q is not graduated yet; operator approval required.", plan.ApprovalStep)
		_ = d.store.Audit(now.Unix(), "plan_approval", cueLabel, msg)
		return PlanResult{Blocked: true, Message: msg}
	}
	if plan.Blocked {
		msg := dryRun(plan.BlockReason, plan.BlockCommand)
		_ = d.store.Audit(now.Unix(), "plan_blocked", cueLabel, msg)
		return PlanResult{Blocked: true, Message: msg}
	}
	if !d.canStart(plan.Claims) {
		msg := "Effector claims are busy; plan deferred."
		_ = d.store.Audit(now.Unix(), "plan_busy", cueLabel, msg)
		return PlanResult{Busy: true, Message: msg}
	}

	// Hold the plan's union of effector claims across the whole execution.
	if d.running == nil {
		d.running = make(map[uint64]*actionRun)
	}
	d.nextRunID++
	runID := d.nextRunID
	d.running[runID] = &actionRun{cmd: "plan:" + cueLabel, claims: plan.Claims}
	defer delete(d.running, runID)

	res := PlanResult{FailedStep: -1}

	// 1. Precondition state check.
	if plan.Check != nil {
		ran, ok, out := pipeline.RunCommand(plan.Check.Command, d.execTimeout())
		res.CheckResult = &StepOutcome{
			Cue:     plan.Check.Cue,
			Command: plan.Check.Command,
			Ran:     ran,
			OK:      ok,
			Outcome: out,
		}
		if ran {
			d.feedback(plan.Check.Command, out, time.Now())
		}
		proceed := ok
		if plan.Procedure.Unless {
			proceed = !ok
		}
		if !proceed {
			res.OK = true
			res.Skipped = true
			if plan.Procedure.Unless {
				res.Message = fmt.Sprintf("Guard %q already holds; skipped.", plan.Check.Cue)
			} else {
				res.Message = fmt.Sprintf("Precondition %q not met; skipped.", plan.Check.Cue)
			}
			_ = d.store.Audit(time.Now().Unix(), "plan_skip", cueLabel, res.Message)
			d.event(events.Event{Ev: "plan_exec", Cue: cueLabel, Outcome: "skipped"})
			return res
		}
	}

	// 2. Execute ordered steps, halting and rolling back on first failure.
	for i, step := range plan.Steps {
		ran, ok, out := pipeline.RunCommand(step.Command, d.execTimeout())
		stepOut := StepOutcome{
			Cue:     step.Cue,
			Command: step.Command,
			Ran:     ran,
			OK:      ok,
			Outcome: out,
		}
		res.StepResults = append(res.StepResults, stepOut)
		if ran {
			d.feedback(step.Command, out, time.Now())
		}
		_ = d.store.Audit(time.Now().Unix(), "plan_step", step.Cue, fmt.Sprintf("%s -> %s", step.Command, out))

		if !ok {
			res.OK = false
			res.FailedStep = i
			d.chem.LowerTrust(trustOnCorrection)
			msg := fmt.Sprintf("Step %d (%s) failed: %s.", i+1, step.Cue, out)
			if plan.Rollback != nil && plan.Rollback.Allowed {
				rbRan, rbOK, rbOut := pipeline.RunCommand(plan.Rollback.Command, d.execTimeout())
				res.RollbackRan = rbRan
				res.RollbackOK = rbOK
				res.RollbackOut = rbOut
				if rbRan {
					d.feedback(plan.Rollback.Command, rbOut, time.Now())
				}
				_ = d.store.Audit(time.Now().Unix(), "plan_rollback", plan.Rollback.Cue,
					fmt.Sprintf("%s -> %s", plan.Rollback.Command, rbOut))
				if rbOK {
					msg += fmt.Sprintf(" Rolled back via %q (%s).", plan.Rollback.Cue, rbOut)
				} else {
					msg += fmt.Sprintf(" Rollback %q also failed: %s.", plan.Rollback.Cue, rbOut)
				}
			}
			if plan.Procedure.RootID != 0 {
				d.tagEpistemicKind(plan.Procedure.RootID, EpistemicExecuted)
			}
			d.event(events.Event{Ev: "plan_exec", Cue: cueLabel, Outcome: "failed"})
			res.Message = msg
			return res
		}
	}

	// 3. All steps verified and succeeded.
	res.OK = true
	d.chem.RaiseTrust(trustOnConfirm)
	if plan.Procedure.RootID != 0 {
		d.tagEpistemicKind(plan.Procedure.RootID, EpistemicExecuted)
	}
	res.Message = fmt.Sprintf("Completed %d steps successfully.", len(res.StepResults))
	_ = d.store.Audit(time.Now().Unix(), "plan_exec", cueLabel, res.Message)
	d.event(events.Event{Ev: "plan_exec", Cue: cueLabel, Outcome: "ok"})
	return res
}

// planRunProcedure handles explicit architect commands to execute a stored
// multi-step procedure ("run procedure for service api", "execute procedure
// patch api"). Untrusted sources are refused outright.
func (d *Daemon) planRunProcedure(frame grammar.Frame, raw string, momentID uint64) (string, bool) {
	low := strings.ToLower(strings.TrimSpace(strings.TrimRight(raw, ".!? ")))
	query := ""
	for _, prefix := range []string{
		"run procedure for ",
		"run the procedure for ",
		"execute procedure for ",
		"execute the procedure for ",
		"run procedure ",
		"execute procedure ",
	} {
		if strings.HasPrefix(low, prefix) {
			query = strings.TrimSpace(low[len(prefix):])
			break
		}
	}
	if query == "" {
		return "", false
	}
	if d.momentTrust(momentID) < architectTrust {
		return "Only the architect may run procedures.", true
	}
	procs := d.RecallProcedures(query)
	if len(procs) == 0 {
		return fmt.Sprintf("I do not know a procedure for %q yet.", query), true
	}
	plan := d.compileOperationalPlan(procs[0], false)
	res := d.executeOperationalPlan(plan)
	return res.Message, true
}
