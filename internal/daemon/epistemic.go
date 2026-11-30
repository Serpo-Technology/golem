package daemon

import (
	"sort"
	"strings"

	"golem/internal/grammar"
	"golem/internal/memory"
)

// planEpistemic answers a reflexive question about what GOLEM itself knows in
// any language, driven by memory-resident speech:know verbs, polar/enclitic
// markers, factual nominalization rules (infl:<lang>:nom_fact), and
// surface:<lang>:know_* templates.
func (d *Daemon) planEpistemic(frame grammar.Frame, raw string) (string, bool) {
	if frame.Speech != "know" || frame.Wh != "" {
		return "", false
	}
	lang := frame.Lang
	if lang == "" {
		lang = "en"
	}
	pr := d.gram.Profile(lang)
	tokens, _ := grammar.Tokenize(raw)
	if len(tokens) < 2 {
		return "", false
	}

	// 1. Particle-question verb-final tongues (e.g. Turkish "kediyi biliyor musun"):
	// trailing fused 2sg polar particle + know verb, object precedes the verb.
	if pr.PolarQ == "particle" && d.gram.VerbFinal(lang) {
		if len(tokens) < 3 || !d.gram.IsPolarParticle(lang, tokens[len(tokens)-1]) {
			return "", false
		}
		// Decline 1st-person fused particles (e.g. "biliyor muyum" asks about the speaker).
		if clause, _, ok := d.polarClause(lang, raw); ok {
			if ct, _ := grammar.Tokenize(clause); len(ct) > 0 && d.deicticParticipant(ct[0]) == d.userID {
				return "", false
			}
		}
		obj := tokens[:len(tokens)-2]
		if len(obj) == 0 {
			if w := d.gram.Word(lang, "know_what"); w != "" {
				return w, true
			}
			return "Know what?", true
		}
		if line, ok := d.knowsNominalProposition(lang, obj); ok {
			return line, true
		}
		phrase := strings.Join(obj, " ")
		known := d.knowsThingInLang(lang, phrase)
		return d.formatKnowReply(lang, phrase, known), true
	}

	// 2. Enclitic-question tongues (e.g. Latin "scisne lupum", "scisne quod ..."):
	if pr.PolarQ == "enclitic" {
		if _, _, ok := d.polarClause(lang, raw); !ok {
			return "", false
		}
		rest := tokens[1:]
		compThat := strings.ToLower(strings.TrimSpace(d.gram.Word(lang, "comp_that")))
		if compThat != "" && len(rest) >= 4 && rest[0] == compThat {
			if line, ok := d.knowsPropositionInLang(lang, strings.Join(rest[1:], " ")); ok {
				return line, true
			}
		}
		obj := strings.Join(rest, " ")
		known := d.knowsThingInLang(lang, obj)
		return d.formatKnowReply(lang, obj, known), true
	}

	// 3. Intonation / pro-drop SVO tongues (e.g. Spanish "¿conoces el perro?"):
	if pr.PolarQ == "intonation" {
		if frame.Force != grammar.ForceQuestion {
			return "", false
		}
		obj := epistemicObjectAfterKnow(d.gram, lang, tokens)
		if obj == "" {
			if w := d.gram.Word(lang, "know_what"); w != "" {
				return w, true
			}
			return "Know what?", true
		}
		compThat := strings.ToLower(strings.TrimSpace(d.gram.Word(lang, "comp_that")))
		if compThat != "" {
			if sub, has := strings.CutPrefix(obj, compThat+" "); has {
				if line, ok := d.knowsPropositionInLang(lang, sub); ok {
					return line, true
				}
			}
		}
		known := d.knowsThingInLang(lang, obj)
		return d.formatKnowReply(lang, obj, known), true
	}

	// 4. Inversion / do-support tongues (e.g. English "do you know X", German "kennst du X"):
	subject := frame.Agent.Concept
	if subject == nil || !d.isParticipant(subject.ID) {
		return "", false
	}
	if subject.ID != d.selfID {
		if w := d.gram.Word(lang, "know_other"); w != "" {
			return w, true
		}
		return "I cannot tell what you know.", true
	}
	thing := epistemicComplement(raw)
	if lang != "en" {
		if obj := epistemicObjectAfterKnow(d.gram, lang, tokens); obj != "" {
			thing = obj
		}
	}
	if thing == "" {
		if w := d.gram.Word(lang, "know_what"); w != "" {
			return w, true
		}
		return "Know what?", true
	}
	compThat := strings.ToLower(strings.TrimSpace(d.gram.Word(lang, "comp_that")))
	propClause := thing
	if compThat != "" {
		propClause = strings.TrimPrefix(propClause, compThat+" ")
	}
	if line, ok := d.knowsPropositionInLang(lang, propClause); ok {
		return line, true
	}
	known := d.knowsThingInLang(lang, thing)
	return d.formatKnowReply(lang, thing, known), true
}

