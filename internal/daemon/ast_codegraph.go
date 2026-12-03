package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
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
// code synthesis engine.
func (d *Daemon) SynthesizeFuncBody(src, funcName, receiver, examplesSpec string) (string, error) {
	body, _, err := d.SynthesizeFuncBodyWithImports(src, funcName, receiver, examplesSpec)
	return body, err
}

// SynthesizeFuncBodyWithImports synthesizes a grounded Go function body and
// returns any additional standard-library imports referenced by that body.
func (d *Daemon) SynthesizeFuncBodyWithImports(src, funcName, receiver, examplesSpec string) (string, []string, error) {
	if !d.cfg.RuntimeEnabled {
		return "", nil, fmt.Errorf("code synthesis needs runtime_enabled")
	}
	sums, err := code.ParseGoAST("source.go", src)
	if err != nil {
		return "", nil, fmt.Errorf("source did not parse: %w", err)
	}
	var target *code.FunctionSummary
	for i := range sums {
		if sums[i].Name == funcName && sums[i].Receiver == receiver {
			target = &sums[i]
			break
		}
	}
	if target == nil {
		return "", nil, fmt.Errorf("function %s not found in source", funcName)
	}

	var paramName, paramType string
	switch {
	case len(target.Params) == 1:
		var ok bool
		paramName, paramType, ok = splitTypedParam(target.Params[0])
		if !ok {
			return "", nil, fmt.Errorf("target parameter %q needs a name and type", target.Params[0])
		}
	case len(target.Params) == 0 && target.Receiver != "":
		paramName = code.ParseReceiverIdent(src, funcName, receiver)
		if paramName == "" {
			return "", nil, fmt.Errorf("receiver parameter on %s needs a name", target.Signature)
		}
		paramType = target.Receiver
	default:
		return "", nil, fmt.Errorf("synthesis expects a unary function or zero-arg method, got %s", target.Signature)
	}

	if len(target.Results) < 1 || len(target.Results) > 2 {
		return "", nil, fmt.Errorf("synthesis expects one or (T, error) return value, got %s", target.Signature)
	}
	retType := bareResultType(target.Results[0])
	returnsErr := len(target.Results) == 2 && bareResultType(target.Results[1]) == "error"
	if len(target.Results) == 2 && !returnsErr {
		return "", nil, fmt.Errorf("unsupported multi-return signature %s for example synthesis", target.Signature)
	}

	if returnsErr {
		return d.synthesizeErrorFuncBody(paramName, paramType, retType, examplesSpec)
	}

	switch {
	case paramType == "int" && retType == "int":
		ins, outs, err := parseIntPairs(examplesSpec)
		if err != nil {
			return "", nil, err
		}
		if body, ok := d.code.SynthesizeExpr(paramName, ins, outs, d.evalCode); ok {
			if rendered, ok := code.RenderComputationBody(d.code, body); ok {
				return rendered, nil, nil
			}
		}
		if body, ok := d.code.SynthesizeConditional(paramName, ins, outs, d.evalCode); ok {
			if rendered, ok := code.RenderComputationBody(d.code, body); ok {
				return rendered, nil, nil
			}
		}
		return "", nil, fmt.Errorf("no grounded int->int body fit the provided examples")

	case paramType == "[]int" && retType == "int":
		lists, outs, err := parseListIntPairs(examplesSpec)
		if err != nil {
			return "", nil, err
		}
		if body, ok := d.code.SynthesizeFold(paramName, lists, outs, d.evalCode); ok {
			return body, nil, nil
		}
		return "", nil, fmt.Errorf("no grounded []int->int fold fit the provided examples")

	case paramType == "[]int" && retType == "[]int":
		inLists, outLists, err := parseListListPairs(examplesSpec)
		if err != nil {
			return "", nil, err
		}
		if body, ok := d.code.SynthesizeListReturn(paramName, inLists, outLists, d.evalCode); ok {
			return body, nil, nil
		}
		return "", nil, fmt.Errorf("no grounded []int->[]int transform fit the provided examples")

	case paramType == "string":
		return d.synthesizeStringFuncBody(paramName, retType, examplesSpec)

	default:
		structs, serr := code.ParseStructsAST(src)
		if serr == nil {
			baseStruct := strings.TrimPrefix(strings.TrimSpace(paramType), "*")
			if fields, ok := structs[baseStruct]; ok {
				return d.synthesizeStructFuncBody(paramName, paramType, baseStruct, fields, retType, examplesSpec)
			}
		}
		return "", nil, fmt.Errorf("unsupported signature %s for example synthesis", target.Signature)
	}
}

