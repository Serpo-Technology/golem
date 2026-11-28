package grammar

import (
	"strings"

	"golem/internal/limbic"
	"golem/internal/memory"
)

// Composable multi-clause parsing and realization over Frame.
//
// Single-clause utterances bypass this layer completely so existing parsing
// remains unchanged. Multi-clause utterances (conditionals, causal/effect
// pairs, fallback/rollback branches, and multi-step procedural sequences) split
// on clause punctuation and seeded connectives, parse each sub-clause
// recursively, and resolve cross-step target anaphora ("take service api
// offline, patch it" -> patch targets service api).

// trailingStateWords are state complements that sit after a target entity in
// operational imperatives ("take service api offline", "bring worker online").
// Separating them from the entity span lets "service api" resolve cleanly as
// the target entity while keeping the full action phrase intact.
var trailingStateWords = map[string]bool{
	"offline": true,
	"online":  true,
	"down":    true,
	"up":      true,
	"out":     true,
}

// leadSequencers are discourse ordering markers stripped from the start of
// individual procedural steps ("first drain connections, then stop api").
var leadSequencers = map[string]bool{
	"first":   true,
	"second":  true,
	"third":   true,
	"then":    true,
	"next":    true,
	"finally": true,
	"and":     true,
	"sonra":   true,
	"önce":    true,
	"ve":      true,
	"deinde":  true,
	"et":      true,
}

// phrasalParticles combine with an opening verb when immediately adjacent
// ("roll back the patch", "shut down api", "bring up worker").
var phrasalParticles = map[string]bool{
	"back": true,
	"down": true,
	"up":   true,
	"off":  true,
	"out":  true,
	"over": true,
}

