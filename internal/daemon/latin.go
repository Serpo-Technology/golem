package daemon

import (
	"strings"

	"golem/internal/grammar"
	"golem/internal/memory"
)

// caseComparison reads a free-order/case-driven comparison ("X maior quam Y")
// in any case-driven language: the comparative adjective is recognized via the
// graph overrides, the noun before it is the subject, and the noun after it is
// the standard.
func (d *Daemon) caseComparison(lang, raw string) (subj *memory.Fragment, relWord string, std *memory.Fragment, ok bool) {
	tokens := strings.Fields(strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "?")))
	compIdx := -1
	for i, tok := range tokens {
		if _, _, _, pok := d.comparativeToPole(tok, lang); pok {
			compIdx, relWord = i, tok
			break
		}
	}
	if compIdx < 0 {
		return nil, "", nil, false
	}
	for i := 0; i < compIdx; i++ {
		if c := d.resolveConceptLang(tokens[i], lang); c != nil {
			subj = c
			break
		}
	}
	for i := compIdx + 1; i < len(tokens); i++ {
		if c := d.resolveConceptLang(tokens[i], lang); c != nil {
			std = c
			break
		}
	}
	return subj, relWord, std, subj != nil && std != nil
}

// comprehendComparisonCase stores a case-driven comparison statement on the
// shared scale.
func (d *Daemon) comprehendComparisonCase(lang, raw string, momentID uint64) bool {
	subj, relWord, std, ok := d.caseComparison(lang, raw)
	if !ok {
		return false
	}
	w := comprehendWeight * d.momentTrust(momentID)
	return d.storeComparison(grammar.Frame{Comparative: true, Lang: lang,
		Agent:   grammar.Term{Concept: subj},
		Patient: grammar.Term{Concept: std},
		Action:  grammar.Term{Phrase: relWord}}, momentID, w)
}

// planCaseComparison answers a comparison question in a case-driven tongue
// ("estne rosa maior quam viola") using memory-resident than/yes/no/dontknow
// surfaces.
func (d *Daemon) planCaseComparison(frame grammar.Frame, raw string) (string, bool) {
	lang := frame.Lang
	if !d.gram.CaseDriven(lang) || frame.Force != grammar.ForceQuestion {
		return "", false
	}
	subj, relWord, std, ok := d.caseComparison(lang, raw)
	if !ok {
		return "", false
	}
	d.noteFocus(subj)
	dontKnow := upperFirst(d.gram.Word(lang, "dontknow")) + "."
	if dontKnow == "." {
		dontKnow = "Nescio."
	}
	pole, scaleID, sign, pok := d.comparativeToPole(relWord, lang)
	if !pok {
		return d.withInvite(lang, dontKnow), true
	}
	sf, err := d.store.FragmentsByIDs([]uint64{scaleID})
	if err != nil || len(sf) != 1 {
		return d.withInvite(lang, dontKnow), true
	}
	_ = pole
	if subj.ID != std.ID {
		walkFrom, walkTo := subj.ID, std.ID
		if sign == "lt" {
			walkFrom, walkTo = std.ID, subj.ID
		}
		if d.comparesTransitively(sf[0], walkFrom, walkTo) {
			than := d.gram.Word(lang, "than")
			clause := d.conceptName(subj.ID, subj.Content, lang) + " " + relWord + " " + than + " " +
				d.conceptName(std.ID, std.Content, lang)
			return upperFirst(d.gram.Word(lang, "yes")) + ", " + clause + ".", true
		}
	}
	return upperFirst(d.gram.Word(lang, "no")) + ".", true
}

func (d *Daemon) ownGlossIn(c *memory.Fragment, lang string) string {
	if d.conceptNamedIn(c.ID, lang) {
		return d.conceptName(c.ID, c.Content, lang)
	}
	return c.Content
}

func (d *Daemon) latinPatientForm(id uint64, gloss string) string {
	if namers, err := d.store.LinksToRel([]uint64{id}, memory.RelNames); err == nil && len(namers) > 0 {
		ids := make([]uint64, 0, len(namers))
		for _, e := range namers {
			ids = append(ids, e.From)
		}
		if words, err := d.store.FragmentsByIDs(ids); err == nil {
			for _, w := range words {
				if w.Lang == "la" && strings.HasSuffix(w.Content, "em") {
					return w.Content
				}
			}
		}
	}
	return d.ownGlossIn(&memory.Fragment{ID: id, Content: gloss}, "la")
}

