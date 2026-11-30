package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"golem/internal/code"
	"golem/internal/events"
	"golem/internal/memory"
	"golem/internal/selfbuild"
	"golem/wire"
)

// Go AST comprehension in the durable KindCodeNode graph and verified
// AST-located logic self-patching.
//
// Parsed Go functions, control-flow steps, and call edges are stored as
// KindCodeNode fragments (automatically spared by nightly decay in Store.sleepTx)
// so GOLEM can inspect its own functions and control flow straight from memory.
// Logic patches go through AST validation, isolated selfbuild compilation and
// testing, and the multi-factor fitness gate before staging a candidate binary
// for operator-approved deployment.

const (
	astRelCF    = "ast_cf"
	astRelCalls = "ast_calls"
	astRelNext  = "ast_next"

	astFuncPrefix = "goast:func:"
	astCFPrefix   = "goast:cf:"
	astCallPrefix = "goast:call:"
)

// IndexedGoFunc is an inspectable Go function read back from GOLEM's durable
// KindCodeNode graph.
type IndexedGoFunc struct {
	NodeID      uint64
	Package     string
	FullName    string
	Signature   string
	Calls       []string
	ControlFlow []string
}

// IndexGoSource parses Go source code with go/parser and go/types and persists
// each function, its callees, and its ordered control-flow nodes as durable
// KindCodeNode fragments and links in memory.
func (d *Daemon) IndexGoSource(filename, src string) (int, error) {
	sums, err := code.ParseGoAST(filename, src)
	if err != nil {
		return 0, err
	}
	return d.storeFunctionSummaries(sums)
}

// IndexGoPackage parses all non-test Go files in pkgDir via go/parser and
// go/types and indexes them into durable KindCodeNode subgraphs.
func (d *Daemon) IndexGoPackage(pkgDir string) (int, error) {
	sums, err := code.ParsePackageAST(pkgDir)
	if err != nil {
		return 0, err
	}
	return d.storeFunctionSummaries(sums)
}

func (d *Daemon) storeFunctionSummaries(sums []code.FunctionSummary) (int, error) {
	now := time.Now()
	indexed := 0
	for _, sum := range sums {
		fnTpl := astFuncPrefix + sum.Package + "." + sum.FullName()
		fnNode, err := d.ensureCodeNode(fnTpl, sum.Signature, now)
		if err != nil {
			return indexed, err
		}
		// Refresh outgoing AST edges cleanly if the function is re-indexed.
		_ = d.store.DeleteLinksFrom(fnNode.ID, astRelCalls)
		_ = d.store.DeleteLinksFrom(fnNode.ID, astRelCF)

		var edges []memory.LinkEdge
		for _, callee := range sum.Calls {
			cNode, err := d.ensureCodeNode(astCallPrefix+callee, callee, now)
			if err != nil {
				continue
			}
			edges = append(edges, memory.LinkEdge{
				From:   fnNode.ID,
				To:     cNode.ID,
				Rel:    astRelCalls,
				Weight: 1.0,
			})
		}
		var prevCF uint64
		for i, cf := range sum.ControlFlow {
			cfTpl := fmt.Sprintf("%s%s.%s:%03d", astCFPrefix, sum.Package, sum.FullName(), i)
			cfContent := cf.Kind + ": " + cf.Detail
			cfNode, err := d.ensureCodeNode(cfTpl, cfContent, now)
			if err != nil {
				continue
			}
			edges = append(edges, memory.LinkEdge{
				From:   fnNode.ID,
				To:     cfNode.ID,
				Rel:    astRelCF,
				Weight: 1.0,
			})
			if prevCF != 0 {
				edges = append(edges, memory.LinkEdge{
					From:   prevCF,
					To:     cfNode.ID,
					Rel:    astRelNext,
					Weight: 1.0,
				})
			}
			prevCF = cfNode.ID
		}
		if len(edges) > 0 {
			if err := d.store.SetLinkRelBatch(edges); err != nil {
				return indexed, err
			}
		}
		indexed++
	}
	return indexed, nil
}