func epistemicObjectAfterKnow(p *grammar.Params, lang string, tokens []string) string {
	// Skip leading know verb and any subject pronoun right after it.
	start := 0
	for i, tok := range tokens {
		if p.WordClass(lang, tok) == "speech" {
			start = i + 1
			break
		}
	}
	for start < len(tokens) && p.WordClass(lang, tokens[start]) == "deixis" {
		start++
	}
	if start >= len(tokens) {
		return ""
	}
	return strings.Join(tokens[start:], " ")
}

func (d *Daemon) formatKnowReply(lang, obj string, known bool) string {
	key := "know_no"
	if known {
		key = "know_yes"
	}
	if tpl := d.gram.Word(lang, key); tpl != "" {
		return strings.ReplaceAll(tpl, "{obj}", obj)
	}
	if known {
		return "Yes, I know " + obj + "."
	}
	return "No, I do not know " + obj + "."
}

func (d *Daemon) formatKnowPropReply(lang, clause string, known bool) string {
	key := "know_prop_no"
	if known {
		key = "know_prop_yes"
	}
	if tpl := d.gram.Word(lang, key); tpl != "" {
		return strings.ReplaceAll(tpl, "{clause}", clause)
	}
	if known {
		return "Yes, I know that " + clause + "."
	}
	return "No, I do not know that " + clause + "."
}

func (d *Daemon) knowsThingInLang(lang, phrase string) bool {
	if d.knowsThing(phrase) {
		return true
	}
	for _, base := range d.gram.CaseStems(lang, phrase) {
		if d.knowsThing(base) {
			return true
		}
	}
	// Strip leading determiner for languages whose objects carry articles ("el perro").
	if toks, _ := grammar.Tokenize(phrase); len(toks) > 1 && d.gram.WordClass(lang, toks[0]) == "det" {
		bare := strings.Join(toks[1:], " ")
		if d.knowsThing(bare) {
			return true
		}
	}
	return false
}

// epistemicComplement reads the object of a "do you know" question: the text after the
// auxiliary, the participant subject, and the know verb, the way polarClause strips a polar
// question's marker down to its bare clause.
func epistemicComplement(raw string) string {
	tokens := strings.Fields(strings.ToLower(strings.Trim(raw, " ?.!")))
	if len(tokens) < 4 {
		return ""
	}
	return strings.Join(tokens[3:], " ")
}

// knowsThing reports whether GOLEM knows the thing a phrase names, in either of the
// two ways a thing comes to be known. By acquaintance: the concept has a positive
// grounding tally, a thing GOLEM has perceived. By description: the concept fills a
// role in a told proposition, a thing GOLEM was told a fact about.
func (d *Daemon) knowsThing(phrase string) bool {
	c := d.resolveConcept(phrase)
	if c == nil {
		return false
	}
	if tally, err := d.store.GroundingTally(); err == nil && tally[c.ID] > 0 {
		return true
	}
	return d.participatesInProposition(c.ID)
}

// participatesInProposition reports whether the concept stands as the agent or
// patient of a grounded proposition, the edge a told fact lays and consolidation
// spares from the groundless-concept sweep.
func (d *Daemon) participatesInProposition(id uint64) bool {
	for _, role := range []string{memory.RelAgent, memory.RelPatient} {
		if edges, err := d.store.LinksToRel([]uint64{id}, role); err == nil && len(edges) > 0 {
			return true
		}
	}
	return false
}

// knowsNominalProposition answers a nominalized factual proposition object
// (such as Turkish "<subject-GEN> <object-ACC> <verb-nom_fact> biliyor musun")
// using memory-resident infl:<lang>:nom_fact analysis.
func (d *Daemon) knowsNominalProposition(lang string, tokens []string) (string, bool) {
	if len(tokens) < 3 {
		return "", false
	}
	stems := d.gram.AnalyzeFeature(lang, "nom_fact", tokens[len(tokens)-1])
	if len(stems) == 0 {
		return "", false
	}
	var rel *memory.Fragment
	for _, stem := range stems {
		if r := d.resolveRelation(stem); r != nil {
			rel = r
			break
		}
	}
	if rel == nil {
		return "", false
	}
	subject := d.resolveCasedIn(lang, "gen", tokens[0])
	patient := d.resolveCasedIn(lang, "acc", strings.Join(tokens[1:len(tokens)-1], " "))
	if subject == nil || patient == nil {
		return "", false
	}
	echo := strings.Join(tokens, " ")
	belief, _, _, _ := d.assessProposition(subject, rel.Content, patient)
	return d.formatKnowPropReply(lang, echo, belief == beliefObserved), true
}

