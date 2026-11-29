package grammar

import (
	"sort"
	"strings"

	"golem/internal/memory"
)

// ClausePattern is a memory-resident surface pattern for comprehending or
// realizing a clause family (locative, possession, comparative, part-whole)
// without language-specific Go code.
type ClausePattern struct {
	Name   string
	Slots  []string
	Weight float64
}

// ClauseMatch holds the concepts and closed-class canonical markers bound by
// MatchClausePattern.
type ClauseMatch struct {
	Pattern  string
	Concepts map[string]*memory.Fragment
	Strings  map[string]string
	Negate   bool
}

// Languages returns every language code currently represented in compiled
// grammar memory, sorted alphabetically.
func (p *Params) Languages() []string {
	p = p.get()
	seen := map[string]bool{}
	for k := range p.categories {
		if k != "" {
			seen[k] = true
		}
	}
	for k := range p.profiles {
		if k != "" {
			seen[k] = true
		}
	}
	for k := range p.surface {
		if k != "" {
			seen[k] = true
		}
	}
	for k := range p.morphRules {
		if k != "" {
			seen[k] = true
		}
	}
	for k := range p.patterns {
		if k != "" {
			seen[k] = true
		}
	}
	return sortedKeys(seen)
}

// PrepositionFor returns a language's surface spatial preposition for a
// canonical relation (on, in, under), reading memory-resident prep:<lang>:<rel>
// nodes first and falling back to seeded fn:locative words.
func (p *Params) PrepositionFor(lang, canonical string) (string, bool) {
	p = p.get()
	if lang == "" {
		lang = "en"
	}
	if w, ok := p.preps[lang][canonical]; ok && w != "" {
		return w, true
	}
	if p.LocativePrep(lang, canonical) {
		return canonical, true
	}
	return "", false
}

// Preposition maps a surface spatial preposition in a language back to its
// canonical relation name (on, in, under), so spatial clauses in any tongue
// join the shared locative relation concept.
func (p *Params) Preposition(lang, surface string) (string, bool) {
	p = p.get()
	if lang == "" {
		lang = "en"
	}
	low := strings.ToLower(strings.TrimSpace(surface))
	if canon, ok := p.prepRev[lang][low]; ok && canon != "" {
		return canon, true
	}
	if p.LocativePrep(lang, low) {
		return low, true
	}
	return "", false
}

// IsPossessionVerb reports whether a verb lemma in a language denotes
// possession (have, own, possess, tener, haben), read from poss:<lang>:<lemma>
// memory nodes.
func (p *Params) IsPossessionVerb(lang, lemma string) bool {
	p = p.get()
	if lang == "" {
		lang = "en"
	}
	low := strings.ToLower(strings.TrimSpace(lemma))
	if p.possVerbs[lang][low] {
		return true
	}
	if lang != "en" && p.possVerbs["en"][low] {
		return false
	}
	return false
}

// CopulaPerson returns the agreeing copula form for a grammatical person
// (1sg, 2sg, 1pl, 3sg) in a language, negated when negate is true. It returns
// ok=true whenever memory defines that person slot (even if empty for a
// zero-copula affirmative).
func (p *Params) CopulaPerson(lang, person string, negate bool) (string, bool) {
	p = p.get()
	if lang == "" {
		lang = "en"
	}
	key := person
	if negate {
		key += ".neg"
	}
	if form, ok := p.personCop[lang][key]; ok {
		return form, true
	}
	return "", false
}

// IsPolarParticle reports whether tok is a polar question particle (or fused
// person-inflected question particle) in lang.
func (p *Params) IsPolarParticle(lang, tok string) bool {
	p = p.get()
	if lang == "" {
		lang = "en"
	}
	low := strings.ToLower(strings.TrimSpace(tok))
	if p.polarParts[lang][low] {
		return true
	}
	if _, ok := p.polarFused[lang][low]; ok {
		return true
	}
	return false
}