func (d *Daemon) ensureCodeNode(tpl, content string, at time.Time) (*memory.Fragment, error) {
	if existing, err := d.store.FragmentByTemplate(tpl); err == nil && existing != nil && existing.Kind == memory.KindCodeNode {
		if existing.Content != content {
			_ = d.store.UpdateContent(existing.ID, content, tpl)
			existing.Content = content
		}
		return existing, nil
	}
	f := &memory.Fragment{
		Kind:     memory.KindCodeNode,
		Channel:  "code",
		Category: "code",
		Content:  content,
		Template: tpl,
		Weight:   1.0,
		Time:     at,
	}
	if _, err := d.store.Encode(f); err != nil {
		return nil, err
	}
	return f, nil
}

// InspectGoFunction reads an indexed Go function's signature, callees, and
// ordered control-flow steps directly out of GOLEM's durable KindCodeNode
// graph. Matches by exact "<pkg>.<FullName>" or by "<FullName>" or bare name.
func (d *Daemon) InspectGoFunction(query string) (IndexedGoFunc, bool) {
	nodes, err := d.store.NodesByKind(memory.KindCodeNode)
	if err != nil {
		return IndexedGoFunc{}, false
	}
	q := strings.TrimSpace(query)
	var match *memory.Fragment
	for _, n := range nodes {
		if !strings.HasPrefix(n.Template, astFuncPrefix) {
			continue
		}
		rest := strings.TrimPrefix(n.Template, astFuncPrefix)
		pkg, full, _ := strings.Cut(rest, ".")
		_, bare := "", full
		if dot := strings.LastIndexByte(full, '.'); dot >= 0 {
			bare = full[dot+1:]
		}
		if rest == q || full == q || bare == q || pkg+"."+bare == q {
			match = n
			break
		}
	}
	if match == nil {
		return IndexedGoFunc{}, false
	}
	rest := strings.TrimPrefix(match.Template, astFuncPrefix)
	pkg, full, _ := strings.Cut(rest, ".")
	info := IndexedGoFunc{
		NodeID:    match.ID,
		Package:   pkg,
		FullName:  full,
		Signature: match.Content,
	}

	callEdges, _ := d.store.LinksFromRel([]uint64{match.ID}, astRelCalls)
	cfEdges, _ := d.store.LinksFromRel([]uint64{match.ID}, astRelCF)
	needIDs := make([]uint64, 0, len(callEdges)+len(cfEdges))
	for _, e := range callEdges {
		needIDs = append(needIDs, e.To)
	}
	for _, e := range cfEdges {
		needIDs = append(needIDs, e.To)
	}
	frags, _ := d.store.FragmentsByIDs(needIDs)
	byID := make(map[uint64]*memory.Fragment, len(frags))
	for _, f := range frags {
		byID[f.ID] = f
	}
	for _, e := range callEdges {
		if f := byID[e.To]; f != nil {
			info.Calls = append(info.Calls, f.Content)
		}
	}
	sort.Strings(info.Calls)

	var cfNodes []*memory.Fragment
	for _, e := range cfEdges {
		if f := byID[e.To]; f != nil {
			cfNodes = append(cfNodes, f)
		}
	}
	sort.Slice(cfNodes, func(i, j int) bool { return cfNodes[i].Template < cfNodes[j].Template })
	for _, f := range cfNodes {
		info.ControlFlow = append(info.ControlFlow, f.Content)
	}
	return info, true
}

