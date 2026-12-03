package daemon

import (
	"sort"
	"strings"
	"time"

	"golem/internal/attention"
	"golem/internal/events"
	"golem/internal/grammar"
	"golem/internal/memory"
)

// Graph-native storage and recall of composable multi-clause utterances:
// multi-step procedures, conditional rules, causal/effect rules, and fallback
// or rollback branches.
//
// Each learned structure anchors on its telling moment (root) and attaches
// typed episodic child nodes via inspectable edges:
//   root --precondition--> cond moment   (template prefix "proc:cond:" or "proc:unless:")
//   root --step----------> step moments  (template prefix "proc:step:", chained by RelSuccessor)
//   root --cause---------> cause moment  (template prefix "proc:cause:" or "proc:effect:")
//   root --fallback------> fallback node (template prefix "proc:fallback:")
//
// Consolidated sleep replays and spares these structural edges and moments so
// operational knowledge persists across nights without drifting away.

const (
	procedureChannel      = "procedure"
	procStepPrefix        = "proc:step:"
	procCondPrefix        = "proc:cond:"
	procUnlessPrefix      = "proc:unless:"
	procCausePrefix       = "proc:cause:"
	procEffectCausePrefix = "proc:effect:"
	procFallbackPrefix    = "proc:fallback:"
)

// StoredProcedure is an inspectable procedure or conditional rule read back
// from the memory graph.
type StoredProcedure struct {
	RootID    uint64
	Raw       string
	Condition string
	Unless    bool
	Cause     string
	Effect    bool
	Steps     []string
	Fallback  string
}

// planCompound stores a parsed multi-clause, conditional, causal/effect,
// fallback, or multi-step procedural utterance as an auditable graph structure
// anchored at momentID. Plain questions are never stored as procedures.
func (d *Daemon) planCompound(frame grammar.Frame, raw string, momentID uint64) (string, bool) {
	if !frame.IsCompound() || frame.Force == grammar.ForceQuestion {
		return "", false
	}
	if momentID == 0 {
		return "", false
	}
	lang := frame.Lang
	if lang == "" {
		lang = "en"
	}
	stored := d.storeCompoundChildren(frame, momentID, lang)
	if !stored {
		return "", false
	}
	if d.followUp != "" {
		return d.followUp, true
	}
	return d.ackStatement(lang), true
}