// PolarStrip reads a yes/no question into the bare declarative clause it asks
// about and reports whether a past auxiliary carried tense. The strategy is
// read from the language's typology profile (particle, enclitic, inversion,
// intonation) and its memory-resident question markers.
func (p *Params) PolarStrip(lang, raw string) (clause string, pastAux, ok bool) {
	p = p.get()
	if lang == "" {
		lang = "en"
	}
	hasQ := strings.Contains(raw, "?") || strings.Contains(raw, "¿")
	s := strings.TrimSpace(strings.TrimLeft(strings.TrimRight(strings.TrimSpace(raw), "?"), "¿"))
	tokens := strings.Fields(s)
	if len(tokens) < 2 {
		return "", false, false
	}

	mode := p.Profile(lang).PolarQ
	if mode == "" {
		switch lang {
		case "tr":
			mode = "particle"
		case "la":
			mode = "enclitic"
		default:
			mode = "inversion"
		}
	}

	switch mode {
	case "particle":
		last := strings.ToLower(cleanToken(tokens[len(tokens)-1]))
		if p.polarParts[lang][last] {
			return strings.Join(tokens[:len(tokens)-1], " "), false, true
		}
		if pron, fused := p.polarFused[lang][last]; fused {
			rest := tokens[:len(tokens)-1]
			if len(rest) == 0 {
				return "", false, false
			}
			firstLow := strings.ToLower(cleanToken(rest[0]))
			if p.category(lang, firstLow) != catDeixis {
				rest = append([]string{pron}, rest...)
			}
			return strings.Join(rest, " "), false, true
		}
		return "", false, false

	case "enclitic":
		enclitics := p.polarEnclitics[lang]
		if len(enclitics) == 0 {
			return "", false, false
		}
		for i, tok := range tokens {
			low := strings.ToLower(tok)
			for _, enc := range enclitics {
				if strings.HasSuffix(low, enc) && len([]rune(low)) > len([]rune(enc))+1 {
					cp := append([]string(nil), tokens...)
					cp[i] = tok[:len(tok)-len(enc)]
					return strings.Join(cp, " "), false, true
				}
			}
		}
		return "", false, false

	case "intonation":
		if !hasQ {
			return "", false, false
		}
		for _, tok := range tokens {
			if p.category(lang, strings.ToLower(cleanToken(tok))) == catWh {
				return "", false, false
			}
		}
		// Copula-initial questions ("¿es un perro un animal?") belong to the
		// copular / is-a planner, not the verb-clause polar stripper.
		if p.category(lang, strings.ToLower(cleanToken(tokens[0]))) == catCop {
			return "", false, false
		}
		return strings.Join(tokens, " "), false, true

	default: // inversion (English do-support or V2 verb-initial inversion)
		if len(tokens) < 3 {
			return "", false, false
		}
		lead := strings.ToLower(cleanToken(tokens[0]))
		if kind, hasAux := p.polarAux[lang][lead]; hasAux {
			switch kind {
			case "past":
				return strings.Join(tokens[1:], " "), true, true
			case "pres":
				return strings.Join(tokens[1:], " "), false, true
			case "pres_pro":
				second := strings.ToLower(cleanToken(tokens[1]))
				if p.category(lang, second) == catDeixis || hasQ || (len(tokens) >= 4 && p.category(lang, second) != catDet) {
					return strings.Join(tokens[1:], " "), false, true
				}
				return "", false, false
			}
		}
		// V2 verb-initial inversion for languages without do-support (e.g. German
		// "jagt der hund die katze?"): when a question opens with a finite content
		// verb followed by a subject NP, re-seat the verb after the subject NP so
		// standard SVO comprehension reads the proposition cleanly.
		if hasQ && len(p.polarAux[lang]) == 0 && p.category(lang, lead) == "" {
			for _, tok := range tokens {
				if p.category(lang, strings.ToLower(cleanToken(tok))) == catWh {
					return "", false, false
				}
			}
			subjEnd := 2
			if len(tokens) >= 4 && p.category(lang, strings.ToLower(cleanToken(tokens[1]))) == catDet {
				subjEnd = 3
			}
			if subjEnd < len(tokens) {
				reordered := make([]string, 0, len(tokens))
				reordered = append(reordered, tokens[1:subjEnd]...)
				reordered = append(reordered, tokens[0])
				reordered = append(reordered, tokens[subjEnd:]...)
				return strings.Join(reordered, " "), false, true
			}
		}
		return "", false, false
	}
}