func bareResultType(spec string) string {
	t := strings.TrimSpace(spec)
	if fields := strings.Fields(t); len(fields) >= 2 {
		return strings.Join(fields[1:], " ")
	}
	return t
}

func unquoteExampleToken(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
	}
	return s
}

func parseStringPairsRaw(spec string) ([][2]string, error) {
	items := splitExampleItems(spec)
	if len(items) < 2 {
		return nil, fmt.Errorf("need at least 2 input=output examples")
	}
	pairs := make([][2]string, 0, len(items))
	for _, item := range items {
		a, b, ok := strings.Cut(item, "=")
		if !ok {
			return nil, fmt.Errorf("invalid example %q (expected in=out)", item)
		}
		pairs = append(pairs, [2]string{unquoteExampleToken(a), unquoteExampleToken(b)})
	}
	return pairs, nil
}

func isErrorOutputSpec(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	return low == "err" || low == "error" || strings.HasPrefix(low, "err:")
}

func bodyImports(body string) []string {
	var imports []string
	if strings.Contains(body, "errors.") {
		imports = append(imports, "errors")
	}
	if strings.Contains(body, "strings.") {
		imports = append(imports, "strings")
	}
	return imports
}

func (d *Daemon) evalFirstBodyCandidate(decls, paramName, paramType, retExprType string, bodies []string, caseBlock string) (string, bool) {
	const batchSize = 30
	for start := 0; start < len(bodies); start += batchSize {
		end := start + batchSize
		if end > len(bodies) {
			end = len(bodies)
		}
		batch := bodies[start:end]
		needErrors, needStrings := false, false
		for _, b := range batch {
			if strings.Contains(b, "errors.") {
				needErrors = true
			}
			if strings.Contains(b, "strings.") {
				needStrings = true
			}
		}
		var sb strings.Builder
		sb.WriteString("package main\n\nimport (\n\t\"fmt\"\n")
		if needErrors {
			sb.WriteString("\t\"errors\"\n")
		}
		if needStrings {
			sb.WriteString("\t\"strings\"\n")
		}
		sb.WriteString(")\n\n")
		if decls != "" {
			sb.WriteString(decls)
			sb.WriteString("\n\n")
		}
		for i, b := range batch {
			fmt.Fprintf(&sb, "func _cand%d(%s %s) %s {\n\t%s\n}\n", i, paramName, paramType, retExprType, strings.ReplaceAll(b, "\n", "\n\t"))
		}
		sb.WriteString("func main() {\n")
		if needErrors {
			sb.WriteString("\t_ = errors.New\n")
		}
		if needStrings {
			sb.WriteString("\t_ = strings.TrimSpace\n")
		}
		for i := range batch {
			fmt.Fprintf(&sb, "\tif func() bool {\n\t\tfn := _cand%d\n\t\t_ = fn\n\t\t%s\n\t\treturn true\n\t}() {\n\t\tfmt.Println(%d)\n\t\treturn\n\t}\n", i, caseBlock, i)
		}
		sb.WriteString("}\n")
		out, ok := d.evalCode(sb.String())
		if !ok {
			continue
		}
		out = strings.TrimSpace(out)
		if idx, err := strconv.Atoi(out); err == nil && idx >= 0 && idx < len(batch) {
			return batch[idx], true
		}
	}
	return "", false
}

func stringTransformCandidates(paramName string, pairs [][2]string) []string {
	cands := []string{
		"return " + paramName,
		fmt.Sprintf("return strings.TrimSpace(%s)", paramName),
		fmt.Sprintf("return strings.ToLower(%s)", paramName),
		fmt.Sprintf("return strings.ToUpper(%s)", paramName),
		fmt.Sprintf("return strings.ToLower(strings.TrimSpace(%s))", paramName),
		fmt.Sprintf("return strings.ToUpper(strings.TrimSpace(%s))", paramName),
		fmt.Sprintf("return strings.Join(strings.Fields(%s), \" \")", paramName),
		fmt.Sprintf("return strings.ReplaceAll(%s, \" \", \"_\")", paramName),
		fmt.Sprintf("return strings.ReplaceAll(%s, \" \", \"-\")", paramName),
		fmt.Sprintf("return strings.ReplaceAll(%s, \" \", \"\")", paramName),
		fmt.Sprintf("return strings.TrimPrefix(%s, \"/\")", paramName),
		fmt.Sprintf("return strings.TrimSuffix(%s, \"/\")", paramName),
	}
	if len(pairs) > 0 {
		in0, out0 := pairs[0][0], pairs[0][1]
		if len(out0) > len(in0) && strings.HasSuffix(out0, in0) {
			pre := out0[:len(out0)-len(in0)]
			cands = append(cands, fmt.Sprintf("return %q + %s", pre, paramName))
		}
		if len(out0) > len(in0) && strings.HasPrefix(out0, in0) {
			suf := out0[len(in0):]
			cands = append(cands, fmt.Sprintf("return %s + %q", paramName, suf))
		}
		trimmed := strings.TrimSpace(in0)
		if trimmed != "" && len(out0) > len(trimmed) && strings.HasSuffix(out0, trimmed) {
			pre := out0[:len(out0)-len(trimmed)]
			cands = append(cands, fmt.Sprintf("return %q + strings.TrimSpace(%s)", pre, paramName))
		}
	}
	return cands
}