func (d *Daemon) resolveCasedIn(lang, feat, phrase string) *memory.Fragment {
	if feat == "gen" {
		if cands, ok := d.gram.GenitiveGround(lang, phrase); ok {
			for _, c := range cands {
				if r := d.resolveConceptLang(c, lang); r != nil {
					return r
				}
			}
		}
	}
	for _, base := range d.gram.AnalyzeFeature(lang, feat, phrase) {
		if r := d.resolveConceptLang(base, lang); r != nil {
			return r
		}
	}
	for _, base := range d.gram.CaseStems(lang, phrase) {
		if r := d.resolveConceptLang(base, lang); r != nil {
			return r
		}
	}
	return d.resolveConceptLang(phrase, lang)
}

// knowsPropositionInLang answers whether GOLEM holds a proposition named as the
// object of know in any language, using memory-resident know_prop_yes/no templates.
func (d *Daemon) knowsPropositionInLang(lang, clause string) (string, bool) {
	m, ok := d.gram.Comprehend(lang, clause, d.resolveIn(lang), nil)
	if !ok {
		return "", false
	}
	agent, patient := m.Roles["agent"], m.Roles["patient"]
	rel := d.resolveRelation(m.Relation.Phrase)
	if agent.Concept == nil || patient.Concept == nil || rel == nil {
		return "", false
	}
	echo := clause
	if lang == "en" {
		if line, spoke := d.gram.Speak("en", grammar.Meaning{
			Relation: grammar.Term{Phrase: d.relationName(rel.Content, "en")},
			Roles: map[string]grammar.Term{
				"agent":   {Phrase: d.conceptName(agent.Concept.ID, agent.Concept.Content, "en"), Definite: true},
				"patient": {Phrase: d.conceptName(patient.Concept.ID, patient.Concept.Content, "en"), Definite: true},
			},
			Past: m.Past,
		}); spoke {
			echo = lowerFirst(strings.TrimSuffix(strings.TrimSpace(line), "."))
		}
	}
	belief, _, _, _ := d.assessProposition(agent.Concept, rel.Content, patient.Concept)
	return d.formatKnowPropReply(lang, echo, belief == beliefObserved), true
}

// planKnowledgeQuery answers the open epistemic wh-question off the frame: the know verb
// marks the clause (frame.Speech == "know") and a wh word makes it the open form; the object
// tells the two readings apart. "what do you know about X" names X as the patient and
// describes it; the bare "what do you know" names nothing and reports the whole graph. English,
// Turkish, and Latin all derive the wh word now (what, ne, quid), so the bare summary routes
// here in every tongue; the Latin about-form still reads its de-X object off the surface until
// the preposition is parsed onto the patient.
func (d *Daemon) planKnowledgeQuery(frame grammar.Frame, raw string) (string, bool) {
	if frame.Speech != "know" || frame.Wh != "what" {
		return "", false
	}
	if focus := d.patientFocus(frame); focus != nil {
		d.turnFocus = focus.ID
		return d.describeConcept(frame, focus), true
	}
	if frame.Pro || frame.Alt {
		if focus := d.resolveProRef(frame.Lang, "", frame.Alt, frame.ProType); focus != nil {
			d.turnFocus = focus.ID
			return d.describeConcept(frame, focus), true
		}
	}
	// If the question carried an explicit topic marker ("about X", "X hakkında")
	// that did not resolve above, decline to planSemanticConversation rather than
	// dumping the whole knowledge summary.
	if hasThinkTopic(raw) {
		return "", false
	}
	return d.knowledgeSummary(frame.Lang), true
}

// planKnowledgeSummary answers the open "what do you know" for the one surface not yet read
// off the frame: the Turkish neler variant, whose wh word is not seeded. The English, Turkish
// ne, and Latin quid forms route through planKnowledgeQuery.
func (d *Daemon) planKnowledgeSummary(raw string) (string, bool) {
	switch strings.ToLower(strings.Trim(strings.TrimSpace(raw), " ?.!")) {
	case "neler biliyorsun":
		return d.knowledgeSummary("tr"), true
	}
	return "", false
}