// DefiniteForm marks a gloss definite for languages that carry a definite
// article ("the tree", "el perro", "der hund") and leaves bare nouns untouched
// for article-free tongues (Turkish, Latin).
func (p *Params) DefiniteForm(lang, gloss string) string {
	p = p.get()
	if gloss == "" {
		return ""
	}
	if lang == "" {
		lang = "en"
	}
	if p.Profile(lang).Article == "none" {
		return gloss
	}
	if art := p.Article(lang); art != "" {
		lead := strings.ToLower(strings.Fields(gloss)[0])
		if p.category(lang, lead) == catDet {
			return gloss
		}
		return art + " " + gloss
	}
	if lang == "en" {
		return "the " + gloss
	}
	return gloss
}

// HasClausePatterns reports whether memory defines any pat:<lang>:<family>:*
// patterns for the given language and family.
func (p *Params) HasClausePatterns(lang, family string) bool {
	p = p.get()
	if lang == "" {
		lang = "en"
	}
	return len(p.patterns[lang][family]) > 0
}

// MatchClausePattern matches a token sequence against every memory-resident
// pattern in pat:<lang>:<family>:* (ordered by weight descending, then name)
// and returns the first complete grounded match.
func (p *Params) MatchClausePattern(lang, family string, tokens []string, resolve func(string) *memory.Fragment) (ClauseMatch, bool) {
	p = p.get()
	if lang == "" {
		lang = "en"
	}
	pats := p.patterns[lang][family]
	if len(pats) == 0 || len(tokens) == 0 {
		return ClauseMatch{}, false
	}
	for _, pat := range pats {
		if strings.HasPrefix(pat.Name, "say") {
			continue // realization-only pattern
		}
		m := ClauseMatch{
			Pattern:  pat.Name,
			Concepts: map[string]*memory.Fragment{},
			Strings:  map[string]string{},
		}
		if p.matchPatternAt(lang, pat.Slots, 0, tokens, 0, resolve, &m) {
			return m, true
		}
	}
	return ClauseMatch{}, false
}

func (p *Params) matchPatternAt(lang string, slots []string, si int, tokens []string, ti int, resolve func(string) *memory.Fragment, m *ClauseMatch) bool {
	if si == len(slots) {
		return ti == len(tokens)
	}
	spec := slots[si]
	optional := strings.HasSuffix(spec, "?")
	if optional {
		spec = strings.TrimSuffix(spec, "?")
	}

	// Try matching the current slot; if optional and skipping succeeds, allow skip.
	if ti < len(tokens) {
		tok := strings.ToLower(tokens[ti])
		switch {
		case spec == "{cop}":
			copW := strings.ToLower(p.Word(lang, "cop"))
			if p.category(lang, tok) == catCop || (copW != "" && tok == copW) {
				if p.matchPatternAt(lang, slots, si+1, tokens, ti+1, resolve, m) {
					return true
				}
			}
		case spec == "{neg}":
			if p.category(lang, tok) == catNeg {
				prev := m.Negate
				m.Negate = true
				if p.matchPatternAt(lang, slots, si+1, tokens, ti+1, resolve, m) {
					return true
				}
				m.Negate = prev
			}
		case spec == "{exist}":
			if p.Existential(lang, tok) {
				if p.matchPatternAt(lang, slots, si+1, tokens, ti+1, resolve, m) {
					return true
				}
			}
		case spec == "{than}":
			if p.category(lang, tok) == catThan {
				if p.matchPatternAt(lang, slots, si+1, tokens, ti+1, resolve, m) {
					return true
				}
			}
		case spec == "{prep:loc}":
			if canon, ok := p.Preposition(lang, tok); ok {
				prev, had := m.Strings["prep"]
				m.Strings["prep"] = canon
				if p.matchPatternAt(lang, slots, si+1, tokens, ti+1, resolve, m) {
					return true
				}
				if had {
					m.Strings["prep"] = prev
				} else {
					delete(m.Strings, "prep")
				}
			}
		case spec == "{post:loc}":
			if canon, ok := p.Postposition(lang, tok); ok {
				prev, had := m.Strings["prep"]
				m.Strings["prep"] = canon
				if p.matchPatternAt(lang, slots, si+1, tokens, ti+1, resolve, m) {
					return true
				}
				if had {
					m.Strings["prep"] = prev
				} else {
					delete(m.Strings, "prep")
				}
			}
		case strings.HasPrefix(spec, "{") && strings.HasSuffix(spec, "}"):
			inner := spec[1 : len(spec)-1]
			role, feat, _ := strings.Cut(inner, ":")
			// Allow an optional leading determiner inside a role NP ("el perro", "die katze").
			startTi := ti
			if p.category(lang, tok) == catDet && ti+1 < len(tokens) {
				startTi = ti + 1
			}
			// Try 1-token span (and 2-token compound span when no case feature is required).
			maxEnd := startTi + 1
			if feat == "" && startTi+2 <= len(tokens) {
				maxEnd = startTi + 2
			}
			for endTi := startTi + 1; endTi <= maxEnd; endTi++ {
				span := strings.ToLower(strings.Join(tokens[startTi:endTi], " "))
				c := p.resolveSlotConcept(lang, span, feat, resolve)
				if c == nil {
					continue
				}
				prevC, hadC := m.Concepts[role]
				prevS, hadS := m.Strings[role]
				m.Concepts[role] = c
				m.Strings[role] = span
				if p.matchPatternAt(lang, slots, si+1, tokens, endTi, resolve, m) {
					return true
				}
				if hadC {
					m.Concepts[role] = prevC
				} else {
					delete(m.Concepts, role)
				}
				if hadS {
					m.Strings[role] = prevS
				} else {
					delete(m.Strings, role)
				}
			}
		default:
			if tok == strings.ToLower(spec) {
				if p.matchPatternAt(lang, slots, si+1, tokens, ti+1, resolve, m) {
					return true
				}
			}
		}
	}
	if optional {
		return p.matchPatternAt(lang, slots, si+1, tokens, ti, resolve, m)
	}
	return false
}

