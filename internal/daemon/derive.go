package daemon

import (
	"strconv"
	"strings"

	"golem/internal/grammar"
	"golem/internal/memory"
)

// Consolidation draws two kinds of conclusion about the day's concepts. The hedged kind
// (drawInferenceAbout) transfers what a resembling neighbour does as a guess. This is the FIRM kind:
// the SOUND deductions the day's facts newly enable -- a transitive chain closed, a category
// composed, a symmetric relation reversed, a containment carried through -- worked out unprompted and
// REMEMBERED, so GOLEM's knowledge grows while it rests. A derived fact is certain (it follows from
// observed facts by a sound rule), so it is spoken firm, not hedged; but it is kept apart from the
// observed graph and labeled as reasoned, so it is never mistaken for something seen. Crucially the
// store is an INDEX, not the authority: every time a derived fact is surfaced it is RE-VERIFIED live
// against the graph (soundlyDerivesFirm), so a premise retracted since means the deduction no longer
// holds and the fact silently stops being spoken -- stale-firm-assertion is impossible with no cascade
// wiring, because the firm answer was always recomputed, never trusted from a row.

const (
	// A night works out a bounded handful of new facts, so consolidation grows knowledge steadily
	// rather than sweeping the whole closure of the graph in one sleep.
	deriveCapPerTopic = 6
	deriveCapPerNight = 24

	// The census names at most a handful of worked-out facts, so "what do you know" stays a summary.
	derivedSummaryCap = 5

	derivedTransitive  = "transitive"
	derivedCategorical = "categorical"
	derivedSymmetric   = "symmetric"
	derivedContainment = "containment"
)

// soundlyDerivesFirm reports whether a proposition is a FIRM DERIVED fact: a sound deduction
// assessProposition would answer "yes" for, but that the graph does not hold directly. It mirrors
// assessProposition's beliefObserved-via-deduction branches in the same order (a told negative gates
// everything; a direct fact is observed not derived; then categorical composition, a told-transitive
// chain, a symmetric reversal, a containment chain), but WITHOUT its hedged tail and so without the
// held-belief side effect that tail carries -- this is the side-effect-free gate the nightly draw, the
// re-verify, and the "how sure" reading all share, so the store can never disagree with the live
// answer.
func (d *Daemon) soundlyDerivesFirm(agent *memory.Fragment, relContent string, patient *memory.Fragment) bool {
	if agent == nil || patient == nil {
		return false
	}
	if d.propositionDenied(agent, relContent, patient.ID) {
		return false // a told negative denies it, the defeasible exception assessProposition weighs first
	}
	if d.propositionHolds(agent, relContent, patient.ID) {
		return false // directly observed: a fact in the graph, not a derived one
	}
	if d.propositionHoldsCategorically(agent, relContent, patient) {
		return true
	}
	if agent.ID != patient.ID {
		if rel := d.resolveRelation(relContent); rel != nil && d.relationIsTransitive(rel.ID) &&
			d.comparesTransitively(rel, agent.ID, patient.ID) {
			return true
		}
		if d.symmetricHolds(agent.ID, relContent, patient.ID) {
			return true
		}
		if relContent == containmentPrep && d.locativelyInside(agent.ID, patient.ID, locativeChainDepth) {
			return true
		}
	}
	return false
}

// derivesStill re-verifies a stored derived fact against the live graph, reading the current
// fragments so a merged or pruned argument reads as no longer derivable.
func (d *Daemon) derivesStill(f memory.DerivedFact) bool {
	frags, err := d.fragmentsByIDsTiered([]uint64{f.Agent, f.Patient})
	if err != nil || len(frags) != 2 {
		return false
	}
	byID := map[uint64]*memory.Fragment{frags[0].ID: frags[0], frags[1].ID: frags[1]}
	return d.soundlyDerivesFirm(byID[f.Agent], f.Rel, byID[f.Patient])
}

// verifiedDerived reads the ledger and keeps only the conclusions that still hold against the live
// graph, the re-verify every surfacing runs so a derived fact retracted at its root stops being shown.
// It does NOT prune the stale rows (a read must not write); the nightly reverifyDerived does that.
func (d *Daemon) verifiedDerived() []memory.DerivedFact {
	facts, err := d.store.DerivedFacts()
	if err != nil {
		return nil
	}
	var out []memory.DerivedFact
	for _, f := range facts {
		if d.derivesStill(f) {
			out = append(out, f)
		}
	}
	return out
}