// parseCompound attempts to decompose a multi-clause, conditional, causal,
// fallback, or procedural sequence utterance into a composed Frame. It returns
// (Frame{}, false) for single clauses and single-clause idioms.
func (p *Params) parseCompound(lang, utterance string, question bool, resolve func(string) *memory.Fragment) (Frame, bool) {
	raw := strings.TrimSpace(utterance)
	if raw == "" {
		return Frame{}, false
	}
	rawNoMark := strings.TrimRight(raw, ".!? ")
	if rawNoMark == "" {
		return Frame{}, false
	}
	low := strings.ToLower(rawNoMark)

	// Guard single-clause idioms and discourse moves so they keep their exact
	// existing single-clause parses.
	if low == "if so" || low == "what else" || low == "and then" || low == "never mind" ||
		strings.HasPrefix(low, "suppose ") || strings.Contains(low, "if you know") ||
		strings.HasPrefix(low, "no,") || strings.HasPrefix(low, "yes,") {
		return Frame{}, false
	}
	if yesW := strings.ToLower(p.Word(lang, "yes")); yesW != "" && strings.HasPrefix(low, yesW+",") {
		return Frame{}, false
	}
	if noW := strings.ToLower(p.Word(lang, "no")); noW != "" && strings.HasPrefix(low, noW+",") {
		return Frame{}, false
	}
	toks, q := Tokenize(rawNoMark)
	if len(toks) < 3 {
		return Frame{}, false
	}
	isQuestion := question || q || p.hasQuestionToken(lang, toks)
	// Do not split proportion analogies ("A is to B as C is to what") or nested
	// wh questions ("who chased what the dog chased").
	if _, _, _, ok := p.proportionParts(lang, toks); ok {
		return Frame{}, false
	}
	if _, _, ok := p.splitNested(lang, toks); ok {
		return Frame{}, false
	}

	// 1. Fallback / rollback branch: "<main>, otherwise <fallback>" or "; else <fallback>".
	if left, right, ok := p.splitFallback(lang, rawNoMark); ok {
		mainF := p.parseSubClause(lang, left, isQuestion, resolve)
		fbF := p.parseSubClause(lang, right, false, resolve)
		if mainF.Force == ForceCommand && fbF.Action.Empty() {
			fbF = p.normalizeProceduralStep(lang, right, fbF, resolve)
		}
		mainF.Fallback = &fbF
		if mainF.Clause == ClauseNone {
			mainF.Clause = ClauseFallback
		}
		if mainF.Raw == "" {
			mainF.Raw = rawNoMark
		}
		return mainF, true
	}

	// 2. Leading conditional: "if <cond>, <main>" / "if <cond> then <main>" / "unless <cond>, <main>".
	if condRaw, mainRaw, unless, ok := p.splitLeadingConditional(lang, rawNoMark); ok {
		condF := p.parseSubClause(lang, condRaw, false, resolve)
		if unless {
			condF.Negate = !condF.Negate
		}
		mainF := p.parseSubClause(lang, mainRaw, isQuestion, resolve)
		if !mainF.IsCompound() && !isQuestion && p.looksProcedural(lang, mainRaw) {
			mainF = p.normalizeProceduralStep(lang, mainRaw, mainF, resolve)
		}
		mainF.Cond = &condF
		mainF.Unless = unless
		if mainF.Clause == ClauseNone {
			mainF.Clause = ClauseCondition
		}
		if mainF.Raw == "" {
			mainF.Raw = rawNoMark
		}
		return mainF, true
	}

	// 3. Causal / effect clauses: "<main> because <cause>" or "<cause>, so <effect>" / "<cause> therefore <effect>".
	if mainRaw, causeRaw, ok := p.splitByWord(lang, rawNoMark, p.CauseWord); ok {
		mainF := p.parseSubClause(lang, mainRaw, isQuestion, resolve)
		causeF := p.parseSubClause(lang, causeRaw, false, resolve)
		mainF.Cause = &causeF
		if mainF.Clause == ClauseNone {
			mainF.Clause = ClauseCause
		}
		if mainF.Raw == "" {
			mainF.Raw = rawNoMark
		}
		return mainF, true
	}
	if causeRaw, effectRaw, ok := p.splitEffect(lang, rawNoMark); ok {
		causeF := p.parseSubClause(lang, causeRaw, false, resolve)
		effectF := p.parseSubClause(lang, effectRaw, isQuestion, resolve)
		if !effectF.IsCompound() && !isQuestion && p.looksProcedural(lang, effectRaw) {
			effectF = p.normalizeProceduralStep(lang, effectRaw, effectF, resolve)
		}
		effectF.Cause = &causeF
		if effectF.Clause == ClauseNone {
			effectF.Clause = ClauseEffect
		}
		if effectF.Raw == "" {
			effectF.Raw = rawNoMark
		}
		return effectF, true
	}

	// 4. Multi-step procedural or sequential clauses:
	//    "drain connections, take service api offline, patch it, verify health"
	//    "first drain connections, then stop api, and verify health"
	if !isQuestion {
		if stepRaws, ok := p.splitSequenceSteps(lang, rawNoMark); ok {
			steps := make([]Frame, 0, len(stepRaws))
			var lastTarget Term
			allCommands := true
			for _, sr := range stepRaws {
				st := p.parseStep(lang, sr, resolve)
				if st.Force != ForceCommand {
					allCommands = false
				}
				// Anaphoric resolution across sequential steps: "take service api
				// offline, patch it" inherits "service api" as patch's target.
				if st.Pro && st.Target.Empty() && !lastTarget.Empty() {
					st.Target = lastTarget
				}
				if !st.Target.Empty() {
					lastTarget = st.Target
				}
				steps = append(steps, st)
			}
			f := Frame{
				Force:  steps[0].Force,
				Raw:    rawNoMark,
				Clause: ClauseSequence,
				Steps:  steps,
			}
			if allCommands {
				f.Force = ForceCommand
			}
			if lang != "en" {
				f.Lang = lang
			}
			for _, st := range steps {
				if !st.Target.Empty() {
					f.Target = st.Target
					break
				}
			}
			return f, true
		}
	}

	return Frame{}, false
}

// parseSubClause parses a sub-clause recursively so nested compounds work
// ("if the disk is full, drain connections and restart nginx, otherwise alert").
func (p *Params) parseSubClause(lang, raw string, question bool, resolve func(string) *memory.Fragment) Frame {
	raw = strings.TrimSpace(strings.TrimRight(raw, ".!? "))
	if f, ok := p.parseCompound(lang, raw, question, resolve); ok {
		return f
	}
	toks, q := Tokenize(raw)
	if len(toks) == 0 {
		return Frame{Force: ForceStatement}
	}
	f := p.parse(lang, toks, question || q, resolve)
	f.Raw = raw
	return f
}

