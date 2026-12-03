package daemon

import (
	"strings"
	"time"

	"golem/internal/attention"
	"golem/internal/events"
	"golem/internal/grammar"
	"golem/internal/memory"
)

// A told cause connects two propositions: "the dog chased the cat because the
// cat took the bone" teaches both clauses and lays a cause edge from the
// chase's moment to the taking's, so a later "why" walks from the fact to the
// reason it was given. The edge is a telling like any other, defeasible and
// decaying; it is what GOLEM was told explains the fact, never a causal model
// of its own.

// planBecause reads a compound telling "X because Y": both clauses comprehend
// as propositions and the cause edge is laid between their moments. The split
// word is the tongue's seeded cause conjunction, read from the graph. It
// declines when the main clause does not comprehend, leaving the whole
// compound to the ordinary paths; a main clause understood without its cause
// still teaches and is acknowledged.
func (d *Daemon) planBecause(frame grammar.Frame, raw string, momentID uint64) (string, bool) {
	if frame.Force == grammar.ForceQuestion || frame.Force == grammar.ForceCommand {
		return "", false
	}
	tokens, _ := grammar.Tokenize(raw)
	split := -1
	for i, t := range tokens {
		if d.gram.CauseWord(frame.Lang, t) {
			split = i
			break
		}
	}
	if split <= 0 || split >= len(tokens)-1 {
		return "", false
	}
	main := strings.Join(tokens[:split], " ")
	cause := strings.Join(tokens[split+1:], " ")
	mainFrame := d.gram.ParseHint(main, frame.Lang, d.resolveIn(frame.Lang))
	if mainFrame.Lang == "" {
		mainFrame.Lang = frame.Lang
	}
	if mainFrame.Force != grammar.ForceStatement || !d.comprehendStatement(mainFrame, main, momentID) {
		return "", false
	}
	// The cause clause grounds in a moment of its own, so its proposition has a
	// fragment to ride and the cause edge two distinct ends. The moment carries
	// its normalized template like any heard moment: without one, the merge
	// pass keys every cause moment as one duplicate shape and folds them onto a
	// single prototype, re-targeting their cause edges wholesale.
	causeMoment := &memory.Fragment{Kind: memory.KindEpisodic, Channel: "tell", Content: cause,
		Template: attention.Normalize(cause), Limbic: d.chem.Snapshot(), Time: time.Now()}
	if _, err := d.store.Encode(causeMoment); err != nil {
		return d.ackStatement(frame.Lang), true
	}
	causeFrame := d.gram.ParseHint(cause, frame.Lang, d.resolveIn(frame.Lang))
	if causeFrame.Lang == "" {
		causeFrame.Lang = frame.Lang
	}
	if causeFrame.Force == grammar.ForceStatement && d.comprehendStatement(causeFrame, cause, causeMoment.ID) {
		if err := d.store.LinkRel(momentID, causeMoment.ID, memory.RelCause, comprehendWeight); err == nil {
			d.event(events.Event{Ev: "link", From: momentID, To: causeMoment.ID,
				Rel: memory.RelCause, Weight: comprehendWeight})
		}
	}
	// A telling that answered an open question follows up with the answer it
	// can now give, the same precedence the plain statement path keeps.
	if d.followUp != "" {
		return d.followUp, true
	}
	return d.ackStatement(frame.Lang), true
}

// planWhyCause answers a why from a told cause: the asked clause resolves to
// its proposition, the cause edge walks to the proposition it was told
// explains it, and that clause is spoken behind the tongue's because. The
// clause is read from the tokens the way the role questions read theirs,
// since a taught verb is no seeded event verb for the frame parser. It
// declines when the clause resolves to no proposition or no cause was told,
// so the succession walk and its admission stand.
const maxCausalChainDepth = 4

func (d *Daemon) speakCausalClaim(lang string, agentID, patientID uint64, relContent string) (string, bool) {
	wantIDs := []uint64{agentID}
	if patientID != 0 {
		wantIDs = append(wantIDs, patientID)
	}
	pair, err := d.store.FragmentsByIDs(wantIDs)
	if err != nil || len(pair) != len(wantIDs) {
		return "", false
	}
	gloss := map[uint64]string{}
	for _, f := range pair {
		gloss[f.ID] = d.conceptName(f.ID, f.Content, lang)
	}
	roles := map[string]grammar.Term{
		"agent": {Phrase: gloss[agentID], Definite: true},
	}
	if patientID != 0 {
		roles["patient"] = grammar.Term{Phrase: gloss[patientID], Definite: true}
	}
	return d.gram.Speak(lang, grammar.Meaning{
		Relation: grammar.Term{Phrase: d.relationName(relContent, lang)},
		Lang:     lang,
		Past:     true, // the told cause recounts what had happened
		Roles:    roles,
	})
}

