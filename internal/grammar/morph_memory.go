package grammar

import (
	"sort"
	"strconv"
	"strings"
)

// Memory-resident language profiles, phonetic feature tables, and bidirectional
// morphology rules. Every language-specific morphological or typological rule
// lives in SQLite memory as KindGrammar nodes (profile:, phon:, infl:, irreg:)
// compiled into Params at wake, so adding a new language requires no Go edits.

// LangProfile holds typological and phonetic parameters compiled from memory
// nodes (profile:<lang>:<trait> and phon:<lang>:<trait>).
type LangProfile struct {
	Adposition    string           // "pre" or "post"
	Article       string           // "pre", "post", or "none"
	ProDrop       bool             // true when finite verbs recover omitted subjects
	PolarQ        string           // "inversion", "particle", "enclitic", "intonation"
	Negation      string           // "do_support", "pre_verb", "post_verb", "affix"
	CopulaPresent string           // "required", "zero_3sg", "zero"
	Vowels        map[rune]vowelFeat
	Voiceless     map[rune]bool
	Devoice       map[rune]rune
	Revoice       map[rune]rune
	Soften        map[rune]rune
	Harden        map[rune]rune
	DiacriticFold map[rune][]rune
}

// MorphRule is one ordered, bidirectional affix or phonological rule compiled
// from an infl:<lang>:<feature>[:<priority>] grammar node.
type MorphRule struct {
	Feature    string   // e.g. "past", "plural", "acc", "abl", "loc", "indef"
	Priority   int      // lower runs first; specific guards beat defaults
	Kind       string   // "suffix", "prefix", "circumfix", "harm_high", "harm_low", "particle"
	Del        string   // stem ending (or prefix) stripped before adding affix
	Add        string   // fixed affix, or "before|after" for circumfix/harmonic
	CondSuffix []string // optional stem-ending guards ("e", "Cy", "V", "C", "s", ...)
	CondPrefix []string // optional stem-onset guards ("V", "C", "hour", "user", ...)
	VoiceAssim bool     // devoice leading affix consonant after voiceless stem
	SoftenStop bool     // soften stem-final stop before vowel-initial suffix
	StripApos  bool     // strip apostrophe-attached suffixes on foreign stems
}

// MorphAnalysis is one candidate (lemma, feature) recovered by running a
// language's memory-resident morphology rules backward on a surface form.
type MorphAnalysis struct {
	Lemma   string
	Feature string
}

func defaultProfile(verbFinal bool) *LangProfile {
	adp := "pre"
	if verbFinal {
		adp = "post"
	}
	return &LangProfile{
		Adposition:    adp,
		Article:       "pre",
		PolarQ:        "inversion",
		Negation:      "pre_verb",
		CopulaPresent: "required",
	}
}

func (p *Params) ensureProfile(lang string) *LangProfile {
	if p.profiles == nil {
		p.profiles = map[string]*LangProfile{}
	}
	pr, ok := p.profiles[lang]
	if !ok {
		pr = defaultProfile(p.verbFinals[lang])
		p.profiles[lang] = pr
	}
	return pr
}

// Profile returns the compiled typological and phonetic profile for a language.
func (p *Params) Profile(lang string) LangProfile {
	p = p.get()
	if lang == "" {
		lang = "en"
	}
	if pr, ok := p.profiles[lang]; ok && pr != nil {
		return *pr
	}
	return *defaultProfile(p.verbFinals[lang])
}

// DiacriticFold returns the symmetric diacritic-equivalence classes configured
// for a language via phon:<lang>:diacritic_fold, or nil when none are stored.
func (p *Params) DiacriticFold(lang string) map[rune][]rune {
	p = p.get()
	if pr, ok := p.profiles[lang]; ok && pr != nil && len(pr.DiacriticFold) > 0 {
		return pr.DiacriticFold
	}
	return nil
}

