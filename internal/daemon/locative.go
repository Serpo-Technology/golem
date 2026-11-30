package daemon

import (
	"fmt"
	"strings"
	"time"

	"golem/internal/grammar"
	"golem/internal/limbic"
	"golem/internal/memory"
)

// Locativity is a property a relation can carry: that it places its figure at its
// ground ("the leaf is on the tree"). Like transitivity it lives in the graph as
// a fact about the relation, not in a construction. GOLEM does not need to be told
// it separately, though: the locative construction itself teaches it. A relation
// spoken as a copula with a seeded preposition ("is on", "is in", "is under") is
// marked locative when it is comprehended, so the property grows from the same
// sentences that lay the spatial facts, and thereafter a "where" query reads it
// and the clause renders as a copula with a prepositional complement rather than
// a verb.

// locativeWeight is the weight of the self-edge that marks a relation locative,
// matched to the transitive marker so a learned relation-property persists across
// the nightly decay the same way.
const locativeWeight = 1.0

// markLocative records that a relation is locative: a self-edge on the relation
// concept carrying the learned property.
func (d *Daemon) markLocative(relID uint64) {
	d.store.SetLinkRel(relID, relID, memory.RelLocative, locativeWeight)
}

// relationIsLocative reports whether a relation has been marked locative, so a
// query over it reads its figure's place and the clause renders with a
// preposition rather than as a verb.
func (d *Daemon) relationIsLocative(relID uint64) bool {
	edges, err := d.store.LinksFromRel([]uint64{relID}, memory.RelLocative)
	return err == nil && len(edges) > 0
}

// factIsLocative reports whether a gathered fact's relation is locative, the test
// the answer paths use to render a clause with its preposition rather than a verb.
func (d *Daemon) factIsLocative(relContent string) bool {
	rel := d.resolveRelation(relContent)
	if rel == nil {
		return false
	}
	return d.relationIsLocative(rel.ID) || d.gram.LocativePrep("en", rel.Content)
}

// markPartWhole records that a relation holds one thing as part of another, a self-edge on the
// relation concept carrying the learned property, so the containment walk steps through it.
func (d *Daemon) markPartWhole(relID uint64) {
	d.store.SetLinkRel(relID, relID, memory.RelPartWhole, locativeWeight)
}

// factIsPartWhole reports whether a gathered fact's relation holds a part of a whole, the test the
// containment walk uses to step from a part to the whole it is located with.
func (d *Daemon) factIsPartWhole(relContent string) bool {
	rel := d.resolveRelation(relContent)
	if rel == nil {
		return false
	}
	edges, err := d.store.LinksFromRel([]uint64{rel.ID}, memory.RelPartWhole)
	return err == nil && len(edges) > 0
}

// partWholes lists the wholes a figure is a part of: the patients of its part-whole
// propositions ("the leaf is part of the tree" yields the tree). The marker-filtered reach it
// runs now lives in the graph as the part-whole rule: it runs through evalPartWholeRule when
// the rule is present, and the Go walk below is the fallback. The rule reproduces the Go walk,
// verified over the part-whole fixtures.
func (d *Daemon) partWholes(figureID uint64) []uint64 {
	if root := d.compRule(partWholeRuleTemplate, partWholeSpec()); root != 0 {
		if r, ok := d.evalRule(root, ruleQuery{from: figureID}); ok {
			return r.set
		}
	}
	return d.partWholesGo(figureID)
}

// partWholesGo is the hardcoded marker-filtered reach, the fallback for the part-whole rule:
// it gathers the figure's agent facts and keeps the co-arguments of the ones whose relation
// carries the part-whole marker (the wholes the figure is a part of).
func (d *Daemon) partWholesGo(figureID uint64) []uint64 {
	frags, err := d.store.FragmentsByIDs([]uint64{figureID})
	if err != nil || len(frags) != 1 {
		return nil
	}
	var wholes []uint64
	for _, f := range d.gatherFacts(frags[0], "agent", "") {
		if d.factIsPartWhole(f.rel) {
			wholes = append(wholes, f.coID)
		}
	}
	return wholes
}

// partWholeRelation is the canonical content of the part-whole relation, distinct from the noun
// "part" so the relation a part-of clause stores is one concept however the clause was phrased.
const partWholeRelation = "part-of"