func (d *Daemon) synthesizeStringFuncBody(paramName, retType, examplesSpec string) (string, []string, error) {
	pairs, err := parseStringPairsRaw(examplesSpec)
	if err != nil {
		return "", nil, err
	}
	switch retType {
	case "string":
		var cases strings.Builder
		for _, p := range pairs {
			fmt.Fprintf(&cases, "if fn(%q) != %q { return false }\n\t\t", p[0], p[1])
		}
		if body, ok := d.evalFirstBodyCandidate("", paramName, "string", "string", stringTransformCandidates(paramName, pairs), cases.String()); ok {
			return body, bodyImports(body), nil
		}
		return "", nil, fmt.Errorf("no grounded string->string body fit the provided examples")

	case "bool":
		var cases strings.Builder
		var posInputs []string
		for _, p := range pairs {
			b, err := strconv.ParseBool(strings.TrimSpace(p[1]))
			if err != nil {
				return "", nil, fmt.Errorf("example output %q is not a bool", p[1])
			}
			if b {
				posInputs = append(posInputs, p[0])
			}
			fmt.Fprintf(&cases, "if fn(%q) != %t { return false }\n\t\t", p[0], b)
		}
		cands := []string{
			fmt.Sprintf("return len(%s) == 0", paramName),
			fmt.Sprintf("return len(%s) > 0", paramName),
			fmt.Sprintf("return strings.TrimSpace(%s) == \"\"", paramName),
			fmt.Sprintf("return strings.TrimSpace(%s) != \"\"", paramName),
		}
		for _, tok := range []string{"@", " ", "/", "_", "-", ".go", "http://", "https://"} {
			cands = append(cands,
				fmt.Sprintf("return strings.Contains(%s, %q)", paramName, tok),
				fmt.Sprintf("return strings.HasPrefix(%s, %q)", paramName, tok),
				fmt.Sprintf("return strings.HasSuffix(%s, %q)", paramName, tok),
			)
		}
		if len(posInputs) > 0 && len(posInputs[0]) >= 2 {
			first := posInputs[0]
			for l := 1; l <= len(first) && l <= 8; l++ {
				pre := first[:l]
				suf := first[len(first)-l:]
				cands = append(cands,
					fmt.Sprintf("return strings.HasPrefix(%s, %q)", paramName, pre),
					fmt.Sprintf("return strings.HasSuffix(%s, %q)", paramName, suf),
					fmt.Sprintf("return strings.Contains(%s, %q)", paramName, pre),
				)
			}
		}
		if body, ok := d.evalFirstBodyCandidate("", paramName, "string", "bool", cands, cases.String()); ok {
			return body, bodyImports(body), nil
		}
		return "", nil, fmt.Errorf("no grounded string->bool predicate fit the provided examples")

	case "int":
		var cases strings.Builder
		for _, p := range pairs {
			n, err := strconv.Atoi(strings.TrimSpace(p[1]))
			if err != nil {
				return "", nil, fmt.Errorf("example output %q is not an int", p[1])
			}
			fmt.Fprintf(&cases, "if fn(%q) != %d { return false }\n\t\t", p[0], n)
		}
		cands := []string{
			fmt.Sprintf("return len(%s)", paramName),
			fmt.Sprintf("return len(strings.TrimSpace(%s))", paramName),
			fmt.Sprintf("return len(strings.Fields(%s))", paramName),
			fmt.Sprintf("return strings.Count(%s, \" \")", paramName),
			fmt.Sprintf("return strings.Count(%s, \",\")", paramName),
			fmt.Sprintf("return strings.Count(%s, \"/\")", paramName),
			fmt.Sprintf("return strings.Count(%s, \"\\n\")", paramName),
		}
		if body, ok := d.evalFirstBodyCandidate("", paramName, "string", "int", cands, cases.String()); ok {
			return body, bodyImports(body), nil
		}
		return "", nil, fmt.Errorf("no grounded string->int body fit the provided examples")

	default:
		return "", nil, fmt.Errorf("unsupported return type %s for string synthesis", retType)
	}
}