func applyProfileParam(pr *LangProfile, trait, value string) {
	v := strings.TrimSpace(strings.ToLower(value))
	switch trait {
	case "adposition":
		pr.Adposition = v
	case "article":
		pr.Article = v
	case "prodrop":
		pr.ProDrop = v == "true" || v == "1" || v == "yes"
	case "polar_q":
		pr.PolarQ = v
	case "negation":
		pr.Negation = v
	case "copula_present":
		pr.CopulaPresent = v
	}
}

// applyPhonParam parses language phonetic tables stored under phon:<lang>:<trait>.
//   vowels:         "a:b0,e:f0,i:f0,ı:b0,o:b1,ö:f1,u:b1,ü:f1"
//   voiceless:      "p,ç,t,k,f,h,s,ş"
//   devoice:        "d:t,c:ç,g:k,b:p"
//   soften:         "k:ğ,p:b,t:d,ç:c"
//   diacritic_fold: "u:ü,o:ö,i:ı,c:ç,s:ş,g:ğ"
func applyPhonParam(pr *LangProfile, trait, value string) {
	items := strings.Split(strings.TrimSpace(value), ",")
	switch trait {
	case "vowels":
		if pr.Vowels == nil {
			pr.Vowels = map[rune]vowelFeat{}
		}
		for _, item := range items {
			k, spec, ok := strings.Cut(strings.TrimSpace(item), ":")
			rs := []rune(k)
			if !ok || len(rs) != 1 || len(spec) < 2 {
				continue
			}
			pr.Vowels[rs[0]] = vowelFeat{back: spec[0] == 'b', round: spec[1] == '1'}
		}
	case "voiceless":
		if pr.Voiceless == nil {
			pr.Voiceless = map[rune]bool{}
		}
		for _, item := range items {
			rs := []rune(strings.TrimSpace(item))
			if len(rs) == 1 {
				pr.Voiceless[rs[0]] = true
			}
		}
	case "devoice":
		if pr.Devoice == nil {
			pr.Devoice = map[rune]rune{}
			pr.Revoice = map[rune]rune{}
		}
		for _, item := range items {
			a, b, ok := strings.Cut(strings.TrimSpace(item), ":")
			ar, br := []rune(a), []rune(b)
			if ok && len(ar) == 1 && len(br) == 1 {
				pr.Devoice[ar[0]] = br[0]
				pr.Revoice[br[0]] = ar[0]
			}
		}
	case "soften":
		if pr.Soften == nil {
			pr.Soften = map[rune]rune{}
			pr.Harden = map[rune]rune{}
		}
		for _, item := range items {
			a, b, ok := strings.Cut(strings.TrimSpace(item), ":")
			ar, br := []rune(a), []rune(b)
			if ok && len(ar) == 1 && len(br) == 1 {
				pr.Soften[ar[0]] = br[0]
				pr.Harden[br[0]] = ar[0]
			}
		}
	case "diacritic_fold":
		if pr.DiacriticFold == nil {
			pr.DiacriticFold = map[rune][]rune{}
		}
		for _, item := range items {
			parts := strings.Split(strings.TrimSpace(item), ":")
			var group []rune
			for _, pt := range parts {
				rs := []rune(strings.TrimSpace(pt))
				if len(rs) == 1 {
					group = append(group, rs[0])
				}
			}
			if len(group) < 2 {
				continue
			}
			for _, r := range group {
				pr.DiacriticFold[r] = append([]rune(nil), group...)
			}
		}
	}
}