// parseStep parses one step of a sequence and normalizes procedural action and
// target entity roles when the step is verb-initial.
func (p *Params) parseStep(lang, raw string, resolve func(string) *memory.Fragment) Frame {
	raw = strings.TrimSpace(strings.TrimRight(raw, ".!? "))
	if f, ok := p.parseCompound(lang, raw, false, resolve); ok {
		return f
	}
	toks, _ := Tokenize(raw)
	if len(toks) == 0 {
		return Frame{Force: ForceCommand, Raw: raw}
	}
	f := p.parse(lang, toks, false, resolve)
	f.Raw = raw
	if p.looksProcedural(lang, raw) || f.Force == ForceCommand {
		f = p.normalizeProceduralStep(lang, raw, f, resolve)
	}
	return f
}

// normalizeProceduralStep extracts an operational verb Action and Target entity
// from a verb-initial imperative step ("drain connections", "take service api
// offline", "patch it", "roll back the patch").
func (p *Params) normalizeProceduralStep(lang, raw string, f Frame, resolve func(string) *memory.Fragment) Frame {
	toks, _ := Tokenize(raw)
	if len(toks) == 0 {
		return f
	}
	// Strip leading politeness/sequencers if any slipped through.
	for len(toks) > 1 && (leadSequencers[toks[0]] || toks[0] == "please") {
		toks = toks[1:]
	}
	f.Force = ForceCommand
	f.Raw = raw

	verb := toks[0]
	rest := toks[1:]
	// Combine immediate phrasal particle ("roll back", "shut down", "bring up").
	if len(rest) > 0 && phrasalParticles[rest[0]] {
		verb = verb + " " + rest[0]
		rest = rest[1:]
	}
	// Capture trailing state complement ("take service api offline" -> action "take offline", target "service api").
	if len(rest) >= 2 && trailingStateWords[rest[len(rest)-1]] {
		verb = verb + " " + rest[len(rest)-1]
		rest = rest[:len(rest)-1]
	}

	if f.Action.Empty() || f.Action.Phrase != verb {
		f.Action = resolveTerm(verb, resolve)
	}

	// Build target phrase from remaining non-determiner tokens.
	var targetToks []string
	for _, tok := range rest {
		cat := p.category(lang, tok)
		if cat == catDet || cat == catFn {
			continue
		}
		if cat == catPro {
			f.Pro = true
			continue
		}
		targetToks = append(targetToks, tok)
	}
	if len(targetToks) > 0 {
		targetPhrase := strings.Join(targetToks, " ")
		f.Target = resolveTerm(targetPhrase, resolve)
		if f.Patient.Empty() {
			f.Patient = f.Target
		}
	}
	return f
}

// looksProcedural reports whether raw has the shape of an English/verb-medial
// operational step (verb-initial, no copula, no wh-word, no leading determiner
// or subject-deixis).
func (p *Params) looksProcedural(lang, raw string) bool {
	toks, q := Tokenize(raw)
	if q || len(toks) < 2 {
		return false
	}
	for len(toks) > 1 && (leadSequencers[toks[0]] || toks[0] == "please") {
		toks = toks[1:]
	}
	if len(toks) < 2 {
		return false
	}
	firstCat := p.category(lang, toks[0])
	switch firstCat {
	case catDet, catWh, catCop, catDeixis, catPro, catNeg:
		return false
	}
	for _, tok := range toks {
		cat := p.category(lang, tok)
		if cat == catCop || cat == catWh {
			return false
		}
	}
	return true
}

// splitFallback splits "<main>, otherwise <fb>" / "<main> otherwise <fb>" /
// "<main>, else <fb>" / "<main>; else <fb>", while avoiding inline ternary
// code expressions ("a if a > b else b").
func (p *Params) splitFallback(lang, raw string) (left, right string, ok bool) {
	fields := strings.Fields(raw)
	for i := 1; i < len(fields)-1; i++ {
		w := cleanToken(strings.ToLower(fields[i]))
		isFallback := p.FallbackWord(lang, w)
		// Allow "else" only after explicit clause punctuation ("," or ";"),
		// never inside inline ternary "X if C else Y".
		if !isFallback && w == "else" {
			prev := fields[i-1]
			if strings.HasSuffix(prev, ",") || strings.HasSuffix(prev, ";") {
				isFallback = true
			}
		}
		if !isFallback {
			continue
		}
		left = strings.TrimRight(strings.Join(fields[:i], " "), ",; ")
		right = strings.TrimSpace(strings.Join(fields[i+1:], " "))
		if left != "" && right != "" {
			return left, right, true
		}
	}
	return "", "", false
}