func (d *Daemon) synthesizeErrorFuncBody(paramName, paramType, retType, examplesSpec string) (string, []string, error) {
	items := splitExampleItems(examplesSpec)
	if len(items) < 2 {
		return "", nil, fmt.Errorf("need at least 2 input=output examples")
	}
	var validPairs, errPairs [][2]string
	for _, item := range items {
		a, b, ok := strings.Cut(item, "=")
		if !ok {
			return "", nil, fmt.Errorf("invalid example %q (expected in=out)", item)
		}
		lhs := unquoteExampleToken(a)
		rhs := strings.TrimSpace(b)
		if isErrorOutputSpec(rhs) {
			errPairs = append(errPairs, [2]string{lhs, rhs})
		} else {
			validPairs = append(validPairs, [2]string{lhs, unquoteExampleToken(rhs)})
		}
	}
	if len(validPairs) == 0 {
		return "", nil, fmt.Errorf("need at least 1 non-error example")
	}

	switch {
	case paramType == "int" && retType == "int":
		ins := make([]string, len(validPairs))
		outs := make([]string, len(validPairs))
		for i, p := range validPairs {
			if _, err := strconv.Atoi(p[0]); err != nil {
				return "", nil, fmt.Errorf("example input %q is not an int", p[0])
			}
			if _, err := strconv.Atoi(p[1]); err != nil {
				return "", nil, fmt.Errorf("example output %q is not an int", p[1])
			}
			ins[i], outs[i] = p[0], p[1]
		}
		comp, ok := d.code.SynthesizeExpr(paramName, ins, outs, d.evalCode)
		if !ok {
			return "", nil, fmt.Errorf("no grounded expression fit non-error examples")
		}
		expr, ok := d.code.ToCode(comp)
		if !ok {
			return "", nil, fmt.Errorf("could not render grounded expression")
		}
		if len(errPairs) == 0 {
			body := fmt.Sprintf("return %s, nil", expr)
			return body, nil, nil
		}
		var cases strings.Builder
		for _, p := range validPairs {
			fmt.Fprintf(&cases, "if v, err := fn(%s); err != nil || v != %s { return false }\n\t\t", p[0], p[1])
		}
		for _, p := range errPairs {
			if _, err := strconv.Atoi(p[0]); err != nil {
				return "", nil, fmt.Errorf("error example input %q is not an int", p[0])
			}
			fmt.Fprintf(&cases, "if _, err := fn(%s); err == nil { return false }\n\t\t", p[0])
		}
		guards := []string{
			paramName + " <= 0",
			paramName + " < 0",
			paramName + " == 0",
			paramName + " < 1",
			paramName + " > 0",
		}
		var cands []string
		for _, g := range guards {
			cands = append(cands, fmt.Sprintf("if %s {\n\treturn 0, errors.New(\"invalid input\")\n}\nreturn %s, nil", g, expr))
		}
		if body, ok := d.evalFirstBodyCandidate("", paramName, "int", "(int, error)", cands, cases.String()); ok {
			return body, bodyImports(body), nil
		}
		return "", nil, fmt.Errorf("no grounded (int, error) guard fit the provided examples")

	case paramType == "string" && retType == "string":
		var validCases strings.Builder
		for _, p := range validPairs {
			fmt.Fprintf(&validCases, "if fn(%q) != %q { return false }\n\t\t", p[0], p[1])
		}
		okBody, ok := d.evalFirstBodyCandidate("", paramName, "string", "string", stringTransformCandidates(paramName, validPairs), validCases.String())
		if !ok {
			return "", nil, fmt.Errorf("no grounded string expression fit non-error examples")
		}
		okExpr := strings.TrimPrefix(okBody, "return ")
		if len(errPairs) == 0 {
			body := fmt.Sprintf("return %s, nil", okExpr)
			return body, bodyImports(body), nil
		}
		var cases strings.Builder
		for _, p := range validPairs {
			fmt.Fprintf(&cases, "if v, err := fn(%q); err != nil || v != %q { return false }\n\t\t", p[0], p[1])
		}
		for _, p := range errPairs {
			fmt.Fprintf(&cases, "if _, err := fn(%q); err == nil { return false }\n\t\t", p[0])
		}
		guards := []string{
			fmt.Sprintf("len(%s) == 0", paramName),
			fmt.Sprintf("strings.TrimSpace(%s) == \"\"", paramName),
			fmt.Sprintf("strings.Contains(%s, \" \")", paramName),
		}
		var cands []string
		for _, g := range guards {
			cands = append(cands, fmt.Sprintf("if %s {\n\treturn \"\", errors.New(\"invalid input\")\n}\nreturn %s, nil", g, okExpr))
		}
		if body, ok := d.evalFirstBodyCandidate("", paramName, "string", "(string, error)", cands, cases.String()); ok {
			return body, bodyImports(body), nil
		}
		return "", nil, fmt.Errorf("no grounded (string, error) guard fit the provided examples")

	default:
		return "", nil, fmt.Errorf("unsupported (%s, %s, error) signature for synthesis", paramType, retType)
	}
}

