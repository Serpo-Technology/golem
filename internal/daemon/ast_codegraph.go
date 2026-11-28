package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golem/internal/code"
	"golem/internal/events"
	"golem/internal/memory"
	"golem/internal/selfbuild"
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