// knowledgeSummary reads the concept layer into a short self-report: the kinds are
// the abstractions GOLEM has formed, the actions its verbal relations. System
// concepts (the participants, the faculties) are left out, and gradable and
// placing relations are kept out of the action list so it reads as things done.
func (d *Daemon) knowledgeSummary(lang string) string {
	concepts, err := d.store.Concepts()
	if err != nil {
		return notLearnedMuch(lang)
	}
	prefix := "abs:" + lang + ":"
	var kinds, actions []string
	for _, c := range concepts {
		if d.isSystemConcept(c.ID) {
			continue
		}
		switch {
		case strings.HasPrefix(c.Template, prefix):
			// A kind to report is a superordinate in this tongue: an abstraction over
			// several members whose own word heads none of them ("animal" over the
			// dog and the cat, where a basic-level shadow's word heads its own
			// percept). The template lemma names it, free of the inherited-member
			// gloss that can otherwise pollute a category's spoken name; only the
			// tongue asked is read, so each kind is named once in its own language.
			// A reported kind generalizes over several members (three or more), which
			// keeps a real superordinate ("hayvan" over the animals) and leaves out a
			// two-member collision an abstraction sometimes forms by accident.
			lemma, _ := abstractionLemma(c.Template)
			if members := d.categoryMembers(c.ID); distinctIDs(members) >= 3 && !d.headsCorePercept(lemma, members) {
				kinds = append(kinds, lemma)
			}
		case c.Category == "relation" && d.verbalRelation(c.ID):
			actions = append(actions, d.relationName(c.Content, lang))
		}
	}
	line := summaryLine(lang, capWords(kinds, 5), capWords(actions, 5))
	// What GOLEM has reasoned out, beyond what it was told: the census shows knowledge grown by
	// working things out, spoken firm and labeled as reasoned.
	if derived := d.derivedSummaryLine(lang); derived != "" {
		line = strings.TrimRight(line, " ") + " " + derived + "."
	}
	return line
}

// summaryLine phrases the kinds and actions GOLEM holds in each tongue. English
// names both, the kinds and how the things in them act; Turkish and Latin name the
// kinds, the verb-list phrasing their grammars want left for later.
func summaryLine(lang string, kinds, actions []string) string {
	switch lang {
	case "tr":
		if len(kinds) == 0 {
			return notLearnedMuch("tr")
		}
		return upperFirst(joinAndLang("tr", kinds) + " gibi türleri biliyorum.")
	case "la":
		if len(kinds) == 0 {
			return notLearnedMuch("la")
		}
		return upperFirst(joinAndLang("la", kinds) + " novi.")
	}
	var parts []string
	if len(kinds) > 0 {
		parts = append(parts, "about kinds like "+grammar.JoinAnd(kinds))
	}
	if len(actions) > 0 {
		parts = append(parts, "how they "+grammar.JoinAnd(actions))
	}
	if len(parts) == 0 {
		return notLearnedMuch("en")
	}
	return "I know " + strings.Join(parts, ", and ") + "."
}

// notLearnedMuch is the honest gap a thin brain gives, spoken in the asked tongue.
func notLearnedMuch(lang string) string {
	switch lang {
	case "tr":
		return "Henüz pek bir şey bilmiyorum."
	case "la":
		return "Parum novi."
	}
	return "I have not learned much yet."
}

// joinAndLang coordinates a list with the tongue's conjunction, "and", "ve", "et".
func joinAndLang(lang string, items []string) string {
	and := "and"
	switch lang {
	case "tr":
		and = "ve"
	case "la":
		and = "et"
	}
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	case 2:
		return items[0] + " " + and + " " + items[1]
	default:
		return strings.Join(items[:len(items)-1], ", ") + " " + and + " " + items[len(items)-1]
	}
}

// distinctIDs counts the unique ids in a slice, so a category is weighed by how
// many different things it generalizes, not how many grounding edges it carries.
func distinctIDs(ids []uint64) int {
	seen := make(map[uint64]bool, len(ids))
	for _, id := range ids {
		seen[id] = true
	}
	return len(seen)
}

// capWords sorts a set of names, drops duplicates, and keeps at most n, so a
// self-report reads as a short, stable list of examples rather than a dump.
func capWords(words []string, n int) []string {
	sort.Strings(words)
	out := words[:0]
	var last string
	for _, w := range words {
		if w == "" || w == last {
			continue
		}
		out = append(out, w)
		last = w
	}
	if len(out) > n {
		out = out[:n]
	}
	return out
}