func (d *Daemon) synthesizeStructFuncBody(paramName, paramType, structName string, fields []code.StructField, retType, examplesSpec string) (string, []string, error) {
	items := strings.Split(examplesSpec, ";")
	var pairs [][2]string
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		lhs, rhs, ok := strings.Cut(item, "=")
		if !ok {
			return "", nil, fmt.Errorf("invalid struct example %q (expected Type{...}=out)", item)
		}
		lhs = strings.TrimSpace(lhs)
		if strings.HasPrefix(lhs, "{") {
			lhs = structName + lhs
		}
		if strings.HasPrefix(paramType, "*") && !strings.HasPrefix(lhs, "&") {
			lhs = "&" + lhs
		}
		pairs = append(pairs, [2]string{lhs, unquoteExampleToken(rhs)})
	}
	if len(pairs) < 2 {
		return "", nil, fmt.Errorf("need at least 2 semicolon-separated struct examples")
	}

	var typeDecl strings.Builder
	fmt.Fprintf(&typeDecl, "type %s struct {\n", structName)
	for _, f := range fields {
		fmt.Fprintf(&typeDecl, "\t%s %s\n", f.Name, f.Type)
	}
	typeDecl.WriteString("}")

	switch retType {
	case "bool":
		var cases strings.Builder
		for _, p := range pairs {
			b, err := strconv.ParseBool(strings.TrimSpace(p[1]))
			if err != nil {
				return "", nil, fmt.Errorf("example output %q is not a bool", p[1])
			}
			fmt.Fprintf(&cases, "if fn(%s) != %t { return false }\n\t\t", p[0], b)
		}
		var fieldAtoms [][]string
		for _, f := range fields {
			acc := paramName + "." + f.Name
			var atoms []string
			switch f.Type {
			case "bool":
				atoms = append(atoms, acc, "!"+acc)
			case "int":
				for _, k := range []int{0, 1, 10, 18, 21, 100} {
					atoms = append(atoms,
						fmt.Sprintf("%s >= %d", acc, k),
						fmt.Sprintf("%s > %d", acc, k),
						fmt.Sprintf("%s <= %d", acc, k),
						fmt.Sprintf("%s < %d", acc, k),
						fmt.Sprintf("%s == %d", acc, k),
					)
				}
			case "string":
				atoms = append(atoms,
					fmt.Sprintf("%s != \"\"", acc),
					fmt.Sprintf("%s == \"\"", acc),
					fmt.Sprintf("strings.TrimSpace(%s) != \"\"", acc),
					fmt.Sprintf("strings.TrimSpace(%s) == \"\"", acc),
				)
			}
			if len(atoms) > 0 {
				fieldAtoms = append(fieldAtoms, atoms)
			}
		}
		var cands []string
		for _, atoms := range fieldAtoms {
			for _, a := range atoms {
				cands = append(cands, "return "+a)
			}
		}
		for fi := 0; fi < len(fieldAtoms); fi++ {
			for fj := fi + 1; fj < len(fieldAtoms); fj++ {
				for _, fa := range fieldAtoms[fi] {
					for _, fb := range fieldAtoms[fj] {
						cands = append(cands,
							fmt.Sprintf("return %s && %s", fa, fb),
							fmt.Sprintf("return %s || %s", fa, fb),
						)
					}
				}
			}
		}
		if body, ok := d.evalFirstBodyCandidate(typeDecl.String(), paramName, paramType, "bool", cands, cases.String()); ok {
			return body, bodyImports(body), nil
		}
		return "", nil, fmt.Errorf("no grounded %s->bool predicate fit the provided examples", paramType)

	case "int":
		var cases strings.Builder
		for _, p := range pairs {
			n, err := strconv.Atoi(strings.TrimSpace(p[1]))
			if err != nil {
				return "", nil, fmt.Errorf("example output %q is not an int", p[1])
			}
			fmt.Fprintf(&cases, "if fn(%s) != %d { return false }\n\t\t", p[0], n)
		}
		var intFields, strFields []string
		for _, f := range fields {
			if f.Type == "int" {
				intFields = append(intFields, paramName+"."+f.Name)
			} else if f.Type == "string" {
				strFields = append(strFields, paramName+"."+f.Name)
			}
		}
		var cands []string
		for _, a := range intFields {
			cands = append(cands, "return "+a, fmt.Sprintf("return %s * 2", a), fmt.Sprintf("return %s + 1", a))
		}
		for i := 0; i < len(intFields); i++ {
			for j := i + 1; j < len(intFields); j++ {
				cands = append(cands,
					fmt.Sprintf("return %s + %s", intFields[i], intFields[j]),
					fmt.Sprintf("return %s - %s", intFields[i], intFields[j]),
					fmt.Sprintf("return %s * %s", intFields[i], intFields[j]),
				)
			}
		}
		for _, s := range strFields {
			cands = append(cands, fmt.Sprintf("return len(%s)", s))
		}
		if body, ok := d.evalFirstBodyCandidate(typeDecl.String(), paramName, paramType, "int", cands, cases.String()); ok {
			return body, bodyImports(body), nil
		}
		return "", nil, fmt.Errorf("no grounded %s->int expression fit the provided examples", paramType)

	case "string":
		var cases strings.Builder
		for _, p := range pairs {
			fmt.Fprintf(&cases, "if fn(%s) != %q { return false }\n\t\t", p[0], p[1])
		}
		var strFields []string
		for _, f := range fields {
			if f.Type == "string" {
				strFields = append(strFields, paramName+"."+f.Name)
			}
		}
		var cands []string
		for _, s := range strFields {
			cands = append(cands,
				"return "+s,
				fmt.Sprintf("return strings.TrimSpace(%s)", s),
				fmt.Sprintf("return strings.ToLower(%s)", s),
				fmt.Sprintf("return strings.ToUpper(%s)", s),
			)
		}
		for i := 0; i < len(strFields); i++ {
			for j := i + 1; j < len(strFields); j++ {
				cands = append(cands,
					fmt.Sprintf("return %s + \" \" + %s", strFields[i], strFields[j]),
					fmt.Sprintf("return %s + \":\" + %s", strFields[i], strFields[j]),
				)
			}
		}
		if body, ok := d.evalFirstBodyCandidate(typeDecl.String(), paramName, paramType, "string", cands, cases.String()); ok {
			return body, bodyImports(body), nil
		}
		return "", nil, fmt.Errorf("no grounded %s->string expression fit the provided examples", paramType)

	default:
		return "", nil, fmt.Errorf("unsupported return type %s for struct synthesis", retType)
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

	case "diagnose":
		pkgRel := strings.TrimSpace(req.Query)
		if pkgRel == "" {
			pkgRel = "."
		}
		diag, err := d.DiagnosePackageTests(pkgRel)
		if err != nil {
			return wire.Response{Error: err.Error()}
		}
		return wire.Response{OK: true, Say: formatCodeDiagnosis(diag)}

	default:
		return wire.Response{Error: fmt.Sprintf("unknown code subcommand %q (expected list, index, inspect, callers, diagnose, or patch)", req.Arg)}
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
		synthBody, neededImports, serr := d.SynthesizeFuncBodyWithImports(string(raw), funcName, receiver, examplesSpec)
		if serr != nil {
			return wire.Response{OK: true, Say: "code patch synth: " + serr.Error()}
		}
		apply = func(src string) (string, error) {
			updated, err := code.ReplaceFuncBody(src, funcName, receiver, synthBody)
			if err != nil {
				return "", err
			}
			if len(neededImports) > 0 {
				updated, err = code.EnsureImports(updated, neededImports...)
				if err != nil {
					return "", err
				}
			}
			return updated, nil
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

	case low == "diagnose" || low == "diagnose tests" || low == "diagnose tests in" ||
		strings.HasPrefix(low, "diagnose tests in ") || strings.HasPrefix(low, "diagnose "):
		rawClean := strings.TrimSpace(strings.TrimRight(trimmed, " ?!"))
		rawLow := strings.ToLower(rawClean)
		pkg := "."
		switch {
		case strings.HasPrefix(rawLow, "diagnose tests in "):
			pkg = strings.TrimSpace(rawClean[len("diagnose tests in "):])
		case rawLow == "diagnose" || rawLow == "diagnose tests" || rawLow == "diagnose tests in":
			pkg = "."
		case strings.HasPrefix(rawLow, "diagnose "):
			pkg = strings.TrimSpace(rawClean[len("diagnose "):])
		}
		if pkg == "" {
			pkg = "."
		}
		diag, err := d.DiagnosePackageTests(pkg)
		if err != nil {
			return fmt.Sprintf("I could not diagnose tests in %s: %s", pkg, err.Error()), true
		}
		return formatCodeDiagnosis(diag), true
	}
	return "", false
}

