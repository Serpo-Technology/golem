package grammar

import "strings"

// A general realization engine: one combination primitive, feature-
// structure unification, over declarative rules read from memory. Where
// the procedural realizer bakes English agreement and word order into
// code, this shrinks the innate floor to a single language-agnostic
// operation and moves the linguistic knowledge into inspectable nodes. A
// phrase rule names its daughters' surface order (the word order) and the
// features that flow between them (the agreement); a lexical entry gives a
// lemma its category and its inflected forms. The engine unifies, selects,
// and linearizes, recursing to any depth, and fails to the simpler engine
// rather than emit a broken sentence.

// fs is an atomic feature structure: a flat map of feature to value, which
// is all the agreement here needs (category, number). Unification is the
// one general operation, so a clause is built by merging the feature
// structures of its parts and a conflict is a failure, not a guess. It is
// an alias for a plain map, so a caller outside the package builds one
// without naming an internal type.
type fs = map[string]string

func copyFS(a fs) fs {
	if a == nil {
		return fs{}
	}
	out := make(fs, len(a))
	for k, v := range a {
		out[k] = v
	}
	return out
}

// unifyFS merges two feature structures, failing when they disagree on a
// shared feature. This is the whole engine's decision procedure.
func unifyFS(a, b fs) (fs, bool) {
	out := copyFS(a)
	for k, v := range b {
		if cur, ok := out[k]; ok && cur != v {
			return nil, false
		}
		out[k] = v
	}
	return out, true
}

// featFlow is one agreement constraint: a feature value copied from one
// daughter to another, the verb taking its number from the subject. It is
// declarative data, read from a rule node, not a line of code.
type featFlow struct{ feat, from, to string }

// synRule is one phrase rule: the surface order of its daughter roles (the
// word order), the features that flow between them (the agreement), and
// which daughter's features become the phrase's own (the head). All three
// are read from a memory node, so editing the node edits the grammar.
type synRule struct {
	order []string
	flows []featFlow
	head  string
}

// lexEntry is one lexical item: its category and its surface forms keyed
// by the agreement value that selects them ("sg", "pl", or "any").
type lexEntry struct {
	cat   string
	forms map[string]string
}

// DeclGrammar is a language's declarative grammar compiled for the engine:
// its phrase rules and its lexicon, both read from memory nodes.
type DeclGrammar struct {
	rules map[string]synRule
	lex   map[string]lexEntry
	// inflect generates an inflected form from a learned rule when the lexicon stores none,
	// keyed by the agreement value that selected the form (the plural, the past). It is how a
	// taught language inflects by rule rather than storing every form of every word.
	inflect func(feature, lemma string) (string, bool)
	// mint synthesizes a lexical entry for a learned word the curriculum never seeded, from its
	// category and the language's coded morphology, so the engine renders open vocabulary.
	mint func(lemma, cat string) (lexEntry, bool)
	// inflorder is the morpheme order a category's word stacks its affixes in, keyed by
	// category: an agglutinative verb folds negation, tense, and person each from a learned
	// rule, in this order. Absent for a category that takes a single affix.
	inflorder map[string][]string
}

// GenNode is a node of the meaning tree the engine realizes: a phrase
// (Rule set, Kids filled by role) or a lexical leaf (Lemma set). Feats
// carries the features the meaning imposes, such as the number of a
// subject, which agreement then flows to the verb.
type GenNode struct {
	Rule  string
	Lemma string
	Feats fs
	Kids  map[string]*GenNode
}

// Leaf builds a lexical node with optional imposed features.
func Leaf(lemma string, feats fs) *GenNode {
	return &GenNode{Lemma: lemma, Feats: feats}
}

// Phrase builds a phrase node from a rule name and its role-to-child
// bindings, with optional imposed features.
func Phrase(rule string, feats fs, kids map[string]*GenNode) *GenNode {
	return &GenNode{Rule: rule, Feats: feats, Kids: kids}
}

// Generate realizes a meaning tree through a language's declarative
// grammar, returning the surface string and the trace of rules and lexical
// items that built it, leaves first, so the sentence reads back as the
// structures that made it. It returns false when the grammar cannot build
// the tree, so the caller falls back to the procedural realizer.
func (p *Params) Generate(lang string, root *GenNode) (string, []string, bool) {
	g := p.get().decl[lang]
	if g == nil || root == nil {
		return "", nil, false
	}
	surface, _, trace, ok := g.gen(root)
	return surface, trace, ok
}