// proposeLogicPatch validates a targeted AST-located logic patch against a
// function inside SourcePath, runs it through selfbuild.Build in an isolated
// copy (compile + full go test ./...), gates the candidate through fitness(),
// and stages the verified binary for operator-approved deployment. The
// original source tree is never modified and the live binary is never swapped.
func (d *Daemon) proposeLogicPatch(file, funcName, receiver, why string,
	apply func(src string) (string, error), fitness func() fitnessVerdict) selfbuild.Result {
	if !d.cfg.RuntimeEnabled || d.cfg.SourcePath == "" {
		return selfbuild.Result{Stage: "gate", Err: selfModShut}
	}
	root := filepath.Clean(d.cfg.SourcePath)
	full := filepath.Join(root, file)
	if full != root && !strings.HasPrefix(full, root+string(filepath.Separator)) {
		return selfbuild.Result{Stage: "read", Err: "the file must live inside the source tree"}
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return selfbuild.Result{Stage: "read", Err: err.Error()}
	}
	// Comprehend the file via Go AST first and verify the target function exists.
	sums, err := code.ParseGoAST(filepath.Base(file), string(raw))
	if err != nil {
		return selfbuild.Result{Stage: "read", Err: "source did not parse: " + err.Error()}
	}
	found := false
	for _, s := range sums {
		if s.Name == funcName && s.Receiver == receiver {
			found = true
			break
		}
	}
	if !found {
		return selfbuild.Result{Stage: "read", Err: fmt.Sprintf("target function %s not found in %s", funcName, file)}
	}
	// Dry-check the AST patch locally before spending an isolated tree copy + build.
	if _, err := apply(string(raw)); err != nil {
		return selfbuild.Result{Stage: "apply", Err: err.Error()}
	}

	ch := selfbuild.Change{
		File:  file,
		Apply: apply,
		Why:   why,
	}
	res := d.proposeSelfChange(ch, fitness)
	if res.Accepted {
		d.event(events.Event{Ev: "selfpatch", Cue: funcName, Tpl: file, Outcome: "staged"})
	}
	return res
}