// partWholeRelationConcept resolves or mints the canonical part-of relation
// directly (never letting an unrelated warm foreign verb capture it).
func (d *Daemon) partWholeRelationConcept() *memory.Fragment {
	if r := d.resolveRelation(partWholeRelation); r != nil {
		d.markPartWhole(r.ID)
		return r
	}
	tpl := "rel:en:" + partWholeRelation
	if c, err := d.store.ConceptByTemplate(tpl); err == nil && c != nil {
		d.markPartWhole(c.ID)
		return c
	}
	c := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: partWholeRelation,
		Template: tpl, Category: "relation", Limbic: d.chem.Snapshot(), Time: time.Now()}
	if _, err := d.store.Encode(c); err != nil {
		fmt.Fprintf(d.out, "part-whole relation mint error: %v\n", err)
		return nil
	}
	d.nameRelationInTongue(c, partWholeRelation, "en")
	d.markPartWhole(c.ID)
	return c
}

// partOfMarker returns the tokenized part-whole marker phrase for a language
// from memory (surface:<lang>:part_of, e.g. "part of", "parte de", "teil von").
func (d *Daemon) partOfMarker(lang string) []string {
	if lang == "" {
		lang = "en"
	}
	phrase := strings.TrimSpace(d.gram.Word(lang, "part_of"))
	if phrase == "" && lang == "en" {
		phrase = "part of"
	}
	if phrase == "" {
		return nil
	}
	toks, _ := grammar.Tokenize(phrase)
	return toks
}