func (d *Daemon) storeCompoundChildren(frame grammar.Frame, rootID uint64, lang string) bool {
	chem := d.chem.Snapshot()
	now := time.Now()
	wrote := false

	// Attach target entity link on the root when a grounded concept exists.
	if tgt := frame.TargetEntity(); tgt.Concept != nil {
		if err := d.store.LinkRel(rootID, tgt.Concept.ID, memory.RelPatient, comprehendWeight); err == nil {
			d.event(events.Event{Ev: "link", From: rootID, To: tgt.Concept.ID,
				Rel: memory.RelPatient, Weight: comprehendWeight})
		}
	}

	// 1. Precondition ("if ..." / "unless ...").
	if frame.Cond != nil {
		condText := d.compoundClauseText(lang, *frame.Cond)
		if condText != "" {
			prefix := procCondPrefix
			if frame.Unless {
				prefix = procUnlessPrefix
			}
			condNode := &memory.Fragment{
				Kind:     memory.KindEpisodic,
				Channel:  procedureChannel,
				Content:  condText,
				Template: prefix + attention.Normalize(condText),
				Limbic:   chem,
				Time:     now,
			}
			if _, err := d.store.Encode(condNode); err == nil {
				d.linkProcedureEdge(rootID, condNode.ID, memory.RelPrecondition)
				d.linkProcedureConcepts(condNode.ID, *frame.Cond)
				wrote = true
			}
		}
	}

	// 2. Cause / effect clause ("... because ..." / "..., so ...").
	if frame.Cause != nil {
		causeText := d.compoundClauseText(lang, *frame.Cause)
		if causeText != "" {
			prefix := procCausePrefix
			if frame.Clause == grammar.ClauseEffect {
				prefix = procEffectCausePrefix
			}
			causeNode := &memory.Fragment{
				Kind:     memory.KindEpisodic,
				Channel:  procedureChannel,
				Content:  causeText,
				Template: prefix + attention.Normalize(causeText),
				Limbic:   chem,
				Time:     now,
			}
			if _, err := d.store.Encode(causeNode); err == nil {
				d.linkProcedureEdge(rootID, causeNode.ID, memory.RelCause)
				d.linkProcedureConcepts(causeNode.ID, *frame.Cause)
				wrote = true
			}
		}
	}

	// 3. Ordered steps (or the single main clause when no explicit sequence).
	if len(frame.Steps) > 0 {
		var prevStepID uint64
		for i, st := range frame.Steps {
			stepText := d.compoundClauseText(lang, st)
			if stepText == "" {
				continue
			}
			stepNode := &memory.Fragment{
				Kind:     memory.KindEpisodic,
				Channel:  procedureChannel,
				Content:  stepText,
				Template: procStepPrefix + attention.Normalize(stepText),
				Limbic:   chem,
				Time:     now.Add(time.Duration(i+1) * time.Millisecond),
			}
			if _, err := d.store.Encode(stepNode); err != nil {
				continue
			}
			d.linkProcedureEdge(rootID, stepNode.ID, memory.RelStep)
			d.linkProcedureConcepts(stepNode.ID, st)
			if prevStepID != 0 {
				d.linkProcedureEdge(prevStepID, stepNode.ID, memory.RelSuccessor)
			}
			if st.IsCompound() {
				d.storeCompoundChildren(st, stepNode.ID, lang)
			}
			prevStepID = stepNode.ID
			wrote = true
		}
	} else {
		leaf := stripCompoundShell(frame)
		coreText := d.compoundClauseText(lang, leaf)
		if coreText != "" {
			stepNode := &memory.Fragment{
				Kind:     memory.KindEpisodic,
				Channel:  procedureChannel,
				Content:  coreText,
				Template: procStepPrefix + attention.Normalize(coreText),
				Limbic:   chem,
				Time:     now,
			}
			if _, err := d.store.Encode(stepNode); err == nil {
				d.linkProcedureEdge(rootID, stepNode.ID, memory.RelStep)
				d.linkProcedureConcepts(stepNode.ID, leaf)
				wrote = true
			}
		}
	}

	// 4. Fallback / rollback branch ("..., otherwise ...").
	if frame.Fallback != nil {
		fbText := d.compoundClauseText(lang, *frame.Fallback)
		if fbText != "" {
			fbNode := &memory.Fragment{
				Kind:     memory.KindEpisodic,
				Channel:  procedureChannel,
				Content:  fbText,
				Template: procFallbackPrefix + attention.Normalize(fbText),
				Limbic:   chem,
				Time:     now,
			}
			if _, err := d.store.Encode(fbNode); err == nil {
				d.linkProcedureEdge(rootID, fbNode.ID, memory.RelFallback)
				d.linkProcedureConcepts(fbNode.ID, *frame.Fallback)
				if frame.Fallback.IsCompound() {
					d.storeCompoundChildren(*frame.Fallback, fbNode.ID, lang)
				}
				wrote = true
			}
		}
	}

	return wrote
}

func (d *Daemon) linkProcedureEdge(from, to uint64, rel string) {
	if err := d.store.LinkRel(from, to, rel, comprehendWeight); err == nil {
		d.event(events.Event{Ev: "link", From: from, To: to, Rel: rel, Weight: comprehendWeight})
	}
}

func (d *Daemon) linkProcedureConcepts(nodeID uint64, f grammar.Frame) {
	if f.Agent.Concept != nil {
		d.linkProcedureEdge(nodeID, f.Agent.Concept.ID, memory.RelAgent)
	}
	if tgt := f.TargetEntity(); tgt.Concept != nil {
		d.linkProcedureEdge(nodeID, tgt.Concept.ID, memory.RelPatient)
	}
}

func stripCompoundShell(f grammar.Frame) grammar.Frame {
	f.Clause = grammar.ClauseNone
	f.Cond = nil
	f.Unless = false
	f.Cause = nil
	f.Steps = nil
	f.Fallback = nil
	return f
}