// decodeMorphRule decodes either the extended "rule|prio|kind|del|add|..."
// format or the legacy "fixed|..." / "harm|..." encodings into a MorphRule.
func decodeMorphRule(feature string, defaultPrio int, s string) (MorphRule, bool) {
	if legacy, ok := decodeInflection(s); ok {
		r := MorphRule{
			Feature:  feature,
			Priority: defaultPrio,
			Del:      legacy.del,
		}
		if legacy.harmonic {
			if legacy.kind == "low" {
				r.Kind = "harm_low"
			} else {
				r.Kind = "harm_high"
			}
			r.Add = legacy.frameBefore + "~" + legacy.frameAfter
			r.VoiceAssim = legacy.voiceAssim
		} else {
			r.Kind = "suffix"
			r.Add = legacy.add
		}
		return r, true
	}
	parts := strings.Split(s, "|")
	if len(parts) < 5 || parts[0] != "rule" {
		return MorphRule{}, false
	}
	prio, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		prio = defaultPrio
	}
	r := MorphRule{
		Feature:  feature,
		Priority: prio,
		Kind:     strings.TrimSpace(parts[2]),
		Del:      parts[3],
		Add:      parts[4],
	}
	switch r.Kind {
	case "suffix", "prefix", "circumfix", "harm_high", "harm_low", "particle":
	default:
		return MorphRule{}, false
	}
	for _, flag := range parts[5:] {
		k, v, ok := strings.Cut(flag, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "cond":
			for _, c := range strings.Split(v, ",") {
				if c = strings.TrimSpace(c); c != "" {
					r.CondSuffix = append(r.CondSuffix, c)
				}
			}
		case "cond_prefix":
			for _, c := range strings.Split(v, ",") {
				if c = strings.TrimSpace(c); c != "" {
					r.CondPrefix = append(r.CondPrefix, c)
				}
			}
		case "assim":
			r.VoiceAssim = v == "1" || v == "true"
		case "soften":
			r.SoftenStop = v == "1" || v == "true"
		case "apos":
			r.StripApos = v == "1" || v == "true"
		}
	}
	return r, true
}

func (pr *LangProfile) vowelsMap() map[rune]vowelFeat {
	if pr != nil && len(pr.Vowels) > 0 {
		return pr.Vowels
	}
	return vowelFeats
}

func (pr *LangProfile) isVowel(r rune) bool {
	_, ok := pr.vowelsMap()[r]
	return ok
}

func (pr *LangProfile) isConsonant(r rune) bool {
	if pr.isVowel(r) {
		return false
	}
	return (r >= 'a' && r <= 'z') || r > 127
}

func (pr *LangProfile) vowelCount(rs []rune) int {
	n := 0
	for _, r := range rs {
		if pr.isVowel(r) {
			n++
		}
	}
	return n
}

func (pr *LangProfile) lastVowelFeat(stem string) (vowelFeat, bool) {
	vm := pr.vowelsMap()
	var last vowelFeat
	found := false
	for _, r := range stem {
		if f, ok := vm[r]; ok {
			last, found = f, true
		}
	}
	return last, found
}

func (pr *LangProfile) endsVoiceless(stem string) bool {
	rs := []rune(stem)
	if len(rs) == 0 {
		return false
	}
	vl := voicelessCons
	if pr != nil && len(pr.Voiceless) > 0 {
		vl = pr.Voiceless
	}
	return vl[rs[len(rs)-1]]
}

func (pr *LangProfile) devoiceRune(r rune) rune {
	dm := devoice
	if pr != nil && len(pr.Devoice) > 0 {
		dm = pr.Devoice
	}
	if out, ok := dm[r]; ok {
		return out
	}
	return r
}

func (pr *LangProfile) revoiceRune(r rune) (rune, bool) {
	rm := revoice
	if pr != nil && len(pr.Revoice) > 0 {
		rm = pr.Revoice
	}
	out, ok := rm[r]
	return out, ok
}

func (pr *LangProfile) softenFinal(stem string) string {
	if pr == nil || len(pr.Soften) == 0 {
		return stem
	}
	rs := []rune(stem)
	if len(rs) < 2 {
		return stem
	}
	if soft, ok := pr.Soften[rs[len(rs)-1]]; ok {
		rs[len(rs)-1] = soft
		return string(rs)
	}
	return stem
}

func (pr *LangProfile) hardenFinal(stem string) (string, bool) {
	if pr == nil || len(pr.Harden) == 0 {
		return stem, false
	}
	rs := []rune(stem)
	if len(rs) < 2 {
		return stem, false
	}
	if hard, ok := pr.Harden[rs[len(rs)-1]]; ok {
		rs[len(rs)-1] = hard
		return string(rs), true
	}
	return stem, false
}