func (d *Daemon) latinRoleForm(role string, id uint64, gloss string) string {
	if role == "patient" {
		return d.latinPatientForm(id, gloss)
	}
	return d.ownGlossIn(&memory.Fragment{ID: id, Content: gloss}, "la")
}

func (d *Daemon) resolveCaseNoun(lang, tok string) *memory.Fragment {
	if c := d.resolveConceptLang(tok, lang); c != nil {
		return c
	}
	for _, base := range d.gram.CaseStems(lang, tok) {
		if c := d.resolveConceptLang(base, lang); c != nil {
			return c
		}
	}
	return nil
}

// planCaseDefinition answers a "what is X" definition question in a case-driven
// tongue (such as Latin "quid est equus") using memory-resident wh/cop/dontknow
// surfaces.
func (d *Daemon) planCaseDefinition(frame grammar.Frame, raw string) (string, bool) {
	lang := frame.Lang
	if !d.gram.CaseDriven(lang) {
		return "", false
	}
	toks := strings.Fields(strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "?")))
	copW := strings.ToLower(d.gram.Word(lang, "cop"))
	whatW := strings.ToLower(d.gram.WhSurface(lang, "what"))
	if len(toks) < 3 || toks[0] != whatW || (toks[1] != copW && toks[1] != "sunt") {
		return "", false
	}
	dontKnow := upperFirst(d.gram.Word(lang, "dontknow")) + "."
	if dontKnow == "." {
		dontKnow = "Nescio."
	}
	var c *memory.Fragment
	for _, t := range toks[2:] {
		if c = d.resolveCaseNoun(lang, t); c != nil {
			break
		}
	}
	if c == nil {
		return d.withInvite(lang, dontKnow), true
	}
	d.noteFocus(c)
	if cat := d.groundedKindIn(c.ID, lang); cat != nil {
		return upperFirst(d.ownGlossIn(c, lang)) + " " + copW + " " + d.ownGlossIn(cat, lang) + ".", true
	}
	return d.withInvite(lang, dontKnow), true
}

// planCaseIsA answers a copular membership question in a case-driven tongue
// (such as Latin "estne equus animal") using PolarStrip and memory-resident
// cop/than/yes/no surfaces.
func (d *Daemon) planCaseIsA(frame grammar.Frame, raw string) (string, bool) {
	lang := frame.Lang
	if !d.gram.CaseDriven(lang) {
		return "", false
	}
	clause, _, ok := d.polarClause(lang, raw)
	if !ok {
		return "", false
	}
	toks := strings.Fields(strings.ToLower(strings.TrimSpace(clause)))
	copW := strings.ToLower(d.gram.Word(lang, "cop"))
	if len(toks) < 3 || toks[0] != copW {
		return "", false
	}
	thanW := strings.ToLower(d.gram.Word(lang, "than"))
	var nouns []*memory.Fragment
	for _, t := range toks[1:] {
		if (thanW != "" && t == thanW) || d.isLatinComparativeWord(t) {
			return "", false
		}
		if c := d.resolveCaseNoun(lang, t); c != nil {
			nouns = append(nouns, c)
		}
	}
	if len(nouns) < 2 {
		return "", false
	}
	member, cat := nouns[0], nouns[1]
	yes := member.ID == cat.ID || d.isA(member.ID, cat.ID) || d.toldIsA(member.ID, cat.ID)
	d.noteFocus(member)
	memberName := d.ownGlossIn(member, lang)
	catName := d.ownGlossIn(cat, lang)
	copPos, okPos := d.gram.CopulaPerson(lang, "3sg", false)
	if !okPos {
		copPos = copW
	}
	copNeg, okNeg := d.gram.CopulaPerson(lang, "3sg", true)
	if !okNeg {
		copNeg = d.gram.Word(lang, "not") + " " + copW
	}
	if yes {
		return upperFirst(d.gram.Word(lang, "yes")) + ", " + memberName + " " + copPos + " " + catName + ".", true
	}
	return upperFirst(d.gram.Word(lang, "no")) + ", " + memberName + " " + copNeg + " " + catName + ".", true
}

