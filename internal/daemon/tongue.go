package daemon

import (
	"golem/internal/grammar"
)

// sniffTurkish reports whether an untagged clause that closed-class detection
// could not place reads as Turkish, from grounded evidence rather than a
// language table: a token whose word node lives only in the Turkish tongue, a
// case-marked form whose stem resolves to a known concept, or an inflected
// verb whose Turkish stem names a known relation. A clause with no such
// evidence keeps the English default, so a fresh brain is unchanged until its
// Turkish lexicon has actually grown.
// settleTongueFirst reports whether the tongue of an untagged clause is settled before its
// words are resolved rather than after. Off, the reading is the one that came before.
func (d *Daemon) settleTongueFirst() bool { return d.cfg.SettleTongueFirstEnabled }

// sniffTongue reports whether an untagged clause that closed-class detection
// could not place reads as a known non-English tongue, from grounded evidence
// rather than a hardcoded language table: a token whose word node lives only
// in one non-English tongue, a case-marked form whose stem resolves to a known
// concept in that tongue, or an inflected verb whose stem names a known
// relation. A clause with no such evidence returns "", keeping the English
// default.
func (d *Daemon) sniffTongue(content string) string {
	// Language detection stays on exact and morphological evidence: the diacritic fold
	// is turned off around this probe, since sniffTongue itself resolves through the
	// daemon resolver and one spuriously folding token would otherwise flip a whole
	// English clause to another tongue.
	prev := d.foldEnabled
	d.foldEnabled = false
	defer func() { d.foldEnabled = prev }()
	tokens, _ := grammar.Tokenize(content)
	if len(tokens) == 0 {
		return ""
	}
	// 1. Exclusive lexical ownership: a token whose word nodes live in exactly
	// one non-English language.
	if words, err := d.store.WordNodesByForms(tokens); err == nil && len(words) > 0 {
		langsByForm := map[string]map[string]bool{}
		for _, w := range words {
			wl := w.Lang
			if wl == "" {
				wl = "en"
			}
			if langsByForm[w.Content] == nil {
				langsByForm[w.Content] = map[string]bool{}
			}
			langsByForm[w.Content][wl] = true
		}
		votes := map[string]int{}
		for _, ls := range langsByForm {
			if len(ls) == 1 {
				for l := range ls {
					if l != "en" {
						votes[l]++
					}
				}
			}
		}
		best, bestN := "", 0
		for _, l := range d.gram.Languages() {
			if l == "en" {
				continue
			}
			if n := votes[l]; n > bestN {
				best, bestN = l, n
			}
		}
		if best != "" {
			return best
		}
	}
	// 2. Morphological evidence across every registered non-English tongue.
	for _, lang := range d.gram.Languages() {
		if lang == "en" {
			continue
		}
		for _, t := range tokens {
			for _, base := range d.gram.CaseStems(lang, t) {
				if base != t && d.resolveConceptLang(base, lang) != nil {
					return lang
				}
			}
			if lemma := d.gram.Lemma(lang, t); lemma != t && d.resolveRelation(lemma) != nil {
				return lang
			}
			for _, stem := range d.gram.StemCandidates(lang, t) {
				if stem != t && d.resolveRelation(stem) != nil {
					return lang
				}
			}
		}
	}
	return ""
}

func (d *Daemon) sniffTurkish(content string) bool {
	return d.sniffTongue(content) == "tr"
}