// ListIndexedGoFuncs returns all Go functions currently persisted in the
// durable KindCodeNode graph, optionally filtered by package name.
func (d *Daemon) ListIndexedGoFuncs(pkgFilter string) []IndexedGoFunc {
	nodes, err := d.store.NodesByKind(memory.KindCodeNode)
	if err != nil {
		return nil
	}
	filter := strings.TrimSpace(pkgFilter)
	var out []IndexedGoFunc
	for _, n := range nodes {
		if !strings.HasPrefix(n.Template, astFuncPrefix) {
			continue
		}
		rest := strings.TrimPrefix(n.Template, astFuncPrefix)
		pkg, full, _ := strings.Cut(rest, ".")
		if filter != "" && pkg != filter {
			continue
		}
		out = append(out, IndexedGoFunc{
			NodeID:    n.ID,
			Package:   pkg,
			FullName:  full,
			Signature: n.Content,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Package != out[j].Package {
			return out[i].Package < out[j].Package
		}
		return out[i].FullName < out[j].FullName
	})
	return out
}

// FindGoCallers walks incoming ast_calls edges in the KindCodeNode graph to
// list every indexed function that calls target (matching exact callee name or
// suffix after '.').
func (d *Daemon) FindGoCallers(target string) []string {
	q := strings.TrimSpace(target)
	if q == "" {
		return nil
	}
	nodes, err := d.store.NodesByKind(memory.KindCodeNode)
	if err != nil {
		return nil
	}
	var callIDs []uint64
	for _, n := range nodes {
		if !strings.HasPrefix(n.Template, astCallPrefix) {
			continue
		}
		name := strings.TrimPrefix(n.Template, astCallPrefix)
		if name == q || strings.HasSuffix(name, "."+q) {
			callIDs = append(callIDs, n.ID)
		}
	}
	if len(callIDs) == 0 {
		return nil
	}
	edges, err := d.store.LinksToRel(callIDs, astRelCalls)
	if err != nil || len(edges) == 0 {
		return nil
	}
	seenID := map[uint64]bool{}
	callerIDs := make([]uint64, 0, len(edges))
	for _, e := range edges {
		if !seenID[e.From] {
			seenID[e.From] = true
			callerIDs = append(callerIDs, e.From)
		}
	}
	frags, err := d.store.FragmentsByIDs(callerIDs)
	if err != nil {
		return nil
	}
	var callers []string
	for _, f := range frags {
		if strings.HasPrefix(f.Template, astFuncPrefix) {
			callers = append(callers, strings.TrimPrefix(f.Template, astFuncPrefix))
		}
	}
	sort.Strings(callers)
	return callers
}

// SynthesizeFuncBody inspects a target Go function's real AST signature and
// assembles a verified Go function body from input=output examples using the
// code synthesis engine (expressions, conditionals, folds, and list transforms).
// Supported signatures: func(x int) int, func(xs []int) int, func(xs []int) []int.
func (d *Daemon) SynthesizeFuncBody(src, funcName, receiver, examplesSpec string) (string, error) {
	if !d.cfg.RuntimeEnabled {
		return "", fmt.Errorf("code synthesis needs runtime_enabled")
	}
	sums, err := code.ParseGoAST("source.go", src)
	if err != nil {
		return "", fmt.Errorf("source did not parse: %w", err)
	}
	var target *code.FunctionSummary
	for i := range sums {
		if sums[i].Name == funcName && sums[i].Receiver == receiver {
			target = &sums[i]
			break
		}
	}
	if target == nil {
		return "", fmt.Errorf("function %s not found in source", funcName)
	}
	if len(target.Params) != 1 || len(target.Results) != 1 {
		return "", fmt.Errorf("synthesis expects a unary function returning one value, got %s", target.Signature)
	}
	paramName, paramType, ok := splitTypedParam(target.Params[0])
	if !ok {
		return "", fmt.Errorf("target parameter %q needs a name and type", target.Params[0])
	}
	retType := strings.TrimSpace(target.Results[0])
	if fields := strings.Fields(retType); len(fields) == 2 {
		retType = fields[1]
	}

	switch {
	case paramType == "int" && retType == "int":
		ins, outs, err := parseIntPairs(examplesSpec)
		if err != nil {
			return "", err
		}
		if body, ok := d.code.SynthesizeExpr(paramName, ins, outs, d.evalCode); ok {
			if rendered, ok := code.RenderComputationBody(d.code, body); ok {
				return rendered, nil
			}
		}
		if body, ok := d.code.SynthesizeConditional(paramName, ins, outs, d.evalCode); ok {
			if rendered, ok := code.RenderComputationBody(d.code, body); ok {
				return rendered, nil
			}
		}
		return "", fmt.Errorf("no grounded int->int body fit the provided examples")

	case paramType == "[]int" && retType == "int":
		lists, outs, err := parseListIntPairs(examplesSpec)
		if err != nil {
			return "", err
		}
		if body, ok := d.code.SynthesizeFold(paramName, lists, outs, d.evalCode); ok {
			return body, nil
		}
		return "", fmt.Errorf("no grounded []int->int fold fit the provided examples")

	case paramType == "[]int" && retType == "[]int":
		inLists, outLists, err := parseListListPairs(examplesSpec)
		if err != nil {
			return "", err
		}
		if body, ok := d.code.SynthesizeListReturn(paramName, inLists, outLists, d.evalCode); ok {
			return body, nil
		}
		return "", fmt.Errorf("no grounded []int->[]int transform fit the provided examples")

	default:
		return "", fmt.Errorf("unsupported signature %s for example synthesis", target.Signature)
	}
}

func splitTypedParam(spec string) (name, typ string, ok bool) {
	fields := strings.Fields(strings.TrimSpace(spec))
	if len(fields) < 2 {
		return "", "", false
	}
	return fields[0], strings.Join(fields[1:], " "), true
}

func splitExampleItems(spec string) []string {
	sep := ","
	if strings.Contains(spec, ";") {
		sep = ";"
	}
	raw := strings.Split(spec, sep)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s := strings.TrimSpace(item); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseIntPairs(spec string) ([]string, []string, error) {
	items := splitExampleItems(spec)
	if len(items) < 2 {
		return nil, nil, fmt.Errorf("need at least 2 input=output examples")
	}
	ins := make([]string, 0, len(items))
	outs := make([]string, 0, len(items))
	for _, item := range items {
		a, b, ok := strings.Cut(item, "=")
		if !ok {
			return nil, nil, fmt.Errorf("invalid example %q (expected in=out)", item)
		}
		a, b = strings.TrimSpace(a), strings.TrimSpace(b)
		if _, err := strconv.Atoi(a); err != nil {
			return nil, nil, fmt.Errorf("example input %q is not an int", a)
		}
		if _, err := strconv.Atoi(b); err != nil {
			return nil, nil, fmt.Errorf("example output %q is not an int", b)
		}
		ins = append(ins, a)
		outs = append(outs, b)
	}
	return ins, outs, nil
}

func parseIntSliceLiteral(s string) ([]int, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	s = strings.TrimSpace(s)
	if s == "" {
		return []int{}, nil
	}
	parts := strings.Split(s, ",")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return nil, fmt.Errorf("invalid list element %q", p)
		}
		out = append(out, n)
	}
	return out, nil
}

