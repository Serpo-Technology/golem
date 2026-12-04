package daemon

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"golem/internal/events"
	"golem/internal/grammar"
	"golem/internal/memory"
)

// The top of the loop is one continuous determination: what to do now. Each
// quiet tick ranks the autonomous candidates, the active goal, consolidation
// pressure, and idle, by chemistry and carries out the strongest, with idle the
// floor so the absence of a task is a determination to rest rather than a
// stall. A user request does not wait in this ranking; it preempts as its own
// arrival on the loop, the world above the inner life. This is the basal
// ganglia's continuous selection with a resting default, the same
// snapshot-candidate-commit shape the thought round and the execution layer
// already use: the innate part is the arbitration, the learned part which goals
// matter and what they are worth.
const (
	idleRank        = 0.1 // the floor: there is always an answer, even if it is rest
	consolidateRank = 0.9 // sleep under pressure outranks pursuit and idle
	goalInertia     = 0.2 // a goal already in pursuit resists a passing distraction

	// goalPursuitCooldown paces the active mulling of a goal's topic, so a
	// held intention is worked at intervals rather than every tick.
	goalPursuitCooldown = 4 * time.Second
	// goalAskCooldown paces how often GOLEM voices a curiosity question onto
	// the conversation stream so autonomous asking stays calm and unhurried.
	goalAskCooldown = 60 * time.Second
	// idleCuriosityCooldown paces spontaneous idle questions about weakly
	// grounded concepts in working or recent memory.
	idleCuriosityCooldown = 5 * time.Minute
)

// determination is the loop's answer to "what to do now": the chosen mode, the
// urge that won it, and the reason for the trail.
type determination struct {
	mode string
	rank float64
	why  string
}

// determine ranks the autonomous candidates and returns the strongest, idle the
// floor. Consolidation enters under sleep pressure; a held goal enters at its
// urge, lifted by inertia when it is already the pursuit so a passing
// distraction does not unseat it. There is always an answer, so emptiness is a
// determination to rest, not a special case.
func (d *Daemon) determine(now time.Time) determination {
	best := determination{mode: "idle", rank: idleRank, why: "nothing presses; rest and wander"}
	if d.readyToSleep() && consolidateRank > best.rank {
		best = determination{mode: "consolidate", rank: consolidateRank, why: "consolidation pressure"}
	}
	if d.goal != nil {
		rank := d.goal.urge(now)
		if d.lastMode == "pursue" {
			rank += goalInertia
		}
		if rank > best.rank {
			best = determination{mode: "pursue", rank: rank, why: "goal: wants to learn " + d.goal.topic}
		}
	}
	return best
}

// carryOut commits the loop to a determination, the one place a mode is enacted:
// consolidation sleeps; pursuit wanders the warm context toward the goal or, with
// nothing warm, mulls the topic on a cooldown to keep it alive for naming and
// consolidation to ground; idle wanders when calm and rests otherwise. The mode
// is recorded when it changes, so the transitions read off the trail.
func (d *Daemon) carryOut(det determination, now time.Time) {
	if det.mode != d.lastMode {
		d.event(events.Event{Ev: "determine", Outcome: det.mode, Weight: det.rank})
		d.lastMode = det.mode
	}
	switch det.mode {
	case "consolidate":
		d.sleepCycle()
	case "pursue":
		switch {
		case d.thinking == 0 && d.mindWandering():
			d.startThinkRound()
		case now.Sub(d.lastPursuit) >= goalPursuitCooldown && time.Since(d.lastObs) >= d.cfg.InputSilence():
			d.pursueGoal(now)
		}
	case "idle":
		if d.thinking == 0 && d.mindWandering() {
			d.startThinkRound()
		} else {
			d.maybeInitiateCuriosity(now)
		}
	}
}

// pursueGoal mulls the held goal's topic: a recall that gathers and warms the
// experience around it, the active pursuit between wanders, paced so it does not
// fire every tick. The recall keeps the topic warm for naming and the night's
// consolidation to ground it, the way a held question keeps drawing attention.
func (d *Daemon) pursueGoal(now time.Time) {
	if d.goal == nil {
		return
	}
	d.lastPursuit = now
	_, outcome, fruitful := d.actRecallNow(d.goal.topic)
	d.finishAct(actRecall, d.goal.topic, outcome, fruitful, "goal")
	// If internal recall did not settle the gap, voice the open question onto
	// the normal conversation channel so any listener (operator, human, AI
	// adapter, or peer daemon) can answer via tell --source <name>.
	if d.goal != nil && d.goalDistance(d.goal.topic) > 0 {
		d.askAboutGoal(now)
	}
}

// askAboutGoal speaks a rate-limited curiosity question onto the normal
// conversation stream (say event) when GOLEM holds an unresolved learning goal.
// Any external listener watching the stream can reply through tell --source.
func (d *Daemon) askAboutGoal(now time.Time) bool {
	if !d.voiceOn || d.goal == nil {
		return false
	}
	topic := strings.TrimSpace(d.goal.topic)
	if topic == "" {
		return false
	}
	if d.askedGoals != nil && d.askedGoals[topic] {
		return false
	}
	if !d.lastGoalAsk.IsZero() && now.Sub(d.lastGoalAsk) < goalAskCooldown {
		return false
	}
	question := d.composeGoalQuestion(topic, d.lastStuckText)
	if question == "" {
		return false
	}
	if d.askedGoals == nil {
		d.askedGoals = make(map[string]bool)
	}
	d.askedGoals[topic] = true
	d.lastGoalAsk = now
	d.lastStuckText = ""
	d.speak(question)
	_ = d.store.Audit(now.Unix(), "goal_ask", topic, fmt.Sprintf("asked on channel: %s", question))
	return true
}