// compoundClauseText renders one sub-clause or procedural step into canonical
// lowercase text, preserving resolved anaphoric targets ("patch service api")
// over raw pronouns ("patch it").
func (d *Daemon) compoundClauseText(lang string, f grammar.Frame) string {
	if f.IsCompound() {
		f.Lang = lang
		if s, ok := d.gram.RealizeCompound(f, d.chem.Snapshot()); ok {
			return strings.TrimSpace(strings.TrimRight(lowerFirst(s), ".!?"))
		}
	}
	if f.Force == grammar.ForceCommand && !f.Action.Empty() {
		act := f.Action.Speak()
		tgt := f.Target.Speak()
		if tgt == "" {
			tgt = f.Patient.Speak()
		}
		if tgt != "" {
			if parts := strings.Fields(act); len(parts) == 2 && isTrailingState(parts[1]) {
				return parts[0] + " " + tgt + " " + parts[1]
			}
			return act + " " + tgt
		}
		return act
	}
	if s := strings.TrimSpace(strings.TrimRight(f.Raw, ".!?")); s != "" {
		return s
	}
	f.Lang = lang
	if s := d.realizeAs(lang, f, d.chem.Snapshot()); s != "" {
		return strings.TrimSpace(strings.TrimRight(lowerFirst(s), ".!?"))
	}
	return ""
}

func isTrailingState(tok string) bool {
	switch tok {
	case "offline", "online", "down", "up", "out":
		return true
	}
	return false
}

// RecallProcedures walks stored procedure, precondition, and fallback edges in
// the memory graph and returns matching procedures ranked by query overlap
// (newest first on ties). An empty query returns all stored procedures.
func (d *Daemon) RecallProcedures(query string) []StoredProcedure {
	stepEdges, _ := d.store.LinksByRel(memory.RelStep)
	condEdges, _ := d.store.LinksByRel(memory.RelPrecondition)
	fbEdges, _ := d.store.LinksByRel(memory.RelFallback)
	causeEdges, _ := d.store.LinksByRel(memory.RelCause)
	succEdges, _ := d.store.LinksByRel(memory.RelSuccessor)

	// Collect all root IDs that anchor a procedure (excluding nested child nodes
	// that are themselves a step or fallback of an outer procedure).
	childNodes := make(map[uint64]bool, len(stepEdges)+len(fbEdges))
	for _, e := range stepEdges {
		childNodes[e.To] = true
	}
	for _, e := range fbEdges {
		childNodes[e.To] = true
	}

	rootSet := make(map[uint64]bool)
	stepsByRoot := make(map[uint64][]uint64)
	for _, e := range stepEdges {
		stepsByRoot[e.From] = append(stepsByRoot[e.From], e.To)
		if !childNodes[e.From] {
			rootSet[e.From] = true
		}
	}
	condByRoot := make(map[uint64]uint64)
	for _, e := range condEdges {
		condByRoot[e.From] = e.To
		if !childNodes[e.From] {
			rootSet[e.From] = true
		}
	}
	fbByRoot := make(map[uint64]uint64)
	for _, e := range fbEdges {
		fbByRoot[e.From] = e.To
		if !childNodes[e.From] {
			rootSet[e.From] = true
		}
	}
	causeByRoot := make(map[uint64]uint64)
	for _, e := range causeEdges {
		if rootSet[e.From] {
			causeByRoot[e.From] = e.To
		}
	}
	if len(rootSet) == 0 {
		return nil
	}

	nextStep := make(map[uint64]uint64, len(succEdges))
	for _, e := range succEdges {
		if childNodes[e.From] && childNodes[e.To] {
			nextStep[e.From] = e.To
		}
	}

	needIDs := make([]uint64, 0, len(rootSet)*4)
	seenNeed := make(map[uint64]bool)
	addNeed := func(id uint64) {
		if id != 0 && !seenNeed[id] {
			seenNeed[id] = true
			needIDs = append(needIDs, id)
		}
	}
	for rid := range rootSet {
		addNeed(rid)
		addNeed(condByRoot[rid])
		addNeed(fbByRoot[rid])
		addNeed(causeByRoot[rid])
		for _, sid := range stepsByRoot[rid] {
			addNeed(sid)
		}
	}
	frags, err := d.store.FragmentsByIDs(needIDs)
	if err != nil {
		return nil
	}
	byID := make(map[uint64]*memory.Fragment, len(frags))
	for _, f := range frags {
		byID[f.ID] = f
	}

	qToks := procedureQueryTokens(query)
	type scoredProc struct {
		proc  StoredProcedure
		score int
	}
	var out []scoredProc
	for rid := range rootSet {
		rootFrag := byID[rid]
		if rootFrag == nil {
			continue
		}
		proc := StoredProcedure{
			RootID: rid,
			Raw:    rootFrag.Content,
		}
		if cid := condByRoot[rid]; cid != 0 {
			if cf := byID[cid]; cf != nil {
				proc.Condition = cf.Content
				proc.Unless = strings.HasPrefix(cf.Template, procUnlessPrefix)
			}
		}
		if cid := causeByRoot[rid]; cid != 0 {
			if cf := byID[cid]; cf != nil && (strings.HasPrefix(cf.Template, procCausePrefix) || strings.HasPrefix(cf.Template, procEffectCausePrefix)) {
				proc.Cause = cf.Content
				proc.Effect = strings.HasPrefix(cf.Template, procEffectCausePrefix)
			}
		}
		if fid := fbByRoot[rid]; fid != 0 {
			if ff := byID[fid]; ff != nil {
				proc.Fallback = ff.Content
			}
		}
		orderedIDs := orderStepIDs(stepsByRoot[rid], nextStep)
		for _, sid := range orderedIDs {
			if sf := byID[sid]; sf != nil && sf.Content != "" {
				proc.Steps = append(proc.Steps, sf.Content)
			}
		}
		if len(qToks) == 0 {
			out = append(out, scoredProc{proc: proc, score: 1})
			continue
		}
		sc := scoreProcedureMatch(proc, qToks)
		if sc > 0 {
			out = append(out, scoredProc{proc: proc, score: sc})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].proc.RootID > out[j].proc.RootID
	})
	res := make([]StoredProcedure, len(out))
	for i, sp := range out {
		res[i] = sp.proc
	}
	return res
}