func parseListIntPairs(spec string) ([][]int, []int, error) {
	items := strings.Split(spec, ";")
	var lists [][]int
	var outs []int
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		a, b, ok := strings.Cut(item, "=")
		if !ok {
			return nil, nil, fmt.Errorf("invalid list example %q (expected [1,2]=3)", item)
		}
		xs, err := parseIntSliceLiteral(a)
		if err != nil {
			return nil, nil, err
		}
		n, err := strconv.Atoi(strings.TrimSpace(b))
		if err != nil {
			return nil, nil, fmt.Errorf("example output %q is not an int", b)
		}
		lists = append(lists, xs)
		outs = append(outs, n)
	}
	if len(lists) < 2 {
		return nil, nil, fmt.Errorf("need at least 2 semicolon-separated [a,b]=out examples")
	}
	return lists, outs, nil
}

func parseListListPairs(spec string) ([][]int, [][]int, error) {
	items := strings.Split(spec, ";")
	var ins, outs [][]int
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		a, b, ok := strings.Cut(item, "=")
		if !ok {
			return nil, nil, fmt.Errorf("invalid list transform example %q (expected [1,2]=[2,4])", item)
		}
		xs, err := parseIntSliceLiteral(a)
		if err != nil {
			return nil, nil, err
		}
		ys, err := parseIntSliceLiteral(b)
		if err != nil {
			return nil, nil, err
		}
		ins = append(ins, xs)
		outs = append(outs, ys)
	}
	if len(ins) < 2 {
		return nil, nil, fmt.Errorf("need at least 2 semicolon-separated [a,b]=[c,d] examples")
	}
	return ins, outs, nil
}

func splitFuncTarget(spec, explicitRecv string) (funcName, receiver string) {
	funcName = strings.TrimSpace(spec)
	receiver = strings.TrimSpace(explicitRecv)
	if receiver == "" {
		if r, fn, ok := strings.Cut(funcName, "."); ok && r != "" && fn != "" {
			receiver, funcName = r, fn
		}
	}
	return funcName, receiver
}

func (d *Daemon) formatGoInspection(info IndexedGoFunc) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s.%s %s", info.Package, info.FullName, info.Signature)
	if len(info.Calls) > 0 {
		fmt.Fprintf(&b, "\ncalls: %s", strings.Join(info.Calls, ", "))
	} else {
		b.WriteString("\ncalls: (none)")
	}
	if callers := d.FindGoCallers(info.FullName); len(callers) > 0 {
		fmt.Fprintf(&b, "\ncalled by: %s", strings.Join(callers, ", "))
	}
	if len(info.ControlFlow) > 0 {
		limit := len(info.ControlFlow)
		if limit > 12 {
			limit = 12
		}
		fmt.Fprintf(&b, "\ncontrol flow (%d step(s)): %s", len(info.ControlFlow), strings.Join(info.ControlFlow[:limit], " -> "))
		if len(info.ControlFlow) > limit {
			fmt.Fprintf(&b, " -> ... (+%d more)", len(info.ControlFlow)-limit)
		}
	}
	return b.String()
}