func (pr *LangProfile) matchesSuffixCond(stem string, conds []string) bool {
	if len(conds) == 0 {
		return true
	}
	rs := []rune(stem)
	n := len(rs)
	for _, c := range conds {
		switch c {
		case "V":
			if n >= 1 && pr.isVowel(rs[n-1]) {
				return true
			}
		case "C":
			if n >= 1 && pr.isConsonant(rs[n-1]) {
				return true
			}
		case "Cy":
			if n >= 2 && rs[n-1] == 'y' && pr.isConsonant(rs[n-2]) {
				return true
			}
		case "CVC":
			if n >= 3 && pr.isConsonant(rs[n-1]) && pr.isVowel(rs[n-2]) && pr.isConsonant(rs[n-3]) &&
				rs[n-1] != 'w' && rs[n-1] != 'x' && rs[n-1] != 'y' {
				return true
			}
		case "1VC":
			if n >= 2 && pr.isConsonant(rs[n-1]) && pr.vowelCount(rs) == 1 {
				return true
			}
		case "2VC":
			if n >= 2 && pr.isConsonant(rs[n-1]) && pr.vowelCount(rs) >= 2 {
				return true
			}
		default:
			if strings.HasSuffix(stem, c) {
				return true
			}
		}
	}
	return false
}

func (pr *LangProfile) matchesPrefixCond(stem string, conds []string) bool {
	if len(conds) == 0 {
		return true
	}
	low := strings.ToLower(strings.TrimSpace(stem))
	rs := []rune(low)
	if len(rs) == 0 {
		return false
	}
	for _, c := range conds {
		switch c {
		case "V":
			if pr.isVowel(rs[0]) {
				return true
			}
		case "C":
			if pr.isConsonant(rs[0]) {
				return true
			}
		default:
			if strings.HasPrefix(low, c) {
				return true
			}
		}
	}
	return false
}

func applyMorphRule(r MorphRule, pr *LangProfile, base string) (string, bool) {
	if base == "" {
		return "", false
	}
	if !pr.matchesSuffixCond(base, r.CondSuffix) || !pr.matchesPrefixCond(base, r.CondPrefix) {
		return "", false
	}
	switch r.Kind {
	case "suffix":
		if !strings.HasSuffix(base, r.Del) {
			return "", false
		}
		br := []rune(base)
		stem := string(br[:len(br)-len([]rune(r.Del))])
		if r.SoftenStop {
			stem = pr.softenFinal(stem)
		}
		return stem + r.Add, true
	case "prefix":
		if !strings.HasPrefix(base, r.Del) {
			return "", false
		}
		br := []rune(base)
		stem := string(br[len([]rune(r.Del)):])
		return r.Add + stem, true
	case "particle":
		return r.Add + " " + base, true
	case "circumfix":
		pre, suf, ok := strings.Cut(r.Add, "~")
		if !ok {
			return "", false
		}
		if !strings.HasSuffix(base, r.Del) {
			return "", false
		}
		br := []rune(base)
		stem := string(br[:len(br)-len([]rune(r.Del))])
		return pre + stem + suf, true
	case "harm_high", "harm_low":
		if !strings.HasSuffix(base, r.Del) {
			return "", false
		}
		br := []rune(base)
		stem := string(br[:len(br)-len([]rune(r.Del))])
		f, has := pr.lastVowelFeat(stem)
		if !has {
			return "", false
		}
		add := r.Add
		if r.VoiceAssim && pr.endsVoiceless(stem) {
			cr := []rune(add)
			if len(cr) > 0 && cr[0] != '~' {
				cr[0] = pr.devoiceRune(cr[0])
				add = string(cr)
			}
		}
		if r.SoftenStop && strings.HasPrefix(add, "~") {
			stem = pr.softenFinal(stem)
		}
		kind := "high"
		if r.Kind == "harm_low" {
			kind = "low"
		}
		return stem + strings.ReplaceAll(add, "~", string(harmonyVowel(kind, f))), true
	}
	return "", false
}