// gen is the recursive core: unify the node's imposed features into a
// lexical form at a leaf, or generate a phrase by resolving agreement
// flows, generating each daughter, and linearizing by the word order.
func (g *DeclGrammar) gen(n *GenNode) (string, fs, []string, bool) {
	if n == nil {
		return "", nil, nil, false
	}
	if n.Rule == "" {
		e, ok := g.lex[n.Lemma]
		switch {
		case n.Feats["cat"] == "comp" && g.mint != nil:
			// A complement is a verbatim phrase, not a lexicon entry, so it is minted even when
			// its words happen to spell a seeded lemma (the name "dog" must not pick up the
			// noun entry and clash on category).
			e, ok = g.mint(n.Lemma, "comp")
		case !ok && g.mint != nil:
			// No stored entry: mint one for a learned word from its category, so the engine
			// renders vocabulary the curriculum never seeded. The category rides on the leaf's
			// features, set by the caller building the tree.
			e, ok = g.mint(n.Lemma, n.Feats["cat"])
		}
		if !ok {
			return "", nil, nil, false
		}
		feats, ok := unifyFS(fs{"cat": e.cat}, n.Feats)
		if !ok {
			return "", nil, nil, false
		}
		// A tense feature selects a tense-keyed form ahead of the number-keyed one, so a
		// past clause takes the stored past form; with no tense this is the number lookup
		// unchanged, the form a present clause and a bare noun phrase take.
		form := ""
		if t := feats["tense"]; t != "" {
			if num := feats["num"]; num != "" {
				form = e.forms[t+":"+num]
			}
			if form == "" {
				form = e.forms[t]
			}
		}
		if form == "" {
			form = e.forms[feats["num"]]
		}
		if form == "" {
			form = e.forms[feats["case"]]
		}
		// No stored form: inflect from learned rules, tried before the bare form so a marked
		// word is not left bare. A category with a morpheme order folds its affixes in that
		// order (an agglutinative verb stacks negation, tense, person); any other category
		// takes the single affix of whichever feature marks it (a verb's tense, a noun's case).
		source := "lex:"
		if form == "" && g.inflect != nil {
			if order, ok := g.inflorder[feats["cat"]]; ok {
				stacked, applied := n.Lemma, false
				done := true
				for _, feat := range order {
					v := feats[feat]
					if v == "" {
						continue // this morpheme is not present on the word
					}
					out, has := g.inflect(v, stacked)
					if !has {
						done = false
						break
					}
					stacked, applied = out, true
				}
				if done && applied {
					form, source = stacked, "infl:"
				}
			} else {
				for _, feat := range []string{"tense", "case", "num"} {
					if v := feats[feat]; v != "" {
						if inflected, ok := g.inflect(v, n.Lemma); ok {
							form, source = inflected, "infl:"
							break
						}
					}
				}
			}
		}
		if form == "" {
			form = e.forms["any"]
		}
		if form == "" {
			return "", nil, nil, false
		}
		return form, feats, []string{source + n.Lemma}, true
	}

	r, ok := g.rules[n.Rule]
	if !ok {
		return "", nil, nil, false
	}

	// The head daughter inherits the phrase's own imposed features, so a
	// plural noun phrase makes its head noun plural.
	inject := map[string]fs{}
	if r.head != "" && len(n.Feats) > 0 {
		inject[r.head] = copyFS(n.Feats)
	}

	// Agreement is resolved before word order: a daughter is generated only
	// once every feature flowing into it has its source, then the surface is
	// laid out in the rule's order. Separating the two is what lets word
	// order be edited without disturbing agreement.
	done := map[string]fs{}
	surf := map[string]string{}
	var trace []string
	pending := append([]string{}, r.order...)
	for len(pending) > 0 {
		var still []string
		progressed := false
		for _, role := range pending {
			ready := true
			for _, fl := range r.flows {
				if fl.to == role {
					if _, got := done[fl.from]; !got {
						ready = false
					}
				}
			}
			if !ready {
				still = append(still, role)
				continue
			}
			kid := n.Kids[role]
			if kid == nil {
				return "", nil, nil, false
			}
			feats := copyFS(kid.Feats)
			if inj, ok := inject[role]; ok {
				if merged, ok := unifyFS(feats, inj); ok {
					feats = merged
				} else {
					return "", nil, nil, false
				}
			}
			for _, fl := range r.flows {
				if fl.to == role && done[fl.from][fl.feat] != "" {
					if merged, ok := unifyFS(feats, fs{fl.feat: done[fl.from][fl.feat]}); ok {
						feats = merged
					} else {
						return "", nil, nil, false
					}
				}
			}
			child := &GenNode{Rule: kid.Rule, Lemma: kid.Lemma, Feats: feats, Kids: kid.Kids}
			s, f, tr, ok := g.gen(child)
			if !ok {
				return "", nil, nil, false
			}
			done[role], surf[role] = f, s
			trace = append(trace, tr...)
			progressed = true
		}
		if !progressed {
			return "", nil, nil, false // a cyclic agreement flow has no resolution
		}
		pending = still
	}

	parts := make([]string, 0, len(r.order))
	for _, role := range r.order {
		parts = append(parts, surf[role])
	}
	return strings.Join(parts, " "), done[r.head], append(trace, "syn:"+n.Rule), true
}