// handleCode serves wire requests for Go AST comprehension and verified
// AST-located logic self-patching: list, index, inspect, callers, and patch.
func (d *Daemon) handleCode(req wire.Request) wire.Response {
	switch strings.ToLower(strings.TrimSpace(req.Arg)) {
	case "", "list":
		funcs := d.ListIndexedGoFuncs(req.Query)
		if len(funcs) == 0 {
			if strings.TrimSpace(req.Query) != "" {
				return wire.Response{OK: true, Say: fmt.Sprintf("no indexed Go functions in package %q.", strings.TrimSpace(req.Query))}
			}
			return wire.Response{OK: true, Say: "no Go functions indexed yet."}
		}
		lines := make([]string, 0, len(funcs))
		for _, fn := range funcs {
			lines = append(lines, fmt.Sprintf("%s.%s %s", fn.Package, fn.FullName, fn.Signature))
		}
		return wire.Response{OK: true, Say: strings.Join(lines, "\n")}

	case "index":
		if d.reqPrincipal.peerSource != "" || (!d.reqPrincipal.local && !d.reqPrincipal.architectSigned) {
			return wire.Response{Error: "indexing Go source requires architect authority"}
		}
		if strings.TrimSpace(req.Content) != "" {
			name := strings.TrimSpace(req.Query)
			if name == "" {
				name = "inline.go"
			}
			n, err := d.IndexGoSource(name, req.Content)
			if err != nil {
				return wire.Response{Error: err.Error()}
			}
			_ = d.store.Audit(time.Now().Unix(), "code-index", name, fmt.Sprintf("%d functions", n))
			return wire.Response{OK: true, Say: fmt.Sprintf("indexed %d Go function(s) from %s.", n, name)}
		}
		if d.cfg.SourcePath == "" {
			return wire.Response{Error: "source_path is not configured"}
		}
		rel := strings.TrimSpace(req.Query)
		if rel == "" {
			rel = "."
		}
		root := filepath.Clean(d.cfg.SourcePath)
		full := filepath.Join(root, rel)
		if full != root && !strings.HasPrefix(full, root+string(filepath.Separator)) {
			return wire.Response{Error: "path must stay inside source_path"}
		}
		st, err := os.Stat(full)
		if err != nil {
			return wire.Response{Error: err.Error()}
		}
		var n int
		if st.IsDir() {
			n, err = d.IndexGoPackage(full)
		} else {
			raw, rerr := os.ReadFile(full)
			if rerr != nil {
				return wire.Response{Error: rerr.Error()}
			}
			n, err = d.IndexGoSource(filepath.Base(full), string(raw))
		}
		if err != nil {
			return wire.Response{Error: err.Error()}
		}
		_ = d.store.Audit(time.Now().Unix(), "code-index", rel, fmt.Sprintf("%d functions", n))
		return wire.Response{OK: true, Say: fmt.Sprintf("indexed %d Go function(s) from %s.", n, rel)}

	case "inspect":
		q := strings.TrimSpace(req.Query)
		if q == "" {
			return wire.Response{Error: "inspect needs a function name"}
		}
		info, ok := d.InspectGoFunction(q)
		if !ok {
			return wire.Response{OK: true, Say: fmt.Sprintf("I have not indexed a Go function named %q yet.", q)}
		}
		return wire.Response{OK: true, Say: d.formatGoInspection(info)}

	case "callers":
		q := strings.TrimSpace(req.Query)
		if q == "" {
			return wire.Response{Error: "callers needs a function name"}
		}
		callers := d.FindGoCallers(q)
		if len(callers) == 0 {
			return wire.Response{OK: true, Say: fmt.Sprintf("No indexed Go functions call %s.", q)}
		}
		return wire.Response{OK: true, Say: fmt.Sprintf("%s is called by: %s.", q, strings.Join(callers, ", "))}

	case "patch":
		if !d.reqPrincipal.architectSigned {
			return wire.Response{Error: "patching the source needs the architect's signature"}
		}
		return d.handleCodePatch(req)

	default:
		return wire.Response{Error: fmt.Sprintf("unknown code subcommand %q (expected list, index, inspect, callers, or patch)", req.Arg)}
	}
}