// verifiedDerivedAbout is verifiedDerived scoped to one agent, for a description of that concept.
func (d *Daemon) verifiedDerivedAbout(agent uint64) []memory.DerivedFact {
	facts, err := d.store.DerivedAbout(agent)
	if err != nil {
		return nil
	}
	var out []memory.DerivedFact
	for _, f := range facts {
		if d.derivesStill(f) {
			out = append(out, f)
		}
	}
	return out
}

// deriveVerifyIndex caches read-only graph lookups across one single-writer
// sleep pass of reverifyDerived so repeated category, fact, denial, and relation
// checks do not re-query SQLite for every derived row. It is scoped strictly to
// that pass and never stored on Daemon.
type deriveVerifyIndex struct {
	d            *Daemon
	frags        map[uint64]*memory.Fragment
	agentFacts   map[uint64][]focusFact
	catMembers   map[uint64][]uint64
	catMemberSet map[uint64]map[uint64]bool
	catsOf       map[uint64]map[uint64]bool
	denials      map[string]map[uint64]bool
	rels         map[string]*memory.Fragment
	relTrans     map[uint64]bool
	relSym       map[uint64]bool
	transReach   map[string]map[uint64]bool
}

func (d *Daemon) newDeriveVerifyIndex(facts []memory.DerivedFact) *deriveVerifyIndex {
	idSet := make(map[uint64]bool, len(facts)*2)
	ids := make([]uint64, 0, len(facts)*2)
	for _, f := range facts {
		if f.Agent != 0 && !idSet[f.Agent] {
			idSet[f.Agent] = true
			ids = append(ids, f.Agent)
		}
		if f.Patient != 0 && !idSet[f.Patient] {
			idSet[f.Patient] = true
			ids = append(ids, f.Patient)
		}
	}
	fragsMap := make(map[uint64]*memory.Fragment, len(ids))
	if len(ids) > 0 {
		if frags, err := d.fragmentsByIDsTiered(ids); err == nil {
			for _, fr := range frags {
				fragsMap[fr.ID] = fr
			}
		}
	}
	return &deriveVerifyIndex{
		d:            d,
		frags:        fragsMap,
		agentFacts:   map[uint64][]focusFact{},
		catMembers:   map[uint64][]uint64{},
		catMemberSet: map[uint64]map[uint64]bool{},
		catsOf:       map[uint64]map[uint64]bool{},
		denials:      map[string]map[uint64]bool{},
		rels:         map[string]*memory.Fragment{},
		relTrans:     map[uint64]bool{},
		relSym:       map[uint64]bool{},
		transReach:   map[string]map[uint64]bool{},
	}
}

func (idx *deriveVerifyIndex) frag(id uint64) *memory.Fragment {
	if id == 0 {
		return nil
	}
	if f, ok := idx.frags[id]; ok {
		return f
	}
	frags, err := idx.d.fragmentsByIDsTiered([]uint64{id})
	if err != nil || len(frags) != 1 {
		idx.frags[id] = nil
		return nil
	}
	idx.frags[id] = frags[0]
	return frags[0]
}

func (idx *deriveVerifyIndex) loadFrags(ids []uint64) {
	var missing []uint64
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := idx.frags[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return
	}
	if frags, err := idx.d.fragmentsByIDsTiered(missing); err == nil {
		for _, fr := range frags {
			idx.frags[fr.ID] = fr
		}
	}
	for _, id := range missing {
		if _, ok := idx.frags[id]; !ok {
			idx.frags[id] = nil
		}
	}
}

func (idx *deriveVerifyIndex) factsForAgent(agent *memory.Fragment) []focusFact {
	if agent == nil {
		return nil
	}
	if facts, ok := idx.agentFacts[agent.ID]; ok {
		return facts
	}
	facts := idx.d.gatherFacts(agent, "agent", "")
	idx.agentFacts[agent.ID] = facts
	return facts
}

func (idx *deriveVerifyIndex) members(catID uint64) ([]uint64, map[uint64]bool) {
	if ms, ok := idx.catMembers[catID]; ok {
		return ms, idx.catMemberSet[catID]
	}
	ms := idx.d.categoryMembers(catID)
	set := make(map[uint64]bool, len(ms))
	for _, m := range ms {
		set[m] = true
	}
	idx.catMembers[catID] = ms
	idx.catMemberSet[catID] = set
	return ms, set
}