// invertMorphRule recovers candidate lemmas for surface under rule r, filtering
// every candidate by verifying that applyMorphRule(r, pr, cand) == surface.
func invertMorphRule(r MorphRule, pr *LangProfile, surface string) []string {
	if surface == "" {
		return nil
	}
	if r.StripApos {
		if i := strings.IndexRune(surface, '\''); i > 0 {
			return []string{surface[:i]}
		}
	}
	var cands []string
	addVerified := func(stem string) {
		if len([]rune(stem)) < 2 {
			return
		}
		cand := stem + r.Del
		if got, ok := applyMorphRule(r, pr, cand); ok && got == surface {
			cands = append(cands, cand)
		}
		if r.SoftenStop {
			if hard, changed := pr.hardenFinal(stem); changed {
				candH := hard + r.Del
				if got, ok := applyMorphRule(r, pr, candH); ok && got == surface {
					cands = append(cands, candH)
				}
			}
		}
	}
	switch r.Kind {
	case "suffix":
		if strings.HasSuffix(surface, r.Add) && len([]rune(surface)) > len([]rune(r.Add))+1 {
			sr := []rune(surface)
			stem := string(sr[:len(sr)-len([]rune(r.Add))])
			addVerified(stem)
		}
	case "prefix":
		if strings.HasPrefix(surface, r.Add) && len([]rune(surface)) > len([]rune(r.Add))+1 {
			sr := []rune(surface)
			stem := string(sr[len([]rune(r.Add)):])
			cand := r.Del + stem
			if got, ok := applyMorphRule(r, pr, cand); ok && got == surface {
				cands = append(cands, cand)
			}
		}
	case "circumfix":
		pre, suf, ok := strings.Cut(r.Add, "~")
		if ok && strings.HasPrefix(surface, pre) && strings.HasSuffix(surface, suf) {
			sr := []rune(surface)
			pn, sn := len([]rune(pre)), len([]rune(suf))
			if len(sr) > pn+sn+1 {
				addVerified(string(sr[pn : len(sr)-sn]))
			}
		}
	case "harm_high", "harm_low":
		vowels := []rune{'ı', 'i', 'u', 'ü'}
		if r.Kind == "harm_low" {
			vowels = []rune{'a', 'e'}
		}
		adds := []string{r.Add}
		if r.VoiceAssim && len([]rune(r.Add)) > 0 {
			ar := []rune(r.Add)
			if ar[0] != '~' {
				if dv := pr.devoiceRune(ar[0]); dv != ar[0] {
					ar[0] = dv
					adds = append(adds, string(ar))
				}
			}
		}
		for _, ad := range adds {
			for _, v := range vowels {
				suf := strings.ReplaceAll(ad, "~", string(v))
				if strings.HasSuffix(surface, suf) && len([]rune(surface)) > len([]rune(suf))+1 {
					sr := []rune(surface)
					addVerified(string(sr[:len(sr)-len([]rune(suf))]))
				}
			}
		}
	}
	return cands
}

func (p *Params) addMorphRule(lang string, r MorphRule) {
	if p.morphRules == nil {
		p.morphRules = map[string]map[string][]MorphRule{}
	}
	byFeat := p.morphRules[lang]
	if byFeat == nil {
		byFeat = map[string][]MorphRule{}
		p.morphRules[lang] = byFeat
	}
	byFeat[r.Feature] = append(byFeat[r.Feature], r)
}

func (p *Params) finalizeMorphRules() {
	for _, byFeat := range p.morphRules {
		for feat := range byFeat {
			sort.SliceStable(byFeat[feat], func(i, j int) bool {
				return byFeat[feat][i].Priority < byFeat[feat][j].Priority
			})
		}
	}
}