func orderStepIDs(ids []uint64, nextStep map[uint64]uint64) []uint64 {
	if len(ids) <= 1 {
		return ids
	}
	inSet := make(map[uint64]bool, len(ids))
	hasPred := make(map[uint64]bool, len(ids))
	for _, id := range ids {
		inSet[id] = true
	}
	for _, id := range ids {
		if nxt, ok := nextStep[id]; ok && inSet[nxt] {
			hasPred[nxt] = true
		}
	}
	sorted := append([]uint64(nil), ids...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })

	var ordered []uint64
	visited := make(map[uint64]bool, len(ids))
	for _, id := range sorted {
		if hasPred[id] || visited[id] {
			continue
		}
		for cur := id; cur != 0 && inSet[cur] && !visited[cur]; cur = nextStep[cur] {
			visited[cur] = true
			ordered = append(ordered, cur)
		}
	}
	for _, id := range sorted {
		if !visited[id] {
			ordered = append(ordered, id)
		}
	}
	return ordered
}

// planProcedureRecall answers questions asking how to carry out a stored
// procedure or what to do under a stored condition, reconstructing a compound
// Frame from the graph and realizing it through RealizeCompound.
func (d *Daemon) planProcedureRecall(frame grammar.Frame, raw string) (string, bool) {
	if frame.Force != grammar.ForceQuestion {
		return "", false
	}
	query, ok := extractProcedureQuery(frame, raw)
	if !ok {
		return "", false
	}
	matches := d.RecallProcedures(query)
	if len(matches) == 0 {
		return "", false
	}
	lang := frame.Lang
	if lang == "" {
		lang = "en"
	}
	recFrame := reconstructProcedureFrame(matches[0], lang)
	if line := d.realizeAs(lang, recFrame, d.chem.Snapshot()); line != "" {
		return line, true
	}
	return "", false
}