func (idx *deriveVerifyIndex) isA(memberID, catID uint64) bool {
	cats, ok := idx.catsOf[memberID]
	if !ok {
		list := idx.d.categoriesOf(memberID)
		cats = make(map[uint64]bool, len(list))
		for _, c := range list {
			cats[c] = true
		}
		idx.catsOf[memberID] = cats
	}
	return cats[catID]
}

func (idx *deriveVerifyIndex) propositionDenied(agentID uint64, relContent string, patientID uint64) bool {
	if patientID == 0 {
		return false
	}
	k := strconv.FormatUint(agentID, 10) + "|" + relContent
	denied, ok := idx.denials[k]
	if !ok {
		denied = map[uint64]bool{}
		if edges, err := idx.d.store.LinksFromRel([]uint64{agentID}, denyRel(relContent)); err == nil {
			for _, e := range edges {
				denied[e.To] = true
			}
		}
		idx.denials[k] = denied
	}
	return denied[patientID]
}

func (idx *deriveVerifyIndex) propositionHolds(agent *memory.Fragment, relContent string, patientID uint64) bool {
	for _, f := range idx.factsForAgent(agent) {
		if f.rel == relContent && f.coID == patientID {
			return true
		}
	}
	return false
}

func (idx *deriveVerifyIndex) resolveRelation(relContent string) *memory.Fragment {
	if rel, ok := idx.rels[relContent]; ok {
		return rel
	}
	rel := idx.d.resolveRelation(relContent)
	idx.rels[relContent] = rel
	return rel
}

func (idx *deriveVerifyIndex) relationIsTransitive(relID uint64) bool {
	if v, ok := idx.relTrans[relID]; ok {
		return v
	}
	v := idx.d.relationIsTransitive(relID)
	idx.relTrans[relID] = v
	return v
}

func (idx *deriveVerifyIndex) relationIsSymmetric(relID uint64) bool {
	if v, ok := idx.relSym[relID]; ok {
		return v
	}
	v := idx.d.relationIsSymmetric(relID)
	idx.relSym[relID] = v
	return v
}

func (idx *deriveVerifyIndex) comparesTransitively(rel *memory.Fragment, fromID, toID uint64) bool {
	k := strconv.FormatUint(rel.ID, 10) + "|" + strconv.FormatUint(fromID, 10)
	reach, ok := idx.transReach[k]
	if !ok {
		reach = idx.d.comparativeReach(rel, fromID)
		idx.transReach[k] = reach
	}
	return reach[toID]
}

func (idx *deriveVerifyIndex) propositionHoldsCategorically(agent *memory.Fragment, relContent string, patient *memory.Fragment) bool {
	if idx.d.isCategory(patient) {
		facts := idx.factsForAgent(agent)
		hasRelMatch := false
		for _, f := range facts {
			if f.rel == relContent && f.coID != agent.ID {
				hasRelMatch = true
				break
			}
		}
		if hasRelMatch {
			_, mSet := idx.members(patient.ID)
			for _, f := range facts {
				if f.rel == relContent && f.coID != agent.ID && mSet[f.coID] {
					return true
				}
			}
		}
	}
	if idx.d.isCategory(agent) {
		ms, _ := idx.members(agent.ID)
		idx.loadFrags(ms)
		patientCat := idx.d.isCategory(patient)
		for _, m := range ms {
			mf := idx.frags[m]
			if mf == nil {
				continue
			}
			for _, f := range idx.factsForAgent(mf) {
				if f.rel != relContent {
					continue
				}
				if mf.ID != patient.ID && f.coID == patient.ID {
					return true
				}
				if patientCat && f.coID != mf.ID && idx.isA(f.coID, patient.ID) {
					return true
				}
			}
		}
	}
	return false
}

func (idx *deriveVerifyIndex) derivesStill(f memory.DerivedFact) bool {
	agent := idx.frag(f.Agent)
	patient := idx.frag(f.Patient)
	if agent == nil || patient == nil {
		return false
	}
	if idx.propositionDenied(agent.ID, f.Rel, patient.ID) {
		return false
	}
	if idx.propositionHolds(agent, f.Rel, patient.ID) {
		return false
	}
	if idx.propositionHoldsCategorically(agent, f.Rel, patient) {
		return true
	}
	if agent.ID != patient.ID {
		rel := idx.resolveRelation(f.Rel)
		if rel != nil && idx.relationIsTransitive(rel.ID) && idx.comparesTransitively(rel, agent.ID, patient.ID) {
			return true
		}
		if rel != nil && idx.relationIsSymmetric(rel.ID) && idx.d.symmetricHolds(agent.ID, f.Rel, patient.ID) {
			return true
		}
		if f.Rel == containmentPrep && idx.d.locativelyInside(agent.ID, patient.ID, locativeChainDepth) {
			return true
		}
	}
	return false
}