func (d *Daemon) planWhyCause(frame grammar.Frame, raw string) (string, bool) {
	rel, knowns := d.multiRoleQuestionParts(frame.Lang, raw)
	if rel == nil || len(knowns) < 1 {
		if ans, ok := d.planWhyProcedure(frame, raw); ok {
			return ans, true
		}
		return "", false // not a proposition why; the succession walk owns the event shapes
	}
	// A why about a transitive proposition with no told cause checks stored causal
	// procedures first, and otherwise admits ignorance rather than reciting scene order.
	admit := func() (string, bool) {
		if ans, ok := d.planWhyProcedure(frame, raw); ok {
			return ans, true
		}
		if len(knowns) < 2 {
			return "", false
		}
		return d.withInvite(frame.Lang, d.realizeAs(frame.Lang, grammar.Frame{Force: grammar.ForceStatement,
			Action: grammar.Term{Phrase: "know"}, Negate: true,
			Patient: grammar.Term{Phrase: frame.Wh}}, d.chem.Snapshot())), true
	}
	var patientArg uint64
	if len(knowns) >= 2 {
		patientArg = knowns[1].ID
	}
	moment, ok := d.propositionMomentWithCause(rel, knowns[0].ID, patientArg)
	if !ok {
		return admit()
	}

	var reasons []string
	seenMoment := map[uint64]bool{moment: true}
	seenClaim := map[string]bool{}
	curMoment := moment
	for hop := 0; hop < maxCausalChainDepth; hop++ {
		edges, err := d.store.LinksFromRel([]uint64{curMoment}, memory.RelCause)
		if err != nil || len(edges) == 0 {
			break
		}
		causeNodeID := edges[0].To
		agentID, patientID, relContent, ok := d.causeClaimAt(causeNodeID)
		if !ok {
			break
		}
		claimKey := claimTemplate(relContent, agentID, patientID)
		if seenClaim[claimKey] {
			break
		}
		seenClaim[claimKey] = true

		line, sok := d.speakCausalClaim(frame.Lang, agentID, patientID, relContent)
		if !sok {
			if hop == 0 {
				return "", false
			}
			break
		}
		reasons = append(reasons, line)
		if hop == 0 && patientID != 0 {
			// The first hop records the direct causal provenance on traceClaim so
			// "how do you know" / "why do you say that" still names the source.
			d.traceClaim(relContent, agentID, patientID, line, []uint64{causeNodeID})
		}

		var nextMoment uint64
		if nextEdges, err := d.store.LinksFromRel([]uint64{causeNodeID}, memory.RelCause); err == nil && len(nextEdges) > 0 {
			nextMoment = causeNodeID
		} else if nextRel := d.resolveRelation(relContent); nextRel != nil {
			if pm, ok := d.propositionMomentWithCause(nextRel, agentID, patientID); ok {
				nextMoment = pm
			}
		}
		if nextMoment == 0 || seenMoment[nextMoment] {
			break
		}
		seenMoment[nextMoment] = true
		curMoment = nextMoment
	}
	if len(reasons) == 0 {
		return admit()
	}
	d.noteFocus(knowns[0]) // the asked-about subject stays the topic
	return d.realizeWhyChain(frame.Lang, reasons), true
}

// causeClaimAt reconstructs either a transitive or intransitive proposition at a
// cause moment: agent and relation are required, while patient is optional (0 for
// intransitive causes such as "because the dog barked").
func (d *Daemon) causeClaimAt(momentID uint64) (agentID, patientID uint64, relContent string, ok bool) {
	if a, p, r, ok := d.claimAt(momentID); ok {
		return a, p, r, true
	}
	ag, err := d.store.LinksFromRel([]uint64{momentID}, memory.RelAgent)
	if err != nil || len(ag) == 0 {
		return 0, 0, "", false
	}
	grounds, err := d.store.LinksToRel([]uint64{momentID}, memory.RelGrounds)
	if err != nil {
		return 0, 0, "", false
	}
	for _, g := range grounds {
		rf, err := d.store.FragmentsByIDs([]uint64{g.From})
		if err != nil || len(rf) != 1 {
			continue
		}
		if rf[0].Category == "relation" {
			return ag[0].To, 0, rf[0].Content, true
		}
	}
	return 0, 0, "", false
}

// propositionMomentWithCause finds the newest grounding of rel matching agentID
// (and patientID when non-zero; or no patient when patientID == 0) that carries a
// told RelCause edge, falling back to any matching grounding when none carries one.
func (d *Daemon) propositionMomentWithCause(rel *memory.Fragment, agentID, patientID uint64) (uint64, bool) {
	grounds, err := d.store.LinksFromRel([]uint64{rel.ID}, memory.RelGrounds)
	if err != nil {
		return 0, false
	}
	var foundWithCause, foundAny uint64
	for _, g := range grounds {
		edges, err := d.store.LinksFrom([]uint64{g.To})
		if err != nil {
			continue
		}
		var agentOK, patientOK, hasAnyPatient, hasCause bool
		for _, e := range edges {
			switch e.Rel {
			case memory.RelAgent:
				if e.To == agentID {
					agentOK = true
				}
			case memory.RelPatient:
				hasAnyPatient = true
				if patientID != 0 && e.To == patientID {
					patientOK = true
				}
			case memory.RelCause:
				hasCause = true
			}
		}
		if !agentOK {
			continue
		}
		if patientID != 0 && !patientOK {
			continue
		}
		if patientID == 0 && hasAnyPatient {
			continue
		}
		if hasCause && g.To > foundWithCause {
			foundWithCause = g.To
		}
		if g.To > foundAny {
			foundAny = g.To
		}
	}
	if foundWithCause != 0 {
		return foundWithCause, true
	}
	return foundAny, foundAny != 0
}

// propositionMoment finds the newest grounding of rel whose agent and patient
// edges point at the given pair.
func (d *Daemon) propositionMoment(rel *memory.Fragment, agentID, patientID uint64) (uint64, bool) {
	grounds, err := d.store.LinksFromRel([]uint64{rel.ID}, memory.RelGrounds)
	if err != nil {
		return 0, false
	}
	var found uint64
	for _, g := range grounds {
		edges, err := d.store.LinksFrom([]uint64{g.To})
		if err != nil {
			continue
		}
		var agentOK, patientOK bool
		for _, e := range edges {
			if e.Rel == memory.RelAgent && e.To == agentID {
				agentOK = true
			}
			if e.Rel == memory.RelPatient && e.To == patientID {
				patientOK = true
			}
		}
		if agentOK && patientOK && g.To > found {
			found = g.To
		}
	}
	return found, found != 0
}