func extractProcedureQuery(frame grammar.Frame, raw string) (string, bool) {
	// Leading conditional question: "if the disk is full, what do you do?"
	if frame.Cond != nil {
		if q := strings.TrimSpace(frame.Cond.Raw); q != "" {
			return q, true
		}
	}
	low := strings.ToLower(strings.TrimSpace(strings.TrimRight(raw, ".!? ")))
	prefixes := []string{
		"what do you do if ",
		"what do you do when ",
		"what do we do if ",
		"what do we do when ",
		"what is the procedure for ",
		"what is the procedure to ",
		"how do you ",
		"how do i ",
		"how do we ",
		"how to ",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(low, p) {
			rest := strings.TrimSpace(low[len(p):])
			if rest != "" {
				return rest, true
			}
		}
	}
	return "", false
}

func reconstructProcedureFrame(proc StoredProcedure, lang string) grammar.Frame {
	f := grammar.Frame{
		Force: grammar.ForceStatement,
		Lang:  lang,
		Raw:   proc.Raw,
	}
	if len(proc.Steps) > 1 {
		f.Clause = grammar.ClauseSequence
		f.Force = grammar.ForceCommand
		f.Steps = make([]grammar.Frame, len(proc.Steps))
		for i, st := range proc.Steps {
			f.Steps[i] = grammar.Frame{Force: grammar.ForceStatement, Lang: lang, Raw: st}
		}
	} else if len(proc.Steps) == 1 {
		f.Raw = proc.Steps[0]
	}
	if proc.Condition != "" {
		cond := grammar.Frame{Force: grammar.ForceStatement, Lang: lang, Raw: proc.Condition}
		f.Cond = &cond
		f.Unless = proc.Unless
		if f.Clause == grammar.ClauseNone {
			f.Clause = grammar.ClauseCondition
		}
	}
	if proc.Cause != "" {
		cause := grammar.Frame{Force: grammar.ForceStatement, Lang: lang, Raw: proc.Cause}
		f.Cause = &cause
		if proc.Effect {
			f.Clause = grammar.ClauseEffect
		} else if f.Clause == grammar.ClauseNone {
			f.Clause = grammar.ClauseCause
		}
	}
	if proc.Fallback != "" {
		fb := grammar.Frame{Force: grammar.ForceStatement, Lang: lang, Raw: proc.Fallback}
		f.Fallback = &fb
		if f.Clause == grammar.ClauseNone {
			f.Clause = grammar.ClauseFallback
		}
	}
	return f
}

var procQueryStop = map[string]bool{
	"the": true, "a": true, "an": true, "to": true, "for": true,
	"of": true, "in": true, "on": true, "at": true, "is": true,
	"are": true, "be": true, "do": true, "you": true, "i": true,
	"we": true, "it": true, "that": true, "this": true, "and": true,
	"or": true, "if": true, "when": true, "then": true,
}