func (p *Params) addIrregular(lang, feature, lemma, surface string) {
	if p.irregs == nil {
		p.irregs = map[string]map[string]map[string]string{}
	}
	if p.irregs[lang] == nil {
		p.irregs[lang] = map[string]map[string]string{}
	}
	if p.irregs[lang][feature] == nil {
		p.irregs[lang][feature] = map[string]string{}
	}
	p.irregs[lang][feature][lemma] = surface

	if p.irregRev == nil {
		p.irregRev = map[string]map[string][]MorphAnalysis{}
	}
	if p.irregRev[lang] == nil {
		p.irregRev[lang] = map[string][]MorphAnalysis{}
	}
	p.irregRev[lang][surface] = append(p.irregRev[lang][surface], MorphAnalysis{Lemma: lemma, Feature: feature})
}

// InflectMemory applies memory-resident irregulars and ordered MorphRules for
// (lang, feature) to base.
func (p *Params) InflectMemory(lang, feature, base string) (string, bool) {
	return p.get().inflectMemoryDirect(lang, feature, base)
}

// inflectMemoryDirect applies memory-resident irregulars and MorphRules without
// calling p.get(), so compile-time bindings (SetDecl) avoid init cycles with Builtin.
func (p *Params) inflectMemoryDirect(lang, feature, base string) (string, bool) {
	if p == nil {
		return "", false
	}
	if lang == "" {
		lang = "en"
	}
	if byLemma := p.irregs[lang][feature]; byLemma != nil {
		if surface, ok := byLemma[base]; ok {
			return surface, true
		}
	}
	rules := p.morphRules[lang][feature]
	if len(rules) > 0 {
		pr := p.profiles[lang]
		if pr == nil {
			pr = defaultProfile(p.verbFinals[lang])
		}
		for _, r := range rules {
			if out, ok := applyMorphRule(r, pr, base); ok {
				return out, true
			}
		}
	}
	return p.inflectRule(lang, feature, base)
}

// Analyze runs all memory-resident irregulars and morphology rules for lang
// backward on surface and returns verified (Lemma, Feature) candidates.
func (p *Params) Analyze(lang, surface string) []MorphAnalysis {
	p = p.get()
	if lang == "" {
		lang = "en"
	}
	low := strings.ToLower(strings.TrimSpace(surface))
	if low == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []MorphAnalysis
	add := func(a MorphAnalysis) {
		key := a.Lemma + "\x00" + a.Feature
		if a.Lemma == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, a)
	}
	for _, a := range p.irregRev[lang][low] {
		add(a)
	}
	pr := p.profiles[lang]
	if pr == nil {
		pr = defaultProfile(p.verbFinals[lang])
	}
	byFeat := p.morphRules[lang]
	feats := sortedKeys(byFeat)
	for _, feat := range feats {
		for _, r := range byFeat[feat] {
			for _, lemma := range invertMorphRule(r, pr, low) {
				add(MorphAnalysis{Lemma: lemma, Feature: feat})
			}
		}
	}
	return out
}

// AnalyzeFeature returns candidate lemmas recovered for a specific feature
// (e.g. "acc", "abl", "past", "plural") from surface.
func (p *Params) AnalyzeFeature(lang, feature, surface string) []string {
	var out []string
	for _, a := range p.Analyze(lang, surface) {
		if a.Feature == feature {
			out = append(out, a.Lemma)
		}
	}
	return out
}

// IndefiniteIn attaches a language's memory-resident indefinite article rule
// (infl:<lang>:indef) to phrase, returning phrase unchanged when the language
// carries no indefinite article rule.
func (p *Params) IndefiniteIn(lang, phrase string) string {
	p = p.get()
	if out, ok := p.InflectMemory(lang, "indef", phrase); ok {
		return out
	}
	if lang == "" || lang == "en" {
		return Indefinite(phrase)
	}
	return phrase
}

// splitInflKey splits "past" or "past:10" into (feature, priority).
func splitInflKey(name string) (string, int) {
	if feat, prioStr, ok := strings.Cut(name, ":"); ok {
		if prio, err := strconv.Atoi(prioStr); err == nil {
			return feat, prio
		}
	}
	return name, 50
}