// splitLeadingConditional splits "if <cond>, <main>", "if <cond> then <main>",
// "unless <cond>, <main>", and their Turkish/Latin equivalents.
func (p *Params) splitLeadingConditional(lang, raw string) (cond, main string, unless, ok bool) {
	fields := strings.Fields(raw)
	if len(fields) < 4 {
		return "", "", false, false
	}
	first := cleanToken(strings.ToLower(fields[0]))
	isCond := p.CondWord(lang, first)
	isUnless := p.UnlessWord(lang, first)
	if !isCond && !isUnless {
		return "", "", false, false
	}
	rest := strings.TrimSpace(strings.Join(fields[1:], " "))
	// Prefer explicit clause delimiter (",", ";") first.
	for i, ch := range rest {
		if ch == ',' || ch == ';' {
			c := strings.TrimSpace(rest[:i])
			m := strings.TrimSpace(rest[i+1:])
			// Strip optional "then" right after the comma ("if X, then Y").
			mFields := strings.Fields(m)
			if len(mFields) >= 2 && p.SeqWord(lang, cleanToken(strings.ToLower(mFields[0]))) {
				m = strings.TrimSpace(strings.Join(mFields[1:], " "))
			}
			if c != "" && m != "" {
				return c, m, isUnless, true
			}
		}
	}
	// Fall back to explicit sequence pivot ("if the test fails then roll back").
	rFields := strings.Fields(rest)
	for i := 1; i < len(rFields)-1; i++ {
		if p.SeqWord(lang, cleanToken(strings.ToLower(rFields[i]))) {
			c := strings.TrimSpace(strings.Join(rFields[:i], " "))
			m := strings.TrimSpace(strings.Join(rFields[i+1:], " "))
			if c != "" && m != "" {
				return c, m, isUnless, true
			}
		}
	}
	return "", "", false, false
}

// splitByWord splits raw at the first occurrence of a token matching pred
// with non-empty clauses on both sides.
func (p *Params) splitByWord(lang, raw string, pred func(string, string) bool) (left, right string, ok bool) {
	fields := strings.Fields(raw)
	for i := 1; i < len(fields)-1; i++ {
		w := cleanToken(strings.ToLower(fields[i]))
		if !pred(lang, w) {
			continue
		}
		left = strings.TrimRight(strings.Join(fields[:i], " "), ",; ")
		right = strings.TrimSpace(strings.Join(fields[i+1:], " "))
		if left != "" && right != "" {
			return left, right, true
		}
	}
	return "", "", false
}

// splitEffect splits "<cause> therefore <effect>" or "<cause>, so <effect>".
// Bare "so" without preceding punctuation is ignored so degree phrases ("so
// big") and "if so" stay untouched.
func (p *Params) splitEffect(lang, raw string) (cause, effect string, ok bool) {
	fields := strings.Fields(raw)
	for i := 1; i < len(fields)-1; i++ {
		w := cleanToken(strings.ToLower(fields[i]))
		if !p.EffectWord(lang, w) {
			continue
		}
		if w == "so" {
			prev := fields[i-1]
			if !strings.HasSuffix(prev, ",") && !strings.HasSuffix(prev, ";") {
				continue
			}
		}
		cause = strings.TrimRight(strings.Join(fields[:i], " "), ",; ")
		effect = strings.TrimSpace(strings.Join(fields[i+1:], " "))
		if cause != "" && effect != "" {
			return cause, effect, true
		}
	}
	return "", "", false
}