// reverifyDerived drops every derived row that no longer holds against the settled graph, the nightly
// hygiene that keeps the ledger a pure function of the graph so it does not accrete stale conclusions.
// It runs on the sleep path (single-writer), where a write is safe. Returns how many it pruned.
func (d *Daemon) reverifyDerived() int {
	facts, err := d.store.DerivedFacts()
	if err != nil || len(facts) == 0 {
		return 0
	}
	idx := d.newDeriveVerifyIndex(facts)
	dropped := 0
	for _, f := range facts {
		if !idx.derivesStill(f) {
			d.store.ForgetDerived(f.Rel, f.Agent, f.Patient)
			dropped++
		}
	}
	return dropped
}

// derivedCand is one proposed sound conclusion about a topic (always as agent or figure): the relation,
// the patient it stands to, and which deduction shape proposed it.
type derivedCand struct {
	rel     string
	patient uint64
	kind    string
}

// deriveFirmAbout works out and remembers the sound conclusions a concept newly stands in as agent (or
// figure), bounded by the budget. It gathers candidates from each sound-deduction shape -- a
// told-transitive closure, a symmetric reversal, a containment chain, and a categorical composition --
// and keeps the ones that still derive firm and are not already observed, denied, or remembered. The
// specific-fact shapes are proposed before the categorical generalization, so a tight budget keeps the
// new specifics over "the dog chases animals". It returns how many fresh conclusions it drew.
func (d *Daemon) deriveFirmAbout(topic *memory.Fragment, budget int) int {
	if budget <= 0 || topic.Kind != memory.KindConcept || d.isSystemConcept(topic.ID) {
		return 0
	}
	if budget > deriveCapPerTopic {
		budget = deriveCapPerTopic
	}
	var cands []derivedCand
	seen := map[string]bool{}
	propose := func(rel string, patient uint64, kind string) {
		if patient == topic.ID {
			return
		}
		k := rel + "|" + strconv.FormatUint(patient, 10)
		if seen[k] {
			return
		}
		seen[k] = true
		cands = append(cands, derivedCand{rel, patient, kind})
	}
	// Specific new facts first, the categorical generalization last.
	d.proposeTransitive(topic, propose)
	d.proposeSymmetric(topic, propose)
	d.proposeContainment(topic, propose)
	d.proposeCategorical(topic, propose)
	if len(cands) == 0 {
		return 0
	}

	ids := make([]uint64, 0, len(cands))
	for _, c := range cands {
		ids = append(ids, c.patient)
	}
	frags, err := d.fragmentsByIDsTiered(ids)
	if err != nil {
		return 0
	}
	byID := make(map[uint64]*memory.Fragment, len(frags))
	for _, f := range frags {
		byID[f.ID] = f
	}
	drawn := 0
	for _, c := range cands {
		if drawn >= budget {
			break
		}
		pf := byID[c.patient]
		if pf == nil {
			continue
		}
		// The gate re-confirms soundness AND that the fact is not already observed or denied, so only
		// a genuinely new, sound conclusion is kept.
		if !d.soundlyDerivesFirm(topic, c.rel, pf) {
			continue
		}
		if has, err := d.store.HasDerived(c.rel, topic.ID, c.patient); err != nil || has {
			continue
		}
		if err := d.store.SaveDerived(memory.DerivedFact{Rel: c.rel, Agent: topic.ID, Patient: c.patient,
			AgentGloss: topic.Content, PatGloss: pf.Content, Kind: c.kind}); err != nil {
			continue
		}
		drawn++
	}
	return drawn
}

// proposeTransitive proposes the told-transitive closure: for each relation the topic was told is
// transitive, the concepts it reaches through the chain (comparativeReach) are candidates, the direct
// orderings among them filtered out later by the not-observed gate.
func (d *Daemon) proposeTransitive(topic *memory.Fragment, propose func(string, uint64, string)) {
	seenRel := map[string]bool{}
	for _, f := range d.gatherFacts(topic, "agent", "") {
		if seenRel[f.rel] {
			continue
		}
		seenRel[f.rel] = true
		rel := d.resolveRelation(f.rel)
		if rel == nil || !d.relationIsTransitive(rel.ID) {
			continue
		}
		for reached := range d.comparativeReach(rel, topic.ID) {
			propose(f.rel, reached, derivedTransitive)
		}
	}
}

