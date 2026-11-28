package daemon

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"golem/internal/events"
	"golem/internal/grammar"
	"golem/internal/memory"
)

// LoadLanguagePack ingests a TSV language pack (key\tvalue\tlang[\tcategory],
// identical to seed.txt) directly into SQLite memory as KindGrammar and
// KindConstruction nodes and recompiles the live grammar engine immediately.
// Existing nodes with the same key are updated in place; new nodes enter at
// full weight. No daemon restart or Go source edit is needed.
func (d *Daemon) LoadLanguagePack(tsv string) (int, []string, error) {
	gparams, cparams, err := grammar.ParsePackStrict(tsv)
	if err != nil {
		return 0, nil, err
	}
	if len(gparams) == 0 && len(cparams) == 0 {
		return 0, nil, fmt.Errorf("language pack contains no entries")
	}
	langsSeen := map[string]bool{}
	loaded := 0
	for _, p := range gparams {
		if err := d.upsertGrammarParam(memory.KindGrammar, p); err != nil {
			return loaded, nil, err
		}
		langsSeen[p.Lang] = true
		loaded++
	}
	for _, p := range cparams {
		if err := d.upsertGrammarParam(memory.KindConstruction, p); err != nil {
			return loaded, nil, err
		}
		langsSeen[p.Lang] = true
		loaded++
	}
	// Refresh graph-backed category classes, refinements, and constructions for
	// newly loaded nodes before recompiling the working grammar.
	if err := d.ensureCategoryRefinements(); err != nil {
		return loaded, nil, err
	}
	if err := d.ensureCategoryClasses(); err != nil {
		return loaded, nil, err
	}
	if err := d.ensureArgConstructions(); err != nil {
		return loaded, nil, err
	}
	if err := d.ensureDeclGrammar(); err != nil {
		return loaded, nil, err
	}
	if err := d.ensureAnswerConstructions(); err != nil {
		return loaded, nil, err
	}
	if err := d.recompileGrammar(); err != nil {
		return loaded, nil, err
	}
	d.linkPackDeictics(langsSeen)
	langs := make([]string, 0, len(langsSeen))
	for l := range langsSeen {
		langs = append(langs, l)
	}
	sort.Strings(langs)
	return loaded, langs, nil
}

// linkPackDeictics wires any newly loaded language's speaker/addressee/we
// deictic grammar nodes to the innate participant concepts via RelMarks and
// refreshes the deictic lookup index.
func (d *Daemon) linkPackDeictics(langs map[string]bool) {
	if d.selfID == 0 || d.userID == 0 || d.bothID == 0 {
		return
	}
	nodes, err := d.store.NodesByKind(memory.KindGrammar)
	if err != nil {
		return
	}
	byKey := make(map[string]*memory.Fragment, len(nodes))
	for _, n := range nodes {
		byKey[n.Template] = n
	}
	linked := false
	for lang := range langs {
		pairs := [][2]any{
			{"firstperson", d.userID},
			{"addressee", d.selfID},
			{"firstpersonpl", d.bothID},
		}
		for _, pair := range pairs {
			form := strings.ToLower(strings.TrimSpace(d.gram.Word(lang, pair[0].(string))))
			if form == "" {
				continue
			}
			if n := byKey["fw:"+lang+":"+form]; n != nil {
				if err := d.store.SetLinkRel(n.ID, pair[1].(uint64), memory.RelMarks, 1.0); err == nil {
					linked = true
				}
			}
		}
	}
	if linked {
		d.loadDeicticForms()
	}
}

// upsertGrammarParam inserts a grammar or construction node if missing, or
// updates its content and category in place if the key already exists.
func (d *Daemon) upsertGrammarParam(kind string, p grammar.Param) error {
	nodes, err := d.store.NodesByKind(kind)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		if n.Template == p.Key {
			if n.Content != p.Value {
				if err := d.store.UpdateContent(n.ID, p.Value, p.Key); err != nil {
					return err
				}
			}
			if p.Category != "" && n.Category != p.Category {
				if err := d.store.UpdateCategory(n.ID, p.Category); err != nil {
					return err
				}
			}
			if n.Weight < 1.0 {
				if err := d.store.SetWeight(n.ID, 1.0); err != nil {
					return err
				}
			}
			d.event(events.Event{Ev: "grammar", ID: n.ID, Tpl: p.Key, Weight: 1.0})
			return nil
		}
	}
	f := &memory.Fragment{
		Kind:     kind,
		Channel:  "grammar",
		Content:  p.Value,
		Template: p.Key,
		Lang:     p.Lang,
		Category: p.Category,
		Time:     time.Now(),
	}
	id, err := d.store.Encode(f)
	if err != nil {
		return err
	}
	d.event(events.Event{Ev: "grammar", ID: id, Tpl: p.Key, Weight: 1.0})
	return nil
}