func findMarkerSeq(tokens, marker []string) int {
	if len(marker) == 0 || len(tokens) < len(marker) {
		return -1
	}
	for i := 0; i+len(marker) <= len(tokens); i++ {
		match := true
		for j, m := range marker {
			if tokens[i+j] != m {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// comprehendPartWhole reads a part-of clause ("the leaf is part of the tree",
// "el ala es parte de el pájaro") in any language carrying surface:<lang>:part_of
// into a part-whole proposition.
func (d *Daemon) comprehendPartWhole(lang, raw string, momentID uint64) bool {
	if lang == "" {
		lang = "en"
	}
	marker := d.partOfMarker(lang)
	if len(marker) == 0 {
		return false
	}
	tokens, _ := grammar.Tokenize(raw)
	mark := findMarkerSeq(tokens, marker)
	if mark < 1 || mark+len(marker) >= len(tokens) {
		return false
	}
	resolveNoun := func(toks []string) *memory.Fragment {
		for _, t := range toks {
			if !d.gram.IsContentWord(lang, t) {
				continue
			}
			if c := d.resolveConceptLang(t, lang); c != nil && c.Category != "relation" {
				return c
			}
		}
		return nil
	}
	part := resolveNoun(tokens[:mark])
	whole := resolveNoun(tokens[mark+len(marker):])
	if part == nil || whole == nil || part.ID == whole.ID {
		return false
	}
	rel := d.partWholeRelationConcept()
	if rel == nil {
		return false
	}
	if err := d.store.Propose(rel.ID, momentID, part.ID, whole.ID, comprehendWeight); err != nil {
		fmt.Fprintf(d.out, "part-whole propose error: %v\n", err)
		return false
	}
	d.markPartWhole(rel.ID)
	d.noteFocus(part)
	d.recordThreadProp(rel.Content, part.ID, whole.ID, part.Content, whole.Content)
	d.ws.excite(rel.ID, exciteSpeech)
	d.ws.exciteRole(part.ID, exciteSpeech, "agent")
	d.ws.exciteRole(whole.ID, exciteSpeech, "patient")
	return true
}

// planPartWholePolar answers "is the wing part of the bird" (or the equivalent
// in any language defining surface:<lang>:part_of) from the stored part-whole
// proposition, read before the is-a path would misread the clause as a
// membership question.
func (d *Daemon) planPartWholePolar(frame grammar.Frame, raw string) (string, bool) {
	if frame.Force != grammar.ForceQuestion || frame.Wh != "" {
		return "", false
	}
	lang := frame.Lang
	if lang == "" {
		lang = "en"
	}
	marker := d.partOfMarker(lang)
	if len(marker) == 0 {
		return "", false
	}
	tokens, _ := grammar.Tokenize(raw)
	mark := findMarkerSeq(tokens, marker)
	if mark < 1 || mark+len(marker) >= len(tokens) {
		return "", false
	}
	resolveNoun := func(toks []string) *memory.Fragment {
		for _, t := range toks {
			if !d.gram.IsContentWord(lang, t) {
				continue
			}
			if c := d.resolveConceptLang(t, lang); c != nil && c.Category != "relation" {
				return c
			}
		}
		return nil
	}
	part := resolveNoun(tokens[:mark])
	whole := resolveNoun(tokens[mark+len(marker):])
	if part == nil || whole == nil || part.ID == whole.ID {
		return "", false
	}
	d.noteFocus(part)
	partName := d.gram.DefiniteForm(lang, d.conceptName(part.ID, part.Content, lang))
	wholeName := d.gram.DefiniteForm(lang, d.conceptName(whole.ID, whole.Content, lang))
	markerStr := strings.Join(marker, " ")
	copPos, okPos := d.gram.CopulaPerson(lang, "3sg", false)
	if !okPos {
		copPos = "is"
	}
	copNeg, okNeg := d.gram.CopulaPerson(lang, "3sg", true)
	if !okNeg {
		copNeg = "is not"
	}
	if d.propositionHolds(part, partWholeRelation, whole.ID) {
		answer := upperFirst(d.gram.Word(lang, "yes")) + ", " + partName +
			" " + copPos + " " + markerStr + " " + wholeName + "."
		d.traceClaim(partWholeRelation, part.ID, whole.ID, answer,
			d.polarEvidence(partWholeRelation, part.ID, whole.ID, 0))
		return answer, true
	}
	return upperFirst(d.gram.Word(lang, "no")) + ", " + partName +
		" " + copNeg + " " + markerStr + " " + wholeName + ".", true
}

// planPartWholeWh answers "what is part of X" by naming the parts of X stored
// against X as their whole, in any language defining surface:<lang>:part_of.
func (d *Daemon) planPartWholeWh(frame grammar.Frame, raw string) (string, bool) {
	if frame.Force != grammar.ForceQuestion || frame.Wh != "what" {
		return "", false
	}
	lang := frame.Lang
	if lang == "" {
		lang = "en"
	}
	marker := d.partOfMarker(lang)
	if len(marker) == 0 {
		return "", false
	}
	tokens, _ := grammar.Tokenize(raw)
	mark := findMarkerSeq(tokens, marker)
	if mark < 0 || mark+len(marker) >= len(tokens) {
		return "", false
	}
	var whole *memory.Fragment
	for _, t := range tokens[mark+len(marker):] {
		if !d.gram.IsContentWord(lang, t) {
			continue
		}
		if c := d.resolveConceptLang(t, lang); c != nil && c.Category != "relation" {
			whole = c
			break
		}
	}
	if whole == nil {
		return "", false
	}
	d.noteFocus(whole)
	var parts []string
	seen := map[uint64]bool{}
	for _, f := range d.gatherFacts(whole, "patient", partWholeRelation) {
		if seen[f.coID] {
			continue
		}
		seen[f.coID] = true
		parts = append(parts, d.gram.DefiniteForm(lang, d.conceptName(f.coID, f.coGloss, lang)))
	}
	wholeName := d.gram.DefiniteForm(lang, d.conceptName(whole.ID, whole.Content, lang))
	if len(parts) == 0 {
		return d.withInvite(lang, d.realizeAs(lang, grammar.Frame{Force: grammar.ForceStatement,
			Action: grammar.Term{Phrase: "know"}, Negate: true,
			Patient: grammar.Term{Phrase: d.gram.WhSurface(lang, "what")}}, d.chem.Snapshot())), true
	}
	subject := d.joinCoordinated(lang, parts)
	if lang == "en" {
		subject = grammar.JoinAnd(parts)
	}
	verb, ok := d.gram.CopulaPerson(lang, "3sg", false)
	if !ok {
		verb = "is"
	}
	if len(parts) > 1 && lang == "en" {
		verb = "are"
	}
	return upperFirst(subject) + " " + verb + " " + strings.Join(marker, " ") + " " + wholeName + ".", true
}

// locativeClause renders a spatial placement clause in any tongue, driven by
// memory-resident postpositions, prepositions, typology profiles, and
// pat:<lang>:locative:* realization patterns.
func (d *Daemon) locativeClause(lang, figure, prep, ground string, given, negate bool, chem limbic.State) (string, bool) {
	if lang == "" {
		lang = "en"
	}
	if post, ok := d.gram.PostpositionFor(lang, prep); ok {
		clause := figure + " " + d.gram.Genitive(lang, ground) + " " + post
		if negate {
			if not := d.gram.Word(lang, "notcompare"); not != "" {
				clause += " " + not
			}
		}
		return grammar.Sentence(clause), true
	}
	pr := d.gram.Profile(lang)
	if pr.Adposition == "post" && pr.CopulaPresent == "zero_3sg" {
		clause := figure + " " + d.gram.Locative(lang, ground)
		if negate {
			if not := d.gram.Word(lang, "notcompare"); not != "" {
				clause += " " + not
			}
		}
		return grammar.Sentence(clause), true
	}
	if !negate {
		if line, ok := d.gram.RealizeClausePattern(lang, "locative", "say", map[string]string{
			"figure": figure,
			"prep":   prep,
			"ground": ground,
		}); ok {
			return line, true
		}
	}
	prepWord := prep
	if w, ok := d.gram.PrepositionFor(lang, prep); ok {
		prepWord = w
	}
	subject := d.gram.DefiniteForm(lang, figure)
	if given {
		if pron := d.gram.Pronoun(lang, "agent"); pron != "" {
			subject = pron
		}
	}
	comp := prepWord + " " + d.gram.DefiniteForm(lang, ground)
	line := d.realizeAs(lang, grammar.Frame{
		Force:   grammar.ForceStatement,
		Action:  grammar.Term{Phrase: "be"},
		Agent:   grammar.Term{Phrase: subject},
		Patient: grammar.Term{Phrase: comp},
		Negate:  negate,
	}, chem)
	if line == "" {
		return "", false
	}
	return line, true
}

// definiteForm marks a gloss definite for a tongue that uses an article.
func definiteForm(lang, gloss string) string {
	return grammar.Builtin().DefiniteForm(lang, gloss)
}

// locativeChainDepth bounds the placement walk so a cycle in the grounds cannot loop.
const locativeChainDepth = 8

// containmentPrep is the canonical preposition of the containment relation, the one a chain of
// placements composes into: a thing placed at something within a place is within that place.
// Containment composes where contact does not, so it is the relation the chain reads.
const containmentPrep = "in"

// locativeGrounds lists the grounds a figure is placed at: the patients of its locative
// propositions ("the leaf is on the tree" yields the tree).
func (d *Daemon) locativeGrounds(figureID uint64) []uint64 {
	frags, err := d.store.FragmentsByIDs([]uint64{figureID})
	if err != nil || len(frags) != 1 {
		return nil
	}
	var grounds []uint64
	for _, f := range d.gatherFacts(frags[0], "agent", "") {
		if d.factIsLocative(f.rel) {
			grounds = append(grounds, f.coID)
		}
	}
	return grounds
}

// locativelyInside reports whether the figure is spatially within the target through a chain
// of placements: a thing on or in something that is itself within the target is within the
// target ("the leaf is on the tree, the tree is in the forest, so the leaf is in the forest").
// Containment composes across the specific placements; the deduction is sound. The walk is
// bounded so a cycle in the placements cannot loop. The chain hops follow any placement, but
// the step that reaches the target is containment, so a leaf on a tree is in the tree's forest
// without being in the tree.
func (d *Daemon) locativelyInside(figureID, targetID uint64, depth int) bool {
	if depth <= 0 || figureID == targetID {
		return false
	}
	if frags, err := d.store.FragmentsByIDs([]uint64{figureID}); err == nil && len(frags) == 1 &&
		d.propositionHolds(frags[0], containmentPrep, targetID) {
		return true
	}
	for _, ground := range d.locativeGrounds(figureID) {
		if ground != figureID && d.locativelyInside(ground, targetID, depth-1) {
			return true
		}
	}
	// A part is located where its whole is, so the walk steps from a part to its whole: a leaf
	// that is part of a tree that is in the forest is in the forest. Part-whole composes with
	// placement the way placements compose with each other.
	for _, whole := range d.partWholes(figureID) {
		if whole != figureID && d.locativelyInside(whole, targetID, depth-1) {
			return true
		}
	}
	return false
}

// planLocativePolar answers "is X on Y" from the placed proposition. A copula
// question carrying a locative preposition is a place question, not a category
// one: subject-auxiliary inversion seats the figure in the patient slot and the
// ground in the agent slot, and the preposition names the relation. It reuses
// answerPolar, so the affirmed clause is the same copula the figure's "where"
// reads ("Yes, the leaf is on the tree"). It returns false when the clause is not
// a locative copula question, so ordinary copula handling stands.
func (d *Daemon) planLocativePolar(frame grammar.Frame) (string, bool) {
	// A wh-question carrying a preposition ("what is on the tree") asks for a role,
	// not a yes/no, so it is left to the role-question path; only a bare yes/no
	// copula question is a locative polar.
	if frame.Force != grammar.ForceQuestion || frame.LocPrep == "" || frame.Wh != "" {
		return "", false
	}
	figure, ground := frame.Patient.Concept, frame.Agent.Concept
	if figure == nil {
		figure, ground = frame.Agent.Concept, frame.Patient.Concept
	}
	if figure == nil || ground == nil {
		return d.realizeAs(frame.Lang, grammar.Frame{Force: grammar.ForceStatement,
			Action: grammar.Term{Phrase: "know"}, Negate: true}, d.chem.Snapshot()), true
	}
	d.noteFocus(figure)
	rel := d.resolveRelation(frame.LocPrep)
	if rel == nil {
		// The preposition has never placed anything, so the proposition cannot hold.
		return upperFirst(d.gram.Word(frame.Lang, "no")) + ".", true
	}
	belief, conf, supposed, lender := d.assessProposition(figure, rel.Content, ground)
	return d.answerPolar(frame.Lang, figure, rel, ground, false, belief, supposed, lender, conf), true
}

// comprehendLocativePattern reads a spatial placement clause in any language
// carrying memory-resident pat:<lang>:locative:* patterns (Turkish postposition
// or locative case, Latin preposition + copula, or any language loaded into
// memory).
func (d *Daemon) comprehendLocativePattern(lang, raw string, momentID uint64) bool {
	if lang == "" {
		lang = "en"
	}
	if !d.gram.HasClausePatterns(lang, "locative") {
		return false
	}
	tokens, _ := grammar.Tokenize(raw)
	m, ok := d.gram.MatchClausePattern(lang, "locative", tokens, d.resolveIn(lang))
	if !ok {
		return false
	}
	figure, ground := m.Concepts["figure"], m.Concepts["ground"]
	if figure == nil || ground == nil || figure.ID == ground.ID {
		return false
	}
	if prep := m.Strings["prep"]; prep != "" {
		return d.storeLocative(momentID, figure, ground, d.prepositionRelation(prep))
	}
	return d.storeLocative(momentID, figure, ground, d.locativeRelationCase(lang))
}

// planLocativePolarPattern answers a polar spatial question in any language
// carrying pat:<lang>:locative:* patterns (such as Turkish "yaprak ormanda mı"
// or a prepositional question stripped by PolarStrip).
func (d *Daemon) planLocativePolarPattern(frame grammar.Frame, raw string) (string, bool) {
	lang := frame.Lang
	if lang == "" {
		lang = "en"
	}
	if !d.gram.HasClausePatterns(lang, "locative") {
		return "", false
	}
	clause, _, ok := d.polarClause(lang, raw)
	if !ok {
		return "", false
	}
	tokens, _ := grammar.Tokenize(clause)
	m, ok := d.gram.MatchClausePattern(lang, "locative", tokens, d.resolveIn(lang))
	if !ok {
		return "", false
	}
	figure, ground := m.Concepts["figure"], m.Concepts["ground"]
	if figure == nil || ground == nil || figure.ID == ground.ID {
		return "", false
	}
	prep := m.Strings["prep"]
	if prep == "" {
		prep = containmentPrep
	}
	rel := d.resolveRelation(prep)
	if rel == nil {
		return upperFirst(d.gram.Word(lang, "no")) + ".", true
	}
	d.noteFocus(figure)
	belief, conf, supposed, lender := d.assessProposition(figure, prep, ground)
	return d.answerPolar(lang, figure, rel, ground, false, belief, supposed, lender, conf), true
}

// locativeRelationCase resolves the relation a bare case-marked locative stands
// in: the warm locative relation if one was just told, or rel:<lang>:at.
func (d *Daemon) locativeRelationCase(lang string) *memory.Fragment {
	if warm := d.warmestRelation(); warm != nil && d.relationIsLocative(warm.ID) {
		return warm
	}
	tpl := "rel:" + lang + ":at"
	if c, err := d.store.ConceptByTemplate(tpl); err == nil && c != nil {
		return c
	}
	c := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "at",
		Template: tpl, Category: "relation", Limbic: d.chem.Snapshot(), Time: time.Now()}
	if _, err := d.store.Encode(c); err != nil {
		fmt.Fprintf(d.out, "locative relation mint error: %v\n", err)
		return nil
	}
	d.nameRelationInTongue(c, "at", lang)
	return c
}

// storeLocative writes a locative proposition (the figure at the ground
// under the given relation), marks the relation locative, and warms the parts. It
// returns false when the relation could not be resolved.
func (d *Daemon) storeLocative(momentID uint64, figure, ground, rel *memory.Fragment) bool {
	if rel == nil {
		return false
	}
	if err := d.store.Propose(rel.ID, momentID, figure.ID, ground.ID, comprehendWeight); err != nil {
		fmt.Fprintf(d.out, "locative propose error: %v\n", err)
		return false
	}
	d.markLocative(rel.ID)
	d.noteFocus(figure)
	d.recordThreadProp(rel.Content, figure.ID, ground.ID, figure.Content, ground.Content)
	d.ws.excite(rel.ID, exciteSpeech)
	d.ws.exciteRole(figure.ID, exciteSpeech, "agent")
	d.ws.exciteRole(ground.ID, exciteSpeech, "patient")
	return true
}

// prepositionRelation resolves the canonical locative relation a preposition names
// (on, in, under), the one both tongues' spatial forms join: the relation already
// named by the preposition if it exists, else one keyed and named by it. The English
// copula path and the Turkish postposition reach the same concept, so the place is
// one relation however it was spoken. It is marked locative so a "where" reads it.
func (d *Daemon) prepositionRelation(prep string) *memory.Fragment {
	if r := d.resolveRelation(prep); r != nil {
		d.markLocative(r.ID)
		return r
	}
	tpl := "rel:en:" + prep
	if c, err := d.store.ConceptByTemplate(tpl); err == nil && c != nil {
		d.markLocative(c.ID)
		return c
	}
	c := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: prep,
		Template: tpl, Category: "relation", Limbic: d.chem.Snapshot(), Time: time.Now()}
	if _, err := d.store.Encode(c); err != nil {
		fmt.Fprintf(d.out, "locative relation mint error: %v\n", err)
		return nil
	}
	d.nameRelationInTongue(c, prep, "en")
	d.markLocative(c.ID)
	return c
}

// planLocativeWh answers "what is on/in/under X" by naming the figures that hold
// that place at the ground. The preposition the clause carried filters the ground's
// locative relations, so the in-things and the under-things stay apart; without it
// the ground's name alone would read as a definition and any place would answer. It
// returns false when the clause carries no locative preposition, so an ordinary
// "what" falls through.
func (d *Daemon) planLocativeWh(frame grammar.Frame, chem limbic.State) (string, bool) {
	if frame.LocPrep == "" || (frame.Wh != "what" && frame.Wh != "which") {
		return "", false
	}
	var grounds []*memory.Fragment
	addGround := func(t grammar.Term) {
		c := t.Concept
		if c == nil && t.Phrase != "" {
			c = d.resolveConcept(t.Phrase)
		}
		if c != nil {
			grounds = append(grounds, c)
		}
	}
	// In "what lives in the forest?", the prepositional ground ("forest") sits in
	// Patient while Agent may hold an unmapped verb token; check both and pick the
	// ground that holds figures under frame.LocPrep.
	addGround(frame.Patient)
	addGround(frame.Agent)
	for _, ground := range grounds {
		facts := d.gatherFacts(ground, "patient", frame.LocPrep)
		if len(facts) == 0 {
			continue
		}
		d.noteFocus(ground)
		groundName := d.conceptName(ground.ID, ground.Content, frame.Lang)
		type spatialChoice struct {
			name string
		}
		var native, fallback []spatialChoice
		for _, f := range facts {
			figure, isNative := d.spatialEntityName(f.coID, f.coGloss, frame.Lang)
			if isNative {
				native = append(native, spatialChoice{name: figure})
			} else {
				fallback = append(fallback, spatialChoice{name: figure})
			}
		}
		picked := native
		if len(picked) == 0 {
			picked = fallback
		}
		var clauses []string
		for _, ch := range picked {
			if cl, ok := d.locativeClause(frame.Lang, ch.name, frame.LocPrep, groundName, false, false, chem); ok {
				clauses = append(clauses, cl)
			}
		}
		if len(clauses) > 0 {
			return strings.Join(clauses, " "), true
		}
	}
	return "", false
}

// planWhere answers "where is X" and "where does X live" from the figure's
// locative relations: it walks the relations marked locative that X stands in
// as figure and speaks the place, "The leaf is on the tree." It returns false
// when X holds no place, so an event "where did X happen" falls through to the
// occurrence answer rather than a spatial one it has nothing for.
func (d *Daemon) planWhere(frame grammar.Frame, raw string, chem limbic.State) (string, bool) {
	lang := normalizeTongue(frame.Lang)
	figure := frame.Agent
	if figure.Concept == nil && figure.Phrase == "" {
		figure = frame.Patient
	}
	fc := figure.Concept
	if fc == nil && figure.Phrase != "" {
		fc = d.resolveCased(figure.Phrase, lang)
	}
	if fc == nil && raw != "" {
		toks, _ := grammar.Tokenize(raw)
		for _, t := range toks {
			if !d.gram.IsContentWord(lang, t) || clauseBoilerplateWords[t] {
				continue
			}
			if t == "live" || t == "lives" || t == "lived" || t == "yaşar" || t == "yaşıyor" || t == "bulunur" {
				continue
			}
			if c := d.resolveRoleArg(t, lang); c != nil && c.Category != "relation" {
				fc = c
				break
			}
		}
	}
	if fc == nil && (frame.Pro || frame.Alt || (d.gram.Profile(lang).ProDrop && d.topic != 0)) {
		fc = d.resolveProRef(lang, "", frame.Alt, frame.ProType)
	}
	if fc == nil {
		return "", false
	}
	d.noteFocus(fc)
	figName := d.conceptName(fc.ID, fc.Content, frame.Lang)
	type locEntry struct {
		prep   string
		ground string
	}
	var native, fallback []locEntry
	for _, f := range d.gatherFacts(fc, "agent", "") {
		if !d.factIsLocative(f.rel) {
			continue
		}
		ground, isNative := d.spatialEntityName(f.coID, f.coGloss, frame.Lang)
		// The relation's content is the canonical preposition (on/in/under/at): English
		// speaks it, Turkish maps it to a postposition or the locative case.
		entry := locEntry{prep: f.rel, ground: ground}
		if isNative {
			native = append(native, entry)
		} else {
			fallback = append(fallback, entry)
		}
	}
	picked := native
	if len(picked) == 0 {
		picked = fallback
	}
	var clauses []string
	for _, e := range picked {
		if clause, ok := d.locativeClause(frame.Lang, figName, e.prep, e.ground, len(clauses) > 0, false, chem); ok {
			clauses = append(clauses, clause)
		}
	}
	if len(clauses) == 0 {
		return "", false
	}
	return strings.Join(clauses, " "), true
}

// spatialEntityName resolves a spatial figure or ground concept into a clean
// spoken name in lang, reporting whether the concept carries a native name in
// lang. When no word of lang names the concept, it prefers a short English
// name or caption head over leaking a multi-word raw percept caption.
func (d *Daemon) spatialEntityName(id uint64, gloss, lang string) (string, bool) {
	lang = normalizeTongue(lang)
	if name := d.participantName(id, lang); name != "" {
		return name, true
	}
	if d.conceptNamedIn(id, lang) {
		return d.conceptName(id, gloss, lang), true
	}
	cand := d.borrowedName(id, gloss, lang)
	if cand != "" && cand != gloss && !strings.Contains(cand, " ") {
		return cand, false
	}
	if enWord := d.namingWord(id, "en"); enWord != "" {
		return enWord, false
	}
	if strings.Contains(gloss, " ") {
		if head := nounHead(gloss); head != "" {
			return head, false
		}
	}
	if cand != "" {
		return cand, false
	}
	return gloss, false
}