// TestFailure records a single failing Go test case and any indexed functions
// implicated by its output or package.
type TestFailure struct {
	Package  string   `json:"package"`
	Test     string   `json:"test"`
	File     string   `json:"file,omitempty"`
	Line     int      `json:"line,omitempty"`
	Summary  string   `json:"summary"`
	Suspects []string `json:"suspects,omitempty"`
}

// CodeDiagnosis summarizes failing tests in a Go package and maps them onto
// indexed AST functions for targeted repair.
type CodeDiagnosis struct {
	Package  string        `json:"package"`
	Passed   bool          `json:"passed"`
	Failures []TestFailure `json:"failures,omitempty"`
}

type goTestJSONEvent struct {
	Action  string `json:"Action"`
	Package string `json:"Package"`
	Test    string `json:"Test"`
	Output  string `json:"Output"`
}

// DiagnosePackageTests runs `go test -json` on pkgRel inside SourcePath, indexes
// package functions into the durable AST graph if needed, and maps failing test
// output and source references onto likely suspect functions.
func (d *Daemon) DiagnosePackageTests(pkgRel string) (CodeDiagnosis, error) {
	if !d.cfg.RuntimeEnabled || d.cfg.SourcePath == "" {
		return CodeDiagnosis{}, fmt.Errorf("diagnose needs runtime_enabled and source_path")
	}
	root := filepath.Clean(d.cfg.SourcePath)
	cleanRel := filepath.Clean(strings.TrimSpace(pkgRel))
	if cleanRel == "" {
		cleanRel = "."
	}
	var target string
	var dirToIndex string
	switch cleanRel {
	case ".":
		target = "."
		dirToIndex = root
	case "...":
		target = "./..."
		dirToIndex = root
	default:
		trimmed := strings.TrimSuffix(cleanRel, "/...")
		full := filepath.Join(root, trimmed)
		if full != root && !strings.HasPrefix(full, root+string(filepath.Separator)) {
			return CodeDiagnosis{}, fmt.Errorf("package path %q must stay inside source_path", pkgRel)
		}
		dirToIndex = full
		if strings.HasSuffix(cleanRel, "/...") {
			target = "./" + filepath.ToSlash(trimmed) + "/..."
		} else {
			target = "./" + filepath.ToSlash(trimmed)
		}
	}

	if st, err := os.Stat(dirToIndex); err == nil && st.IsDir() {
		_, _ = d.IndexGoPackage(dirToIndex)
	}
	indexed := d.ListIndexedGoFuncs("")

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "test", "-json", target)
	cmd.Dir = root
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	runErr := cmd.Run()

	outputs := map[string][]string{}
	var failedOrder []string
	failedSeen := map[string]bool{}
	var pkgFailures []TestFailure

	for _, line := range strings.Split(outBuf.String(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] != '{' {
			continue
		}
		var ev goTestJSONEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		key := ev.Package + "#" + ev.Test
		if ev.Output != "" {
			trimmedOut := strings.TrimRight(ev.Output, "\r\n")
			outputs[key] = append(outputs[key], trimmedOut)
		}
		if (ev.Action == "fail" || ev.Action == "build-fail") && ev.Test != "" {
			if !failedSeen[key] {
				failedSeen[key] = true
				failedOrder = append(failedOrder, key)
			}
		} else if (ev.Action == "fail" || ev.Action == "build-fail") && ev.Test == "" {
			lines := outputs[key]
			if len(lines) > 0 && !failedSeen[ev.Package+"#BUILD"] {
				failedSeen[ev.Package+"#BUILD"] = true
				pkgFailures = append(pkgFailures, TestFailure{
					Package: ev.Package,
					Test:    "(build)",
					Summary: strings.Join(lines, " | "),
				})
			}
		}
	}

	diag := CodeDiagnosis{Package: target, Passed: runErr == nil && len(failedOrder) == 0 && len(pkgFailures) == 0}
	if diag.Passed {
		return diag, nil
	}

	for _, key := range failedOrder {
		pkg, testName, _ := strings.Cut(key, "#")
		lines := outputs[key]
		fileRef, lineNum, summary := summarizeTestFailureLines(lines)
		suspects := rankSuspectFuncs(indexed, testName, strings.Join(lines, "\n"), pkg)
		diag.Failures = append(diag.Failures, TestFailure{
			Package:  pkg,
			Test:     testName,
			File:     fileRef,
			Line:     lineNum,
			Summary:  summary,
			Suspects: suspects,
		})
	}
	if len(diag.Failures) == 0 {
		if len(pkgFailures) > 0 {
			diag.Failures = pkgFailures
		} else if msg := strings.TrimSpace(errBuf.String()); msg != "" {
			diag.Failures = []TestFailure{{Package: target, Test: "(go test)", Summary: msg}}
		}
	}
	return diag, nil
}