// planLatinWhere answers "ubi est X" (where is X) by reading the figure's place from
// the locative relations and speaking it back as a Latin clause. It returns false when
// the clause asks no "ubi".
func (d *Daemon) planLatinWhere(raw string) (string, bool) {
	tokens := strings.Fields(strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "?")))
	hasUbi := false
	var figure *memory.Fragment
	for _, tok := range tokens {
		if tok == "ubi" {
			hasUbi = true
			continue
		}
		if tok == "est" {
			continue
		}
		if c := d.resolveConcept(tok); c != nil && figure == nil {
			figure = c
		}
	}
	if !hasUbi || figure == nil {
		return "", false
	}
	d.noteFocus(figure)
	figName := d.conceptName(figure.ID, figure.Content, "la")
	type locEntry struct {
		prep   string
		ground string
	}
	var native, fallback []locEntry
	for _, f := range d.gatherFacts(figure, "agent", "") {
		if !d.factIsLocative(f.rel) {
			continue
		}
		ground, isNative := d.spatialEntityName(f.coID, f.coGloss, "la")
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
		if cl, ok := d.locativeClause("la", figName, e.prep, e.ground, false, false, d.chem.Snapshot()); ok {
			clauses = append(clauses, cl)
		}
	}
	if len(clauses) == 0 {
		return "Nescio.", true
	}
	return strings.Join(clauses, " "), true
}

// latinWhClause reads a Latin role question: the interrogative names the case of the
// asked role (quis the nominative agent, quem and quid the accusative patient), and
// the rest of the clause carries the known argument and the verb. It returns the bare
// clause, the role asked after, and false when the utterance carries no interrogative.
func latinWhClause(raw string) (clause, askedRole string, ok bool) {
	s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), "?"))
	var rest []string
	for _, tok := range strings.Fields(s) {
		switch strings.ToLower(tok) {
		case "quis":
			askedRole = "agent"
		case "quem", "quid":
			askedRole = "patient"
		default:
			rest = append(rest, tok)
		}
	}
	if askedRole == "" || len(rest) < 2 {
		return "", "", false
	}
	return strings.Join(rest, " "), askedRole, true
}

// planLatinWh answers a Latin role question. The interrogative is stripped, the rest
// comprehended to find the known argument and the relation, and the asked role's
// fillers read from the proposition graph the same way the English "what did X chase"
// walk does, then spoken back as a Latin clause. It returns false when the clause
// carries no Latin interrogative, so other handling stands.
func (d *Daemon) planLatinWh(frame grammar.Frame, raw string) (string, bool) {
	if frame.Lang != "la" {
		return "", false
	}
	if line, ok := d.planLatinWhere(raw); ok {
		return line, true
	}
	clause, askedRole, ok := latinWhClause(raw)
	if !ok {
		return "", false
	}
	gap := func() (string, bool) { return d.withInvite("la", "Nescio."), true } // I do not know
	m, ok := d.gram.Comprehend("la", clause, d.resolveConcept, nil)
	if !ok {
		return gap()
	}
	knownRole := "agent"
	if askedRole == "agent" {
		knownRole = "patient"
	}
	known := m.Roles[knownRole]
	rel := d.resolveRelation(m.Relation.Phrase)
	if known.Concept == nil || rel == nil {
		return gap()
	}
	d.noteFocus(known.Concept)
	var clauses []string
	for _, f := range d.gatherFacts(known.Concept, knownRole, rel.Content) {
		roles := map[string]grammar.Term{
			knownRole: {Phrase: d.latinRoleForm(knownRole, known.Concept.ID, known.Concept.Content)},
			askedRole: {Phrase: d.latinRoleForm(askedRole, f.coID, f.coGloss)},
		}
		if line, ok := d.gram.SpeakDecl("la", grammar.Meaning{
			Relation: grammar.Term{Phrase: m.Relation.Phrase}, Roles: roles,
		}); ok {
			clauses = append(clauses, line)
		}
	}
	if len(clauses) == 0 {
		return gap()
	}
	return strings.Join(clauses, " "), true
}