func (d *Daemon) composeGoalQuestion(topic, stuck string) string {
	ask := d.realizeAs("en", grammar.Frame{
		Force:   grammar.ForceQuestion,
		Action:  grammar.Term{Phrase: "be"},
		Patient: grammar.Term{Phrase: topic},
	}, d.chem.Snapshot())
	stuck = strings.TrimSpace(stuck)
	if stuck == "" {
		return ask
	}
	return fmt.Sprintf("I did not understand %q. %s", stuck, ask)
}

func isSensoryOrInternalChannel(ch string) bool {
	for _, pref := range []string{"vision", "hearing", "screen", "vitals", "syslog", "thought", "experiment"} {
		if ch == pref || strings.HasPrefix(ch, pref+":") {
			return true
		}
	}
	return false
}

var curiosityStopWords = map[string]bool{
	"has": true, "had": true, "having": true, "have": true,
	"was": true, "were": true, "been": true, "being": true,
	"does": true, "did": true, "doing": true, "done": true,
	"can": true, "could": true, "will": true, "would": true,
	"should": true, "may": true, "might": true, "must": true, "are": true,
	"not": true, "too": true, "also": true, "very": true, "just": true,
	"more": true, "most": true, "some": true, "any": true,
	"something": true, "anything": true, "nothing": true, "everything": true,
	"means": true, "mean": true, "called": true, "names": true, "seen": true, "times": true,
	"yes": true, "probably": true, "perhaps": true,
	"form": true, "burst": true, "sound": true, "tone": true,
}

func (d *Daemon) isCleanCuriosityTopic(topic string) bool {
	topic = strings.ToLower(strings.TrimSpace(topic))
	if len(topic) < 3 || len(topic) > 24 {
		return false
	}
	if curiosityStopWords[topic] {
		return false
	}
	for _, r := range topic {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	if d.gram != nil {
		if d.gram.IsFunctionWord("en", topic) {
			return false
		}
		for _, stem := range d.gram.StemCandidates("en", topic) {
			if curiosityStopWords[stem] || d.gram.IsFunctionWord("en", stem) {
				return false
			}
		}
	}
	if d.askedGoals != nil && d.askedGoals[topic] {
		return false
	}
	return d.goalDistance(topic) > 0
}

func (d *Daemon) idleCuriosityTopic() string {
	// Check warm working-memory concepts first.
	if d.ws != nil {
		if entries := d.ws.warmest(16); len(entries) > 0 {
			ids := make([]uint64, 0, len(entries))
			for _, e := range entries {
				ids = append(ids, e.id)
			}
			if frags, err := d.store.FragmentsByIDs(ids); err == nil {
				byID := make(map[uint64]*memory.Fragment, len(frags))
				for _, f := range frags {
					byID[f.ID] = f
				}
				for _, e := range entries {
					f := byID[e.id]
					if f == nil || isSensoryOrInternalChannel(f.Channel) || (f.Kind == memory.KindConcept && f.Category == "relation") {
						continue
					}
					cand := strings.TrimSpace(f.Content)
					if f.Kind == memory.KindConcept {
						if name := d.conceptName(f.ID, f.Content, "en"); name != "" {
							cand = name
						}
					}
					if d.isCleanCuriosityTopic(cand) {
						return strings.ToLower(cand)
					}
				}
			}
		}
	}
	// Fall back to clean words from recent conversational moments.
	for i := len(d.recent) - 1; i >= 0; i-- {
		m := d.recent[i]
		if isSensoryOrInternalChannel(m.channel) {
			continue
		}
		for _, tok := range strings.Fields(m.template) {
			tok = strings.Trim(strings.ToLower(tok), ".,?!:;\"'()[]{}")
			if d.isCleanCuriosityTopic(tok) {
				return tok
			}
		}
	}
	return ""
}

// maybeInitiateCuriosity speaks one spontaneous curiosity question during
// quiet idle periods about a warm or recent word that still lacks grounding.
func (d *Daemon) maybeInitiateCuriosity(now time.Time) bool {
	if !d.voiceOn || d.goal != nil {
		return false
	}
	if !d.lastIdleAsk.IsZero() && now.Sub(d.lastIdleAsk) < idleCuriosityCooldown {
		return false
	}
	if !d.lastGoalAsk.IsZero() && now.Sub(d.lastGoalAsk) < goalAskCooldown {
		return false
	}
	if time.Since(d.lastObs) < d.cfg.InputSilence() {
		return false
	}
	topic := d.idleCuriosityTopic()
	if topic == "" {
		return false
	}
	question := d.composeGoalQuestion(topic, "")
	if question == "" {
		return false
	}
	if d.askedGoals == nil {
		d.askedGoals = make(map[string]bool)
	}
	d.askedGoals[topic] = true
	d.lastIdleAsk = now
	d.lastGoalAsk = now
	d.speak(question)
	_ = d.store.Audit(now.Unix(), "idle_curiosity_ask", topic, fmt.Sprintf("asked at idle: %s", question))
	return true
}