func (d *Daemon) handleCodePatch(req wire.Request) wire.Response {
	if !d.cfg.RuntimeEnabled || d.cfg.SourcePath == "" {
		return wire.Response{OK: true, Say: "code patch gate: " + selfModShut}
	}
	file := strings.TrimSpace(req.Query)
	kind := strings.ToLower(strings.TrimSpace(req.Command))
	if file == "" || kind == "" {
		return wire.Response{Error: "code patch needs a file in query and kind (guard, return, body, synth) in command"}
	}
	root := filepath.Clean(d.cfg.SourcePath)
	full := filepath.Join(root, file)
	if full != root && !strings.HasPrefix(full, root+string(filepath.Separator)) {
		return wire.Response{OK: true, Say: "code patch read: the file must live inside the source tree"}
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return wire.Response{OK: true, Say: "code patch read: " + err.Error()}
	}
	parts := strings.Split(req.Content, "|")
	if len(parts) < 3 {
		return wire.Response{Error: "code patch content must carry |-separated fields: func|receiver|..."}
	}
	funcName, receiver := splitFuncTarget(parts[0], parts[1])
	if funcName == "" {
		return wire.Response{Error: "code patch needs a target function name"}
	}

	var apply func(string) (string, error)
	var summary string
	switch kind {
	case "guard":
		if len(parts) < 4 {
			return wire.Response{Error: "guard patch needs func|receiver|condExpr|returnStmt"}
		}
		condExpr, retStmt := strings.TrimSpace(parts[2]), strings.TrimSpace(parts[3])
		apply = func(src string) (string, error) {
			return code.InsertGuardClause(src, funcName, receiver, condExpr, retStmt)
		}
		summary = fmt.Sprintf("insert guard (%s) in %s", condExpr, funcName)
	case "return":
		if len(parts) < 4 {
			return wire.Response{Error: "return patch needs func|receiver|oldReturn|newReturn"}
		}
		oldRet, newRet := strings.TrimSpace(parts[2]), strings.TrimSpace(parts[3])
		apply = func(src string) (string, error) {
			return code.ReplaceReturnExpr(src, funcName, receiver, oldRet, newRet)
		}
		summary = fmt.Sprintf("rewrite return in %s", funcName)
	case "body":
		newBody := strings.Join(parts[2:], "|")
		apply = func(src string) (string, error) {
			return code.ReplaceFuncBody(src, funcName, receiver, newBody)
		}
		summary = fmt.Sprintf("replace body of %s", funcName)
	case "synth":
		examplesSpec := strings.Join(parts[2:], "|")
		synthBody, serr := d.SynthesizeFuncBody(string(raw), funcName, receiver, examplesSpec)
		if serr != nil {
			return wire.Response{OK: true, Say: "code patch synth: " + serr.Error()}
		}
		apply = func(src string) (string, error) {
			return code.ReplaceFuncBody(src, funcName, receiver, synthBody)
		}
		summary = fmt.Sprintf("synthesize body for %s (%s)", funcName, strings.Join(strings.Fields(synthBody), " "))
	default:
		return wire.Response{Error: fmt.Sprintf("unknown patch kind %q (expected guard, return, body, or synth)", kind)}
	}

	// Verify AST parse and patch dry-run before allocating an isolated build slot.
	if _, err := apply(string(raw)); err != nil {
		return wire.Response{OK: true, Say: "code patch apply: " + err.Error()}
	}
	why := "the architect asked: " + summary
	if d.reqPrincipal.sigFingerprint != "" {
		why += " (signed " + d.reqPrincipal.sigFingerprint + ")"
	}
	ch := selfbuild.Change{File: file, Apply: apply, Why: why}
	fitness := func() fitnessVerdict {
		return fitnessVerdict{improved: true, reason: "the architect asked; the deploy stays the architect's"}
	}
	if busy := d.beginSelfChange(ch, operatorCandidate, fitness, func(res selfbuild.Result) {
		if res.Err != "" {
			d.sayLine("the patch to " + funcName + " died at " + res.Stage + ": " + res.Err)
			return
		}
		d.event(events.Event{Ev: "selfpatch", Cue: funcName, Tpl: file, Outcome: "staged"})
		d.sayLine("the patch to " + funcName + " built and tested clean. The candidate waits at " +
			res.Candidate + " for the architect to deploy.")
	}); busy != "" {
		return wire.Response{OK: true, Say: "code patch: " + busy}
	}
	return wire.Response{OK: true, Say: "I am building and testing a candidate patch (" + summary + "). I stay awake while it runs and will say the outcome."}
}