// proposeSymmetric proposes the reverse of a told symmetric fact: told X stands to the topic in a
// relation marked symmetric, the topic stands to X in it too.
func (d *Daemon) proposeSymmetric(topic *memory.Fragment, propose func(string, uint64, string)) {
	for _, f := range d.gatherFacts(topic, "patient", "") { // f.coID stands to the topic in f.rel
		if rel := d.resolveRelation(f.rel); rel != nil && d.relationIsSymmetric(rel.ID) {
			propose(f.rel, f.coID, derivedSymmetric)
		}
	}
}

// proposeContainment proposes the places the topic is transitively inside through the chain of
// placements and part-whole steps, the containment the graph composes but was never directly told.
func (d *Daemon) proposeContainment(topic *memory.Fragment, propose func(string, uint64, string)) {
	for place := range d.containmentReach(topic.ID, locativeChainDepth) {
		propose(containmentPrep, place, derivedContainment)
	}
}

// proposeCategorical proposes the categorical generalization of what the topic does: it acts on a
// member of a category, so it acts on the category ("the dog chased an animal" from the dog chasing a
// cat). A sound composition of a fact with a membership.
func (d *Daemon) proposeCategorical(topic *memory.Fragment, propose func(string, uint64, string)) {
	for _, f := range d.gatherFacts(topic, "agent", "") { // the topic stands to f.coID in f.rel
		// A comparative or a placement does not generalize to a category the way an action does (a
		// cat bigger than a mouse is not "bigger than an animal", and a leaf on a tree is not "on an
		// animal"); those belong to the comparison and containment faculties, not this one.
		if d.factIsComparative(f.rel) || d.factIsLocative(f.rel) {
			continue
		}
		for _, cat := range d.categoriesOf(f.coID) {
			propose(f.rel, cat, derivedCategorical)
		}
	}
}

// containmentReach collects every place a figure is transitively inside: its direct containments, the
// containments of what it rests on or at (locativeGrounds), and of the whole it is part of
// (partWholes), walked to a bounded depth. It mirrors locativelyInside's walk but gathers the places
// rather than testing one, so the derivation can enumerate them. The figure itself is never a place.
func (d *Daemon) containmentReach(figureID uint64, depth int) map[uint64]bool {
	places := map[uint64]bool{}
	seen := map[uint64]bool{}
	var walk func(id uint64, dep int)
	walk = func(id uint64, dep int) {
		if dep <= 0 || seen[id] {
			return
		}
		seen[id] = true
		if frags, err := d.store.FragmentsByIDs([]uint64{id}); err == nil && len(frags) == 1 {
			for _, f := range d.gatherFacts(frags[0], "agent", containmentPrep) { // id is in f.coID
				places[f.coID] = true
				walk(f.coID, dep-1) // and inside whatever that place is inside
			}
		}
		for _, ground := range d.locativeGrounds(id) {
			if ground != id {
				walk(ground, dep-1) // a thing rests where its ground is
			}
		}
		for _, whole := range d.partWholes(id) {
			if whole != id {
				walk(whole, dep-1) // a part is where its whole is
			}
		}
	}
	walk(figureID, depth)
	delete(places, figureID)
	return places
}

// derivedFocusFacts turns a concept's re-verified derived facts into the focusFact shape the fact
// renderers speak. A derived fact is never a directly observed one (the gate excludes an observed
// proposition), so it always adds something the seen tier did not say, even on a relation the focus is
// also observed in (seen to outrank the dog, reasoned to outrank the mouse).
func (d *Daemon) derivedFocusFacts(agent uint64) []focusFact {
	var facts []focusFact
	for _, df := range d.verifiedDerivedAbout(agent) {
		if df.Kind == derivedContainment {
			continue // a containment reads as a place, not a verb clause, so it stays out of the spoken tier
		}
		facts = append(facts, focusFact{rel: df.Rel, focusRole: "agent", coGloss: df.PatGloss, coID: df.Patient})
	}
	return facts
}

