package daemon

import (
	"fmt"
	"time"

	"golem/internal/grammar"
	"golem/internal/memory"
)

// Possession is a relation that holds one thing as another's ("the tree has a
// leaf"). English marks it with a transitive verb (have, own), so its English side
// needs no special path; Turkish marks it by case and the existential "var"
// ("ağacın yaprağı var", the tree's leaf exists) with no verb, so it has its own
// comprehension and generation, unified with the English relation through the
// possessive property the two share.

const possessiveWeight = 1.0

// markPossessive records that a relation holds a possession, the property a Turkish
// "var" clause renders by and an English "have" unifies onto.
func (d *Daemon) markPossessive(relID uint64) {
	d.store.SetLinkRel(relID, relID, memory.RelPossessive, possessiveWeight)
}

// relationIsPossessive reports whether a relation has been marked possessive.
func (d *Daemon) relationIsPossessive(relID uint64) bool {
	edges, err := d.store.LinksFromRel([]uint64{relID}, memory.RelPossessive)
	return err == nil && len(edges) > 0
}

// factIsPossessive reports whether a gathered fact's relation is possessive.
func (d *Daemon) factIsPossessive(relContent string) bool {
	rel := d.resolveRelation(relContent)
	return rel != nil && d.relationIsPossessive(rel.ID)
}

// comprehendPossessionPattern reads an existential or case-marked possession
// clause in any language carrying pat:<lang>:possession:* patterns (such as
// Turkish "ağacın yaprağı var"), unifying onto the shared possessive relation.
func (d *Daemon) comprehendPossessionPattern(lang, raw string, momentID uint64) bool {
	if lang == "" {
		lang = "en"
	}
	if !d.gram.HasClausePatterns(lang, "possession") {
		return false
	}
	tokens, _ := grammar.Tokenize(raw)
	m, ok := d.gram.MatchClausePattern(lang, "possession", tokens, d.resolveIn(lang))
	if !ok {
		return false
	}
	possessor, possessed := m.Concepts["owner"], m.Concepts["owned"]
	if possessor == nil || possessed == nil || possessor.ID == possessed.ID {
		return false
	}
	rel := d.possessionRelation(lang)
	if rel == nil {
		return false
	}
	if err := d.store.Propose(rel.ID, momentID, possessor.ID, possessed.ID, comprehendWeight); err != nil {
		fmt.Fprintf(d.out, "possession propose error: %v\n", err)
		return false
	}
	d.markPossessive(rel.ID)
	d.noteFocus(possessor)
	d.recordThreadProp(rel.Content, possessor.ID, possessed.ID, possessor.Content, possessed.Content)
	d.ws.excite(rel.ID, exciteSpeech)
	d.ws.exciteRole(possessor.ID, exciteSpeech, "agent")
	d.ws.exciteRole(possessed.ID, exciteSpeech, "patient")
	return true
}

// possessionRelation resolves the possessive relation for a language: the
// possessive relation warm from a recent telling (so a cross-tongue clause
// joins that one relation), or a general possessive concept when none is warm.
func (d *Daemon) possessionRelation(lang string) *memory.Fragment {
	if warm := d.warmestRelation(); warm != nil && d.relationIsPossessive(warm.ID) {
		return warm
	}
	tpl := "rel:" + lang + ":have"
	if c, err := d.store.ConceptByTemplate(tpl); err == nil && c != nil {
		return c
	}
	c := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "have",
		Template: tpl, Category: "relation", Limbic: d.chem.Snapshot(), Time: time.Now()}
	if _, err := d.store.Encode(c); err != nil {
		fmt.Fprintf(d.out, "possession relation mint error: %v\n", err)
		return nil
	}
	d.nameRelationInTongue(c, "have", lang)
	d.markPossessive(c.ID)
	return c
}

// possessionClause renders an existential/case-marked possession clause using
// pat:<lang>:possession:say.
func (d *Daemon) possessionClause(lang, possessor, possessed string) string {
	if line, ok := d.gram.RealizeClausePattern(lang, "possession", "say", map[string]string{
		"owner": possessor,
		"owned": possessed,
	}); ok {
		return line
	}
	clause := d.gram.Genitive(lang, possessor) + " " + d.gram.Possessive(lang, possessed) + " " + d.gram.Word(lang, "exist")
	return grammar.Sentence(clause)
}

// planPossessionPolarPattern answers a polar possession question in any
// language carrying pat:<lang>:possession:* patterns (such as Turkish
// "ağacın yaprağı var mı").
func (d *Daemon) planPossessionPolarPattern(frame grammar.Frame, raw string) (string, bool) {
	lang := frame.Lang
	if lang == "" {
		lang = "en"
	}
	if !d.gram.HasClausePatterns(lang, "possession") {
		return "", false
	}
	clause, _, ok := d.polarClause(lang, raw)
	if !ok {
		return "", false
	}
	tokens, _ := grammar.Tokenize(clause)
	m, ok := d.gram.MatchClausePattern(lang, "possession", tokens, d.resolveIn(lang))
	if !ok {
		return "", false
	}
	possessor, possessed := m.Concepts["owner"], m.Concepts["owned"]
	if possessor == nil || possessed == nil {
		return "", false
	}
	d.noteFocus(possessor)
	held := false
	for _, f := range d.gatherFacts(possessor, "agent", "") {
		if f.coID == possessed.ID && d.factIsPossessive(f.rel) {
			held = true
			break
		}
	}
	if !held {
		return upperFirst(d.gram.Word(lang, "no")) + ".", true
	}
	affirmed := d.possessionClause(lang,
		d.conceptName(possessor.ID, possessor.Content, lang),
		d.conceptName(possessed.ID, possessed.Content, lang))
	return upperFirst(d.gram.Word(lang, "yes")) + ", " + lowerFirst(affirmed), true
}