// SetDecl installs the declarative grammar compiled from the syn and lex
// parameters, returning the same Params for chaining onto Compile. A syn
// node's value is "order | flows | head"; a lex node's is
// "cat=<c>;<agr>=<form>;...". Both ride the same grammar nodes as the rest
// of the language faculty.
func (p *Params) SetDecl(entries []Param) *Params {
	decl := map[string]*DeclGrammar{}
	ensureDecl := func(lang string) *DeclGrammar {
		g := decl[lang]
		if g == nil {
			g = &DeclGrammar{
				rules:     map[string]synRule{},
				lex:       map[string]lexEntry{},
				inflorder: map[string][]string{},
				inflect: func(feature, lemma string) (string, bool) {
					if feature == "aorist" || feature == "aoristC" {
						if form, ok := p.inflectMemoryDirect(lang, "aorist", lemma); ok {
							return form, true
						}
					}
					return p.inflectRule(lang, feature, lemma)
				},
				mint:      func(lemma, cat string) (lexEntry, bool) { return p.mintLex(lang, lemma, cat) },
			}
			decl[lang] = g
		}
		return g
	}
	for _, e := range entries {
		kind, lang, name, ok := splitKey(e.Key)
		if !ok || name == "" {
			continue
		}
		switch kind {
		case "syn":
			ensureDecl(lang).rules[name] = parseSynRule(e.Value)
		case "lex":
			ensureDecl(lang).lex[name] = parseLexEntry(e.Value)
		case "inflorder":
			ensureDecl(lang).inflorder[name] = strings.Fields(e.Value)
		}
	}
	p.decl = decl
	return p
}

// parseSynRule reads a phrase rule from its node value: the daughter order,
// the agreement flows, and the head role (defaulting to the last daughter).
func parseSynRule(value string) synRule {
	sections := strings.Split(value, "|")
	r := synRule{}
	if len(sections) > 0 {
		r.order = strings.Fields(sections[0])
	}
	if len(sections) > 1 {
		for _, f := range strings.Split(sections[1], ",") {
			f = strings.TrimSpace(f)
			if f == "" {
				continue
			}
			feat, route, ok := strings.Cut(f, ":")
			if !ok {
				continue
			}
			from, to, ok := strings.Cut(route, ">")
			if !ok {
				continue
			}
			r.flows = append(r.flows, featFlow{feat: feat, from: strings.TrimSpace(from), to: strings.TrimSpace(to)})
		}
	}
	if len(sections) > 2 && strings.TrimSpace(sections[2]) != "" {
		r.head = strings.TrimSpace(sections[2])
	} else if len(r.order) > 0 {
		r.head = r.order[len(r.order)-1]
	}
	return r
}

// parseLexEntry reads a lexical item from its node value: its category and
// its inflected forms keyed by the agreement value that selects each.
func parseLexEntry(value string) lexEntry {
	e := lexEntry{forms: map[string]string{}}
	for _, field := range strings.Split(value, ";") {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		key, val, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		if key == "cat" {
			e.cat = val
			continue
		}
		e.forms[key] = val
	}
	return e
}