func procedureQueryTokens(s string) []string {
	toks, _ := grammar.Tokenize(s)
	out := make([]string, 0, len(toks))
	seen := make(map[string]bool, len(toks))
	for _, t := range toks {
		if procQueryStop[t] || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

func scoreProcedureMatch(proc StoredProcedure, qToks []string) int {
	hay := strings.ToLower(proc.Condition + " " + proc.Cause + " " + strings.Join(proc.Steps, " ") + " " + proc.Fallback + " " + proc.Raw)
	hToks, _ := grammar.Tokenize(hay)
	hSet := make(map[string]bool, len(hToks))
	for _, t := range hToks {
		hSet[t] = true
	}
	hits := 0
	for _, qt := range qToks {
		if hSet[qt] {
			hits++
		}
	}
	if hits == 0 {
		return 0
	}
	// Require all content query tokens to match when querying 1-2 keywords, or
	// at least half for longer queries, so unrelated procedures never answer.
	if len(qToks) <= 2 && hits < len(qToks) {
		return 0
	}
	if hits*2 < len(qToks) {
		return 0
	}
	return hits
}

func (d *Daemon) tokenOverlapScore(lang string, queryToks, targetToks []string) int {
	if len(queryToks) == 0 || len(targetToks) == 0 {
		return 0
	}
	lang = normalizeTongue(lang)
	tSet := make(map[string]bool, len(targetToks)*2)
	for _, t := range targetToks {
		tSet[t] = true
		if d.gram != nil {
			for _, cand := range d.gram.StemCandidates(lang, t) {
				tSet[cand] = true
			}
		}
	}
	hits := 0
	for _, q := range queryToks {
		matched := tSet[q]
		if !matched && d.gram != nil {
			for _, cand := range d.gram.StemCandidates(lang, q) {
				if tSet[cand] {
					matched = true
					break
				}
			}
		}
		if matched {
			hits++
		}
	}
	if hits == 0 {
		return 0
	}
	if len(queryToks) <= 2 && hits < len(queryToks) {
		return 0
	}
	if hits*2 < len(queryToks) || hits*2 < len(targetToks) {
		return 0
	}
	return hits
}

// planWhyProcedure answers "why ..." queries over stored causal and effect
// procedures in memory, chaining up to three causal links when one procedure's
// cause matches another procedure's outcome steps.
func (d *Daemon) planWhyProcedure(frame grammar.Frame, raw string) (string, bool) {
	low := strings.ToLower(strings.TrimSpace(strings.TrimRight(raw, ".!? ")))
	query := ""
	for _, pre := range []string{"why did ", "why does ", "why do ", "why was ", "why is ", "why ", "neden ", "niçin ", "cur ", "por qué "} {
		if strings.HasPrefix(low, pre) {
			query = strings.TrimSpace(low[len(pre):])
			break
		}
	}
	if query == "" {
		return "", false
	}
	all := d.RecallProcedures("")
	if len(all) == 0 {
		return "", false
	}
	findCauseFor := func(q string, seen map[uint64]bool) (StoredProcedure, bool) {
		qToks := procedureQueryTokens(q)
		if len(qToks) == 0 {
			return StoredProcedure{}, false
		}
		var best StoredProcedure
		bestScore := 0
		for _, proc := range all {
			if proc.Cause == "" || seen[proc.RootID] {
				continue
			}
			target := strings.Join(proc.Steps, " ")
			if target == "" {
				target = proc.Raw
			}
			sc := d.tokenOverlapScore(frame.Lang, qToks, procedureQueryTokens(target))
			if sc > bestScore || (sc == bestScore && sc > 0 && proc.RootID > best.RootID) {
				best = proc
				bestScore = sc
			}
		}
		return best, bestScore > 0
	}

	seen := map[uint64]bool{}
	var reasons []string
	curQuery := query
	for hop := 0; hop < 3; hop++ {
		proc, ok := findCauseFor(curQuery, seen)
		if !ok {
			break
		}
		seen[proc.RootID] = true
		reasons = append(reasons, proc.Cause)
		curQuery = proc.Cause
	}
	if len(reasons) == 0 {
		return "", false
	}
	return d.realizeWhyChain(normalizeTongue(frame.Lang), reasons), true
}

// planWhatIfConditional answers hypothetical "what if ..." queries by matching
// stored conditional ("if ..." / "unless ...") and effect rules without mutating
// long-term facts.
func (d *Daemon) planWhatIfConditional(lang, clause string) (string, bool) {
	qToks := procedureQueryTokens(clause)
	if len(qToks) == 0 {
		return "", false
	}
	all := d.RecallProcedures("")
	var best StoredProcedure
	bestScore := 0
	bestCond := ""
	for _, proc := range all {
		cond := proc.Condition
		if cond == "" && proc.Effect {
			cond = proc.Cause
		}
		if cond == "" || len(proc.Steps) == 0 {
			continue
		}
		sc := d.tokenOverlapScore(lang, qToks, procedureQueryTokens(cond))
		if sc > bestScore || (sc == bestScore && sc > 0 && proc.RootID > best.RootID) {
			best = proc
			bestScore = sc
			bestCond = cond
		}
	}
	if bestScore == 0 {
		return "", false
	}
	lang = normalizeTongue(lang)
	thenWord := d.gram.Word(lang, "then")
	if thenWord == "" {
		thenWord = "then"
	}
	otherwiseWord := d.gram.Word(lang, "otherwise")
	if otherwiseWord == "" {
		otherwiseWord = "otherwise"
	}
	outcome := strings.Join(best.Steps, " "+thenWord+" ")
	if best.Fallback != "" {
		outcome += ", " + otherwiseWord + " " + best.Fallback
	}
	return d.realizeWhatIf(lang, bestCond, outcome, best.Unless), true
}