// reasonedElaboration is the FIRM middle tier of a description, between what the focus is seen to do
// and what it probably also does: the sound conclusions GOLEM has worked out about it, spoken plainly
// (a sound deduction is certain, so it is not hedged) but labeled as reasoned, so it reads as
// something worked out rather than seen. It marks the relations it speaks so the hedged tier below
// does not guess at them again. English-first; other tongues fall through to the seen and hedged tiers
// until their reasoning lead is chosen. Returns false when nothing has been reasoned about the focus.
func (d *Daemon) reasonedElaboration(frame grammar.Frame, focus *memory.Fragment, observed map[string]bool) (string, bool) {
	lang := normalizeTongue(frame.Lang)
	facts := d.derivedFocusFacts(focus.ID)
	if len(facts) == 0 {
		return "", false
	}
	// One clause only, like the hedged tier: the reasoning lead governs a single conclusion cleanly,
	// where a second clause would trail after it reading as an unlabeled firm fact.
	line, ok := d.renderFactsCapped(lang, d.conceptName(focus.ID, focus.Content, lang),
		facts, true, true, 1)
	if !ok {
		return "", false
	}
	out, ok := d.realizeReasonedElaboration(lang, line)
	if !ok {
		return "", false
	}
	for _, f := range facts {
		observed[f.rel] = true // spoken as reasoned now, so the hedge below does not re-guess it
	}
	return out, true
}

// derivedSummaryLine is the census clause for what GOLEM has worked out: the re-verified derived facts
// grouped by their agent and spoken as named clauses ("the lion outranks the wolf"), so "what do you
// know" shows the knowledge grown by reasoning, distinct from what was told.
func (d *Daemon) derivedSummaryLine(lang string) string {
	lang = normalizeTongue(lang)
	if _, ok := d.realizeWorkedOut(lang, "it"); !ok {
		return ""
	}
	facts, err := d.store.DerivedFacts()
	if err != nil {
		return ""
	}
	// Collect a bounded sample and re-verify lazily: the census names one fact for each of at most
	// derivedSummaryCap agents, so re-verify (a live graph walk per row) stops as soon as enough have
	// survived rather than re-verifying the whole accumulated ledger for a short summary. One fact per
	// agent keeps each a single clause the shared "I have worked out that" lead coordinates cleanly.
	const factsPerAgent = 1
	byAgent := map[uint64][]focusFact{}
	var order []uint64
	for _, df := range facts {
		if df.Kind == derivedContainment {
			continue // a containment reads as a place, not a verb clause; keep it out of the census
		}
		known := byAgent[df.Agent] != nil
		if !known && len(order) >= derivedSummaryCap {
			continue // enough distinct agents already; do not re-verify rows for new ones
		}
		if known && len(byAgent[df.Agent]) >= factsPerAgent {
			continue // enough facts named for this agent already
		}
		if !d.derivesStill(df) {
			continue
		}
		if !known {
			order = append(order, df.Agent)
		}
		byAgent[df.Agent] = append(byAgent[df.Agent],
			focusFact{rel: df.Rel, focusRole: "agent", coGloss: df.PatGloss, coID: df.Patient})
	}
	var clauses []string
	for _, ag := range order {
		frags, err := d.fragmentsByIDsTiered([]uint64{ag})
		if err != nil || len(frags) != 1 {
			continue
		}
		name := d.conceptName(ag, frags[0].Content, lang)
		if line, ok := d.renderFactsCapped(lang, name, byAgent[ag], true, false, factsPerAgent); ok {
			clauses = append(clauses, lowerFirst(strings.TrimRight(line, ".")))
		}
	}
	if len(clauses) == 0 {
		return ""
	}
	joined := grammar.JoinAnd(clauses)
	if lang != "en" {
		if coord := d.gram.Word(lang, "coord"); coord != "" && len(clauses) > 1 {
			joined = strings.Join(clauses[:len(clauses)-1], ", ") + " " + coord + " " + clauses[len(clauses)-1]
		}
	}
	if out, ok := d.realizeWorkedOut(lang, joined); ok {
		return out
	}
	return ""
}

// reasonedSureLine answers "how sure are you" for a sound deduction: certain, and reasoned. A composed
// deduction leaves no moment of its own, so the evidence tally reads empty and would otherwise admit
// "it's a guess"; but a sound conclusion is certain, and owning that it was reasoned keeps it honest
// and distinct from a seen fact. Reuses the seeded certainty adverb and the reasoning surface, so it
// speaks in any tongue.
func (d *Daemon) reasonedSureLine(lang string) string {
	reason := justifySurface(d, lang, "justifyreason")
	certain := d.gram.Word(lang, "certain")
	if certain == "" {
		return reason
	}
	if reason == "" {
		return upperFirst(certain) + "."
	}
	// justifySurface already ends the reasoning surface with a period, so only the certainty clause
	// needs one added.
	return upperFirst(certain) + ". " + upperFirst(reason)
}