// planCodeQuery answers natural-language questions about Go functions persisted
// in the KindCodeNode graph without interfering with general conversation.
func (d *Daemon) planCodeQuery(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	clean := strings.TrimRight(trimmed, " ?!.")
	low := strings.ToLower(clean)

	switch {
	case low == "list indexed functions" || low == "what go functions do you know" || low == "list go functions":
		funcs := d.ListIndexedGoFuncs("")
		if len(funcs) == 0 {
			return "I have not indexed any Go functions yet.", true
		}
		limit := len(funcs)
		if limit > 12 {
			limit = 12
		}
		names := make([]string, 0, limit)
		for _, fn := range funcs[:limit] {
			names = append(names, fn.Package+"."+fn.FullName)
		}
		if len(funcs) > limit {
			return fmt.Sprintf("I have indexed %d Go functions, including %s.", len(funcs), strings.Join(names, ", ")), true
		}
		return fmt.Sprintf("I have indexed %d Go functions: %s.", len(funcs), strings.Join(names, ", ")), true

	case strings.HasPrefix(low, "inspect function ") || strings.HasPrefix(low, "describe function ") || strings.HasPrefix(low, "show code for "):
		target := ""
		switch {
		case strings.HasPrefix(low, "inspect function "):
			target = strings.TrimSpace(clean[len("inspect function "):])
		case strings.HasPrefix(low, "describe function "):
			target = strings.TrimSpace(clean[len("describe function "):])
		case strings.HasPrefix(low, "show code for "):
			target = strings.TrimSpace(clean[len("show code for "):])
		}
		if target == "" {
			return "", false
		}
		info, ok := d.InspectGoFunction(target)
		if !ok {
			return fmt.Sprintf("I do not know a Go function named %s yet.", target), true
		}
		return d.formatGoInspection(info), true

	case strings.HasPrefix(low, "what does ") && strings.HasSuffix(low, " call"):
		target := strings.TrimSpace(clean[len("what does ") : len(clean)-len(" call")])
		if info, ok := d.InspectGoFunction(target); ok {
			if len(info.Calls) == 0 {
				return fmt.Sprintf("%s.%s does not call any functions.", info.Package, info.FullName), true
			}
			return fmt.Sprintf("%s.%s calls %s.", info.Package, info.FullName, strings.Join(info.Calls, ", ")), true
		}

	case strings.HasPrefix(low, "who calls ") || strings.HasPrefix(low, "what calls "):
		prefix := "who calls "
		if strings.HasPrefix(low, "what calls ") {
			prefix = "what calls "
		}
		target := strings.TrimSpace(clean[len(prefix):])
		if target == "" {
			return "", false
		}
		if callers := d.FindGoCallers(target); len(callers) > 0 {
			return fmt.Sprintf("%s is called by %s.", target, strings.Join(callers, ", ")), true
		}
		if info, ok := d.InspectGoFunction(target); ok {
			return fmt.Sprintf("No indexed Go functions call %s.%s.", info.Package, info.FullName), true
		}
	}
	return "", false
}