func (p *Params) resolveSlotConcept(lang, span, feat string, resolve func(string) *memory.Fragment) *memory.Fragment {
	if resolve == nil || span == "" {
		return nil
	}
	if feat == "" {
		if c := resolve(span); c != nil {
			return c
		}
		for _, stem := range p.CaseStems(lang, span) {
			if stem != span {
				if c := resolve(stem); c != nil {
					return c
				}
			}
		}
		return nil
	}
	// Case-featured slot: require the morphological feature to be present on the
	// surface token so bare nouns never masquerade as cased grounds or owners.
	var cands []string
	switch feat {
	case "gen":
		if gs, ok := p.GenitiveGround(lang, span); ok {
			cands = append(cands, gs...)
		}
	case "poss3":
		if ps, ok := p.PossessiveGround(lang, span); ok {
			cands = append(cands, ps...)
		}
	case "loc":
		if stem, ok := p.LocativeGround(lang, span); ok {
			cands = append(cands, stem)
		}
	}
	cands = append(cands, p.AnalyzeFeature(lang, feat, span)...)
	seen := map[string]bool{}
	for _, cand := range cands {
		if cand == "" || seen[cand] {
			continue
		}
		seen[cand] = true
		if c := resolve(cand); c != nil {
			return c
		}
	}
	return nil
}

// RealizeClausePattern renders a named memory-resident realization pattern
// (pat:<lang>:<family>:<name>) by filling its slots and formatting as a
// capitalized sentence.
func (p *Params) RealizeClausePattern(lang, family, name string, slots map[string]string) (string, bool) {
	p = p.get()
	if lang == "" {
		lang = "en"
	}
	for _, pat := range p.patterns[lang][family] {
		if pat.Name != name {
			continue
		}
		var out []string
		for _, spec := range pat.Slots {
			if !strings.HasPrefix(spec, "{") || !strings.HasSuffix(spec, "}") {
				out = append(out, spec)
				continue
			}
			inner := spec[1 : len(spec)-1]
			key, mod, _ := strings.Cut(inner, ":")
			var piece string
			switch {
			case inner == "prep:loc":
				w, ok := p.PrepositionFor(lang, slots["prep"])
				if !ok {
					w = slots["prep"]
				}
				piece = w
			case inner == "post:loc":
				w, ok := p.PostpositionFor(lang, slots["prep"])
				if !ok {
					return "", false
				}
				piece = w
			case inner == "cop":
				piece = p.Word(lang, "cop")
				if piece == "" {
					piece = slots["cop"]
				}
			case inner == "neg":
				piece = p.Word(lang, "notcompare")
				if piece == "" {
					piece = p.Word(lang, "not")
				}
			case inner == "than":
				piece = p.Word(lang, "than")
			case inner == "exist":
				piece = p.Word(lang, "exist")
			default:
				val := slots[key]
				if val == "" {
					return "", false
				}
				switch mod {
				case "":
					piece = val
				case "def":
					piece = p.DefiniteForm(lang, val)
				case "indef":
					piece = p.IndefiniteIn(lang, val)
				case "gen":
					piece = p.Genitive(lang, val)
				case "loc":
					piece = p.Locative(lang, val)
				case "abl":
					piece = p.Ablative(lang, val)
				case "poss3":
					piece = p.Possessive(lang, val)
				default:
					if inf, ok := p.InflectMemory(lang, mod, val); ok {
						piece = inf
					} else {
						piece = val
					}
				}
			}
			if piece != "" {
				out = append(out, piece)
			}
		}
		if len(out) == 0 {
			return "", false
		}
		return Sentence(strings.Join(out, " ")), true
	}
	return "", false
}