func summarizeTestFailureLines(lines []string) (fileRef string, lineNum int, summary string) {
	var best string
	for _, raw := range lines {
		s := strings.TrimSpace(raw)
		if s == "" || strings.HasPrefix(s, "=== RUN") || strings.HasPrefix(s, "--- FAIL") {
			continue
		}
		if idx := strings.Index(s, ".go:"); idx > 0 && fileRef == "" {
			rest := s[idx+4:]
			if colon := strings.IndexByte(rest, ':'); colon > 0 {
				if ln, err := strconv.Atoi(rest[:colon]); err == nil {
					fileRef = s[:idx+3]
					lineNum = ln
					best = strings.TrimSpace(rest[colon+1:])
					continue
				}
			}
		}
		if best == "" {
			best = s
		}
	}
	if best == "" && len(lines) > 0 {
		best = strings.TrimSpace(lines[len(lines)-1])
	}
	return fileRef, lineNum, best
}

func rankSuspectFuncs(indexed []IndexedGoFunc, testName, outText, pkg string) []string {
	testBare := strings.TrimPrefix(testName, "Test")
	pkgLeaf := pkg
	if slash := strings.LastIndexByte(pkg, '/'); slash >= 0 {
		pkgLeaf = pkg[slash+1:]
	}
	type ranked struct {
		name  string
		score int
	}
	var cands []ranked
	for _, fn := range indexed {
		bare := fn.FullName
		if dot := strings.LastIndexByte(bare, '.'); dot >= 0 {
			bare = bare[dot+1:]
		}
		if bare == "main" || bare == "init" {
			continue
		}
		sc := 0
		if strings.Contains(outText, fn.FullName) || strings.Contains(outText, bare+"(") {
			sc += 4
		} else if strings.Contains(outText, bare) {
			sc += 2
		}
		if testBare != "" && (strings.Contains(testBare, bare) || strings.Contains(bare, testBare)) {
			sc += 3
		}
		if sc == 0 && (pkgLeaf == "" || fn.Package == pkgLeaf || fn.Package == "main") {
			sc = 1
		}
		if sc > 0 {
			cands = append(cands, ranked{name: fn.Package + "." + fn.FullName, score: sc})
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		return cands[i].name < cands[j].name
	})
	var out []string
	for i, c := range cands {
		if i >= 5 {
			break
		}
		out = append(out, c.name)
	}
	return out
}

func formatCodeDiagnosis(diag CodeDiagnosis) string {
	if diag.Passed {
		return fmt.Sprintf("All Go tests in %s passed.", diag.Package)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Found %d failing test(s) in %s:", len(diag.Failures), diag.Package)
	for _, f := range diag.Failures {
		fmt.Fprintf(&sb, " %s", f.Test)
		if f.File != "" && f.Line > 0 {
			fmt.Fprintf(&sb, " (%s:%d)", f.File, f.Line)
		}
		if f.Summary != "" {
			fmt.Fprintf(&sb, ": %s", f.Summary)
		}
		if len(f.Suspects) > 0 {
			fmt.Fprintf(&sb, " [suspects: %s]", strings.Join(f.Suspects, ", "))
		}
		sb.WriteString(";")
	}
	return strings.TrimSuffix(sb.String(), ";") + "."
}