// splitSequenceSteps breaks a multi-step operational/procedural instruction
// into ordered steps on ";", ",", "and then", "then", or "and" (between two
// procedural steps). Bare noun lists ("a cat, a dog") are rejected.
func (p *Params) splitSequenceSteps(lang, raw string) ([]string, bool) {
	// First split on explicit semicolons or commas.
	var chunks []string
	if strings.ContainsAny(raw, ";,") {
		cur := strings.Builder{}
		for _, r := range raw {
			if r == ';' || r == ',' {
				if s := strings.TrimSpace(cur.String()); s != "" {
					chunks = append(chunks, s)
				}
				cur.Reset()
				continue
			}
			cur.WriteRune(r)
		}
		if s := strings.TrimSpace(cur.String()); s != "" {
			chunks = append(chunks, s)
		}
	} else {
		chunks = []string{raw}
	}

	// Further split any chunk on explicit "and then" / "then" pivots.
	var expanded []string
	for _, ch := range chunks {
		expanded = append(expanded, p.splitSeqConnectors(lang, ch)...)
	}

	// If still a single chunk, check for "verb1 obj1 and verb2 obj2" where both
	// halves are clear procedural imperatives (e.g. "drain connections and restart nginx").
	if len(expanded) == 1 {
		if a, b, ok := p.splitProceduralAnd(lang, expanded[0]); ok {
			expanded = []string{a, b}
		}
	}

	if len(expanded) < 2 {
		return nil, false
	}

	// Clean leading discourse sequencers and verify that steps are genuine
	// clauses/actions rather than a bare noun list ("a cat, a dog, a wolf").
	steps := make([]string, 0, len(expanded))
	procCount := 0
	for _, part := range expanded {
		part = stripLeadingSequencers(part)
		toks, _ := Tokenize(part)
		if len(toks) < 2 {
			return nil, false
		}
		if p.looksProcedural(lang, part) {
			procCount++
		}
		steps = append(steps, part)
	}
	// Require at least two procedural steps, or an explicit semicolon/then
	// delimiter between full clauses, so ordinary noun lists stay single clauses.
	hasExplicitDelim := strings.Contains(raw, ";") || hasSeqWord(p, lang, raw)
	if procCount < len(steps) && !hasExplicitDelim {
		return nil, false
	}
	return steps, true
}

func (p *Params) splitSeqConnectors(lang, chunk string) []string {
	fields := strings.Fields(chunk)
	var out []string
	start := 0
	for i := 1; i < len(fields)-1; i++ {
		w := cleanToken(strings.ToLower(fields[i]))
		if !p.SeqWord(lang, w) {
			continue
		}
		// In postpositional ablative tongues (e.g. Turkish "X'ten sonra" /
		// "Xdan sonra"), an ablative noun before a temporal postposition is a
		// temporal qualifier, never a clause-sequence connector.
		if p.Profile(lang).Adposition == "post" && p.category(lang, w) == catRel {
			prevTok := cleanToken(strings.ToLower(fields[i-1]))
			if len(p.AnalyzeFeature(lang, "abl", prevTok)) > 0 {
				continue
			}
		}
		cut := i
		coordW := p.Word(lang, "coord")
		if coordW == "" {
			coordW = "and"
		}
		if i > start {
			prevW := cleanToken(strings.ToLower(fields[i-1]))
			if prevW == "and" || prevW == coordW {
				cut = i - 1
			}
		}
		if cut > start {
			if seg := strings.TrimSpace(strings.Join(fields[start:cut], " ")); seg != "" {
				out = append(out, seg)
			}
			start = i + 1
		}
	}
	if start < len(fields) {
		if seg := strings.TrimSpace(strings.Join(fields[start:], " ")); seg != "" {
			out = append(out, seg)
		}
	}
	if len(out) == 0 {
		return []string{chunk}
	}
	return out
}

func (p *Params) hasQuestionToken(lang string, toks []string) bool {
	for _, tok := range toks {
		if p.category(lang, tok) == catWh {
			return true
		}
		if p.IsPolarParticle(lang, tok) {
			return true
		}
	}
	return false
}

func (p *Params) splitProceduralAnd(lang, raw string) (string, string, bool) {
	coord := p.Word(lang, "coord")
	if coord == "" {
		coord = "and"
	}
	fields := strings.Fields(raw)
	for i := 2; i < len(fields)-2; i++ {
		if cleanToken(strings.ToLower(fields[i])) != coord {
			continue
		}
		left := strings.TrimSpace(strings.Join(fields[:i], " "))
		right := strings.TrimSpace(strings.Join(fields[i+1:], " "))
		if p.looksProcedural(lang, left) && p.looksProcedural(lang, right) {
			return left, right, true
		}
	}
	return "", "", false
}

func stripLeadingSequencers(s string) string {
	fields := strings.Fields(s)
	for len(fields) > 1 {
		w := cleanToken(strings.ToLower(fields[0]))
		if !leadSequencers[w] {
			break
		}
		fields = fields[1:]
	}
	return strings.TrimSpace(strings.Join(fields, " "))
}

func hasSeqWord(p *Params, lang, raw string) bool {
	toks, _ := Tokenize(raw)
	for i := 1; i < len(toks)-1; i++ {
		if p.SeqWord(lang, toks[i]) {
			return true
		}
	}
	return false
}