// BootstrapLanguagePair learns word order, default argument constructions, and
// cross-tongue naming links for newLang from a parallel sentence pair
// (knownUtterance in knownLang paired with newUtterance in newLang) anchored
// on concepts already grounded in the graph.
func (d *Daemon) BootstrapLanguagePair(knownLang, knownUtterance, newLang, newUtterance string) (int, error) {
	if knownLang == "" {
		knownLang = "en"
	}
	newLang = strings.TrimSpace(strings.ToLower(newLang))
	if newLang == "" {
		return 0, fmt.Errorf("bootstrap needs a target language code")
	}
	m, ok := d.gram.Comprehend(knownLang, knownUtterance, d.resolveIn(knownLang), d.roleFit)
	if !ok {
		return 0, fmt.Errorf("could not comprehend known utterance %q in %q", knownUtterance, knownLang)
	}
	agent := m.Roles["agent"].Concept
	patient := m.Roles["patient"].Concept
	rel := d.resolveRelation(m.Relation.Phrase)
	if agent == nil || rel == nil {
		return 0, fmt.Errorf("known utterance %q must ground an agent and relation first", knownUtterance)
	}

	rawToks, _ := grammar.Tokenize(newUtterance)
	var content []string
	for _, tok := range rawToks {
		if d.gram.WordClass(newLang, tok) == "det" {
			continue
		}
		content = append(content, tok)
	}

	bound := 0
	now := time.Now()
	chem := d.chem.Snapshot()
	bindWord := func(word string, conceptID uint64) error {
		if word == "" || conceptID == 0 {
			return nil
		}
		w, _, err := d.mintWordNode(word, newLang, chem, now)
		if err != nil {
			return err
		}
		if err := d.store.SetLinkRel(w.ID, conceptID, memory.RelNames, deliberateName); err != nil {
			return err
		}
		bound++
		return nil
	}

	// Align content tokens in newUtterance against the known clause's roles.
	// If any token already resolves to agent, patient, or relation, infer word
	// order directly from their observed positions; otherwise align by arity
	// using newLang's configured order (defaulting to SVO).
	verbFinal := d.gram.VerbFinal(newLang)
	if patient != nil && len(content) == 3 {
		posA, posP, posV := -1, -1, -1
		for i, tok := range content {
			if c := d.resolveConceptLang(tok, newLang); c != nil {
				switch c.ID {
				case agent.ID:
					posA = i
				case patient.ID:
					posP = i
				case rel.ID:
					posV = i
				}
			}
			if posV < 0 {
				if r := d.resolveRelation(tok); r != nil && r.ID == rel.ID {
					posV = i
				}
			}
		}
		orderVal := ""
		if posV == 2 || (posA == 0 && posP == 1 && posV < 0 && verbFinal) {
			orderVal = "sov"
		} else if posV == 1 || (posA == 0 && posP == 2) {
			orderVal = "svo"
		}
		if orderVal != "" {
			if err := d.upsertGrammarParam(memory.KindGrammar, grammar.Param{
				Key: "order:" + newLang, Value: orderVal, Lang: newLang, Weight: 1.0,
			}); err != nil {
				return bound, err
			}
			verbFinal = (orderVal == "sov")
		}
		var tokA, tokV, tokP string
		if verbFinal {
			tokA, tokP, tokV = content[0], content[1], content[2]
		} else {
			tokA, tokV, tokP = content[0], content[1], content[2]
		}
		if err := bindWord(tokA, agent.ID); err != nil {
			return bound, err
		}
		if err := bindWord(tokP, patient.ID); err != nil {
			return bound, err
		}
		if err := bindWord(tokV, rel.ID); err != nil {
			return bound, err
		}
		if lem := d.gram.Lemma(newLang, tokV); lem != "" && lem != tokV {
			if err := bindWord(lem, rel.ID); err != nil {
				return bound, err
			}
		}
	} else if patient == nil && len(content) == 2 {
		if err := bindWord(content[0], agent.ID); err != nil {
			return bound, err
		}
		if err := bindWord(content[1], rel.ID); err != nil {
			return bound, err
		}
		if lem := d.gram.Lemma(newLang, content[1]); lem != "" && lem != content[1] {
			if err := bindWord(lem, rel.ID); err != nil {
				return bound, err
			}
		}
	}

	// Ensure newLang has at least an order parameter and basic argument
	// constructions so immediate comprehension and realization work out of the box.
	orderStr := "svo"
	if verbFinal {
		orderStr = "sov"
	}
	if err := d.upsertGrammarParam(memory.KindGrammar, grammar.Param{
		Key: "order:" + newLang, Value: orderStr, Lang: newLang, Weight: 1.0,
	}); err != nil {
		return bound, err
	}
	if err := d.upsertGrammarParam(memory.KindConstruction, grammar.Param{
		Key: "acxn:" + newLang + ":transitive", Value: "agent/np/animate rel/v patient/np", Lang: newLang, Category: "rel", Weight: 1.0,
	}); err != nil {
		return bound, err
	}
	if err := d.upsertGrammarParam(memory.KindConstruction, grammar.Param{
		Key: "acxn:" + newLang + ":intransitive", Value: "agent/np/animate rel/v", Lang: newLang, Category: "rel", Weight: 1.0,
	}); err != nil {
		return bound, err
	}
	if err := d.ensureArgConstructions(); err != nil {
		return bound, err
	}
	if err := d.recompileGrammar(); err != nil {
		return bound, err
	}
	return bound, nil
}