func (p *Params) addPattern(lang, family, name, spec string, weight float64) {
	if lang == "" || family == "" || name == "" {
		return
	}
	slots := strings.Fields(spec)
	if len(slots) == 0 {
		return
	}
	if p.patterns[lang] == nil {
		p.patterns[lang] = map[string][]ClausePattern{}
	}
	p.patterns[lang][family] = append(p.patterns[lang][family], ClausePattern{
		Name:   name,
		Slots:  slots,
		Weight: weight,
	})
}

func (p *Params) finalizePatterns() {
	for _, fams := range p.patterns {
		for fam, list := range fams {
			sort.SliceStable(list, func(i, j int) bool {
				if list[i].Weight != list[j].Weight {
					return list[i].Weight > list[j].Weight
				}
				return list[i].Name < list[j].Name
			})
			fams[fam] = list
		}
	}
}

// ablativeComparativeParts reads a zero-copula postpositional comparison
// ("kedi fareden büyük" / "kedi fareden daha büyük mü") using memory-resident
// ablative analysis, polar question particles, and comparative degree particle.
func (p *Params) ablativeComparativeParts(lang string, tokens []string) (rel, subject, standard string, ask, ok bool) {
	if lang == "tr" {
		return p.trComparativeParts(tokens)
	}
	abl := -1
	var stdStem string
	for i, tok := range tokens {
		if cands := p.AnalyzeFeature(lang, "abl", tok); len(cands) > 0 {
			abl, stdStem = i, cands[0]
			break
		}
	}
	if abl <= 0 || abl >= len(tokens)-1 {
		return "", "", "", false, false
	}
	if p.category(lang, tokens[abl+1]) == catRel {
		return "", "", "", false, false
	}
	moreW := p.Word(lang, "more")
	var adj []string
	for _, tok := range tokens[abl+1:] {
		if p.IsPolarParticle(lang, tok) {
			ask = true
			continue
		}
		if moreW != "" && tok == moreW {
			continue
		}
		if p.category(lang, tok) == catNeg {
			continue
		}
		adj = append(adj, tok)
	}
	if len(adj) == 0 {
		return "", "", "", false, false
	}
	rel = strings.Join(adj, " ")
	standard = stdStem
	subject = strings.Join(tokens[:abl], " ")
	if subject == "" || standard == "" {
		return "", "", "", false, false
	}
	return rel, subject, standard, ask, true
}

// zeroCopulaQuestionParts reads a predicate-nominal question in a zero-copula
// particle-question tongue ("kedi bir hayvan mı").
func (p *Params) zeroCopulaQuestionParts(lang string, tokens []string) (member, cat string, ok bool) {
	if lang == "tr" {
		return p.trCopularQuestionParts(tokens)
	}
	n := len(tokens)
	if n < 3 || !p.IsPolarParticle(lang, tokens[n-1]) {
		return "", "", false
	}
	var nom []string
	for _, tok := range tokens[:n-1] {
		if p.category(lang, tok) == catDet {
			continue
		}
		nom = append(nom, tok)
	}
	if len(nom) != 2 {
		return "", "", false
	}
	for _, tok := range nom {
		if p.category(lang, tok) != "" {
			return "", "", false
		}
		if len(p.AnalyzeFeature(lang, "loc", tok)) > 0 || len(p.AnalyzeFeature(lang, "gen", tok)) > 0 {
			return "", "", false
		}
	}
	return nom[0], nom[1], true
}