// RealizeCompound renders a composable multi-clause, conditional, causal,
// fallback, or procedural Frame back into natural surface text in the frame's
// language. Returns ("", false) when the frame is a single flat clause.
func (p *Params) RealizeCompound(f Frame, chem limbic.State) (string, bool) {
	if !f.IsCompound() {
		return "", false
	}
	p = p.get()
	lang := f.Lang
	if lang == "" {
		lang = "en"
	}
	body := p.realizeClauseBody(lang, f, chem)
	if body == "" {
		return "", false
	}
	mark := "."
	if f.Force == ForceQuestion {
		mark = "?"
	}
	return sentence(body, mark), true
}

func (p *Params) realizeClauseBody(lang string, f Frame, chem limbic.State) string {
	// Start from the core (sequence or atomic leaf) before wrapping with
	// condition, cause, and fallback in natural clause order.
	var core string
	if len(f.Steps) > 0 {
		thenWord := p.Word(lang, "then")
		if thenWord == "" {
			thenWord = "then"
		}
		parts := make([]string, 0, len(f.Steps))
		for _, st := range f.Steps {
			s := p.realizeClauseBody(lang, st, chem)
			if s != "" {
				parts = append(parts, s)
			}
		}
		core = strings.Join(parts, ", "+thenWord+" ")
	} else {
		core = p.realizeLeafBody(lang, f, chem)
	}

	if f.Cond != nil {
		cond := *f.Cond
		if f.Unless {
			cond.Negate = !cond.Negate
		}
		condBody := p.realizeClauseBody(lang, cond, chem)
		if condBody != "" && core != "" {
			kw := p.Word(lang, "if")
			if f.Unless {
				if u := p.Word(lang, "unless"); u != "" {
					kw = u
				}
			}
			if kw == "" {
				kw = "if"
			}
			core = kw + " " + condBody + ", " + core
		}
	}

	if f.Cause != nil {
		causeBody := p.realizeClauseBody(lang, *f.Cause, chem)
		if causeBody != "" && core != "" {
			if f.Clause == ClauseEffect {
				kw := p.Word(lang, "therefore")
				if kw == "" {
					kw = "therefore"
				}
				core = causeBody + ", " + kw + " " + core
			} else {
				kw := p.Word(lang, "because")
				if kw == "" {
					kw = "because"
				}
				core = core + " " + kw + " " + causeBody
			}
		}
	}

	if f.Fallback != nil {
		fbBody := p.realizeClauseBody(lang, *f.Fallback, chem)
		if fbBody != "" && core != "" {
			kw := p.Word(lang, "otherwise")
			if kw == "" {
				kw = "otherwise"
			}
			core = core + "; " + kw + " " + fbBody
		}
	}
	return core
}

func (p *Params) realizeLeafBody(lang string, f Frame, chem limbic.State) string {
	// Strip compound wrappers so leaf realization never recurses.
	leaf := f
	leaf.Clause = ClauseNone
	leaf.Cond = nil
	leaf.Cause = nil
	leaf.Steps = nil
	leaf.Fallback = nil
	if leaf.Lang == "" && lang != "en" {
		leaf.Lang = lang
	}
	// Procedural command leaf: render "<action> <target>" cleanly, keeping any
	// resolved anaphoric Target explicit ("patch service api" instead of "patch it").
	if leaf.Force == ForceCommand && !leaf.Action.Empty() {
		act := leaf.Action.Speak()
		tgt := leaf.Target.Speak()
		if tgt == "" {
			tgt = leaf.Patient.Speak()
		}
		if tgt != "" {
			// If Action carries a trailing state word ("take offline"), place
			// the target between verb and state ("take service api offline").
			if parts := strings.Fields(act); len(parts) == 2 && trailingStateWords[parts[1]] {
				return parts[0] + " " + tgt + " " + parts[1]
			}
			return act + " " + tgt
		}
		return act
	}
	if s, ok := p.RealizeDecl(leaf, chem); ok {
		return strings.TrimRight(lowerLead(s), ".!?")
	}
	if leaf.Raw != "" {
		return strings.TrimSpace(strings.TrimRight(leaf.Raw, ".!?"))
	}
	return strings.TrimRight(lowerLead(p.Realize(leaf, chem)), ".!?")
}

func lowerLead(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "I ") || s == "I" {
		return s
	}
	r := []rune(s)
	return strings.ToLower(string(r[0])) + string(r[1:])
}
