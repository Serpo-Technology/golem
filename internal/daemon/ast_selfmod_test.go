package daemon

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golem/internal/code"
	"golem/wire"
)

func TestIndexGoSourceIntoDurableCodeNodesAndSurviveSleep(t *testing.T) {
	d, _ := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf

	src := `package ops

import "fmt"

type Controller struct{}

func (c *Controller) Drain(active int) string {
	if active <= 0 {
		return "idle"
	}
	for i := 0; i < active; i++ {
		_ = fmt.Sprintf("drop-%d", i)
	}
	return "drained"
}
`
	n, err := d.IndexGoSource("controller.go", src)
	if err != nil || n != 1 {
		t.Fatalf("IndexGoSource = (%d, %v), want (1, nil)", n, err)
	}

	// Run 30 nights of consolidated sleep; KindCodeNode subgraphs must survive intact.
	for range 30 {
		d.sleepCycle()
	}

	info, ok := d.InspectGoFunction("Controller.Drain")
	if !ok {
		t.Fatal("expected Controller.Drain to survive 30 nights in KindCodeNode graph")
	}
	if info.Package != "ops" || !strings.Contains(info.Signature, "active int") {
		t.Fatalf("unexpected indexed function metadata: %+v", info)
	}
	foundSprintf := false
	for _, c := range info.Calls {
		if c == "fmt.Sprintf" {
			foundSprintf = true
		}
	}
	if !foundSprintf {
		t.Fatalf("expected fmt.Sprintf in indexed calls, got %v", info.Calls)
	}
	if len(info.ControlFlow) < 4 {
		t.Fatalf("expected branch, loop, call, and return in control flow, got %v", info.ControlFlow)
	}
}

func TestProposeLogicPatchBuildsTestsAndGatesOnFitness(t *testing.T) {
	d, _ := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf
	d.home = t.TempDir()

	// Create a self-contained tiny Go module to verify isolated AST patching,
	// compilation, automated testing, fitness gating, and zero mutation of src.
	srcDir := t.TempDir()
	goMod := "module sampleapp\n\ngo 1.23\n"
	mainGo := `package main

import "fmt"

func ClampPositive(n int) int {
	return n
}

func main() {
	fmt.Println(ClampPositive(3))
}
`
	mainTest := `package main

import "testing"

func TestClampPositive(t *testing.T) {
	if got := ClampPositive(5); got != 5 {
		t.Fatalf("ClampPositive(5) = %d, want 5", got)
	}
}
`
	if err := os.WriteFile(filepath.Join(srcDir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "main.go"), []byte(mainGo), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "main_test.go"), []byte(mainTest), 0o644); err != nil {
		t.Fatal(err)
	}

	d.cfg.RuntimeEnabled = true
	d.cfg.SourcePath = srcDir
	d.cfg.MainPackage = "."

	// 1. Valid AST guard-clause patch + positive fitness -> staged candidate binary.
	goodRes := d.proposeLogicPatch("main.go", "ClampPositive", "", "clamp negative inputs to zero",
		func(src string) (string, error) {
			return code.InsertGuardClause(src, "ClampPositive", "", "n < 0", "return 0")
		},
		func() fitnessVerdict {
			return judgeFitness(
				fitnessSnapshot{goalProgress: 0.5, prediction: 0.6, trust: 0.6},
				fitnessSnapshot{goalProgress: 0.7, prediction: 0.65, trust: 0.65},
			)
		},
	)
	if !goodRes.Accepted || goodRes.Stage != "tested" || goodRes.Candidate == "" {
		t.Fatalf("expected accepted staged candidate, got %+v", goodRes)
	}
	if _, err := os.Stat(goodRes.Candidate); err != nil {
		t.Fatalf("staged candidate binary missing at %s: %v", goodRes.Candidate, err)
	}
	// Original source tree must remain completely untouched.
	afterOrig, _ := os.ReadFile(filepath.Join(srcDir, "main.go"))
	if string(afterOrig) != mainGo {
		t.Fatal("original source tree must never be modified by proposeLogicPatch")
	}

	// 2. Patch that breaks unit tests -> rejected at stage "test".
	badTestRes := d.proposeLogicPatch("main.go", "ClampPositive", "", "broken return",
		func(src string) (string, error) {
			return code.ReplaceReturnExpr(src, "ClampPositive", "", "return n", "return 0")
		},
		func() fitnessVerdict { return fitnessVerdict{improved: true, reason: "unused"} },
	)
	if badTestRes.Accepted || badTestRes.Stage != "test" {
		t.Fatalf("expected test-breaking patch rejected at stage 'test', got %+v", badTestRes)
	}

	// 3. Patch that compiles and passes tests, but fitness rejects -> candidate discarded.
	badFitRes := d.proposeLogicPatch("main.go", "ClampPositive", "", "regressive patch",
		func(src string) (string, error) {
			return code.InsertGuardClause(src, "ClampPositive", "", "n < 0", "return 0")
		},
		func() fitnessVerdict {
			return judgeFitness(
				fitnessSnapshot{goalProgress: 0.8, prediction: 0.8, trust: 0.8},
				fitnessSnapshot{goalProgress: 0.5, prediction: 0.8, trust: 0.8},
			)
		},
	)
	if badFitRes.Accepted || badFitRes.Stage != "fitness" {
		t.Fatalf("expected fitness-failing patch rejected at stage 'fitness', got %+v", badFitRes)
	}

	// 4. Path traversal and missing function refused at stage "read".
	travRes := d.proposeLogicPatch("../outside.go", "ClampPositive", "", "escape",
		func(src string) (string, error) { return src, nil },
		func() fitnessVerdict { return fitnessVerdict{improved: true} },
	)
	if travRes.Accepted || travRes.Stage != "read" {
		t.Fatalf("expected path traversal refused at stage 'read', got %+v", travRes)
	}
	missRes := d.proposeLogicPatch("main.go", "NoSuchFunc", "", "missing",
		func(src string) (string, error) { return src, nil },
		func() fitnessVerdict { return fitnessVerdict{improved: true} },
	)
	if missRes.Accepted || missRes.Stage != "read" {
		t.Fatalf("expected missing function refused at stage 'read', got %+v", missRes)
	}
}

func TestCodeWireAndDialogueQueries(t *testing.T) {
	d, _ := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf

	srcDir := t.TempDir()
	pkgDir := filepath.Join(srcDir, "ops")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := `package ops

import "fmt"

type Controller struct{}

func formatItem(i int) string {
	return fmt.Sprintf("item-%d", i)
}

func (c *Controller) Drain(active int) string {
	if active <= 0 {
		return "idle"
	}
	for i := 0; i < active; i++ {
		_ = formatItem(i)
	}
	return "drained"
}
`
	if err := os.WriteFile(filepath.Join(pkgDir, "controller.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	d.cfg.SourcePath = srcDir

	// A peer cannot index arbitrary source paths.
	d.reqPrincipal = principal{peerSource: "mentor"}
	if resp := d.handleCode(wire.Request{Cmd: "code", Arg: "index", Query: "ops"}); resp.Error == "" {
		t.Fatalf("expected peer code index to be refused, got %+v", resp)
	}

	// Local operator indexes the package into durable KindCodeNode memory.
	d.reqPrincipal = principal{local: true}
	idxResp := d.handleCode(wire.Request{Cmd: "code", Arg: "index", Query: "ops"})
	if !idxResp.OK || !strings.Contains(idxResp.Say, "indexed 2 Go function") {
		t.Fatalf("unexpected code index response: %+v", idxResp)
	}

	// List, inspect, and reverse-caller lookup over wire.
	listResp := d.handleCode(wire.Request{Cmd: "code", Arg: "list", Query: "ops"})
	if !listResp.OK || !strings.Contains(listResp.Say, "ops.Controller.Drain") || !strings.Contains(listResp.Say, "ops.formatItem") {
		t.Fatalf("unexpected code list response: %+v", listResp)
	}
	inspResp := d.handleCode(wire.Request{Cmd: "code", Arg: "inspect", Query: "Controller.Drain"})
	if !inspResp.OK || !strings.Contains(inspResp.Say, "ops.formatItem") {
		t.Fatalf("unexpected code inspect response: %+v", inspResp)
	}
	callerResp := d.handleCode(wire.Request{Cmd: "code", Arg: "callers", Query: "formatItem"})
	if !callerResp.OK || !strings.Contains(callerResp.Say, "ops.Controller.Drain") {
		t.Fatalf("unexpected code callers response: %+v", callerResp)
	}

	// Path traversal on index must be refused.
	if resp := d.handleCode(wire.Request{Cmd: "code", Arg: "index", Query: "../etc"}); resp.Error == "" {
		t.Fatalf("expected path traversal refusal on code index, got %+v", resp)
	}

	// Conversational queries read the durable KindCodeNode graph cleanly.
	if got := say(t, d, "what does Controller.Drain call?").Say; !strings.Contains(got, "ops.formatItem") {
		t.Fatalf("expected callee answer in dialogue, got %q", got)
	}
	if got := say(t, d, "who calls formatItem?").Say; !strings.Contains(got, "ops.Controller.Drain") {
		t.Fatalf("expected caller answer in dialogue, got %q", got)
	}
	if got := say(t, d, "inspect function formatItem").Say; !strings.Contains(got, "fmt.Sprintf") {
		t.Fatalf("expected inspect answer in dialogue, got %q", got)
	}
	if got := say(t, d, "list indexed functions").Say; !strings.Contains(got, "ops.Controller.Drain") {
		t.Fatalf("expected indexed function list in dialogue, got %q", got)
	}
	// Non-code conversational query must not be hijacked by planCodeQuery.
	if ans, ok := d.planCodeQuery("who calls the dog?"); ok {
		t.Fatalf("ordinary question must not match planCodeQuery, got %q", ans)
	}
}

func TestCodePatchSynthesizesAndStagesVerifiedCandidate(t *testing.T) {
	d, _ := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf
	d.home = t.TempDir()

	srcDir := t.TempDir()
	goMod := "module synthapp\n\ngo 1.23\n"
	mainGo := `package main

import "fmt"

func AbsVal(n int) int {
	return n
}

func Total(xs []int) int {
	return 0
}

func Doubled(xs []int) []int {
	return nil
}

func main() {
	fmt.Println(AbsVal(-3), Total([]int{1, 2}), Doubled([]int{2, 3}))
}
`
	mainTest := `package main

import "testing"

func TestAbsVal(t *testing.T) {
	for _, tc := range [][2]int{{-5, 5}, {-1, 1}, {0, 0}, {4, 4}} {
		if got := AbsVal(tc[0]); got != tc[1] {
			t.Fatalf("AbsVal(%d) = %d, want %d", tc[0], got, tc[1])
		}
	}
}
`
	if err := os.WriteFile(filepath.Join(srcDir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "main.go"), []byte(mainGo), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "main_test.go"), []byte(mainTest), 0o644); err != nil {
		t.Fatal(err)
	}
	d.cfg.RuntimeEnabled = true
	d.cfg.SourcePath = srcDir
	d.cfg.MainPackage = "."

	// Verify synthesis across all three Go signatures: conditional int->int,
	// list fold []int->int, and list transform []int->[]int.
	absBody, err := d.SynthesizeFuncBody(mainGo, "AbsVal", "", "-4=4,-1=1,2=2,5=5")
	if err != nil || !strings.Contains(absBody, "if ") {
		t.Fatalf("SynthesizeFuncBody(AbsVal) = (%q, %v)", absBody, err)
	}
	sumBody, err := d.SynthesizeFuncBody(mainGo, "Total", "", "[1,2,3]=6;[4,5]=9")
	if err != nil || !strings.Contains(sumBody, "range xs") {
		t.Fatalf("SynthesizeFuncBody(Total) = (%q, %v)", sumBody, err)
	}
	dblBody, err := d.SynthesizeFuncBody(mainGo, "Doubled", "", "[1,2,3]=[2,4,6];[0,4]=[0,8]")
	if err != nil || !strings.Contains(dblBody, "range xs") {
		t.Fatalf("SynthesizeFuncBody(Doubled) = (%q, %v)", dblBody, err)
	}

	// Patch requires architect signature: unsigned local or peer is refused.
	d.reqPrincipal = principal{local: true}
	if resp := d.handleCode(wire.Request{
		Cmd: "code", Arg: "patch", Command: "synth", Query: "main.go",
		Content: "AbsVal||-4=4,-1=1,2=2,5=5",
	}); resp.Error == "" {
		t.Fatalf("expected unsigned code patch to be refused, got %+v", resp)
	}

	// Architect-signed synthesized patch compiles, passes TestAbsVal in an isolated
	// copy, and stages a candidate binary without touching main.go.
	d.reqPrincipal = principal{architectSigned: true, sigFingerprint: "testarch"}
	resp := d.handleCode(wire.Request{
		Cmd: "code", Arg: "patch", Command: "synth", Query: "main.go",
		Content: "AbsVal||-4=4,-1=1,2=2,5=5",
	})
	if !resp.OK || !strings.Contains(resp.Say, "building and testing a candidate patch") {
		t.Fatalf("expected async build start for synth patch, got %+v", resp)
	}
	select {
	case ev := <-d.execDone:
		delete(d.running, ev.id)
		ev.finish(ev.ran, ev.ok, ev.outcome)
		if !ev.ok {
			t.Fatalf("synthesized AbsVal patch failed isolated build/test: %s", logBuf.String())
		}
	case <-time.After(60 * time.Second):
		t.Fatal("timed out waiting for async synthesized patch build")
	}
	cand := filepath.Join(d.home, "stage", operatorCandidate)
	if _, err := os.Stat(cand); err != nil {
		t.Fatalf("expected staged candidate binary at %s: %v", cand, err)
	}
	afterOrig, _ := os.ReadFile(filepath.Join(srcDir, "main.go"))
	if string(afterOrig) != mainGo {
		t.Fatal("original main.go must remain untouched after handleCode patch")
	}
}

func TestCodeSynthesizeStringErrorAndStructBodies(t *testing.T) {
	d, _ := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf
	d.home = t.TempDir()
	d.cfg.RuntimeEnabled = true

	sampleSrc := `package demo

type User struct {
	Age    int
	Active bool
	Name   string
}

func NormalizeSlug(s string) string {
	return ""
}

func HasAtSign(s string) bool {
	return false
}

func WordCount(s string) int {
	return 0
}

func DoublePositive(n int) (int, error) {
	return 0, nil
}

func CleanTitle(s string) (string, error) {
	return "", nil
}

func CanVote(u User) bool {
	return false
}

func (u User) DisplayName() string {
	return ""
}
`
	body, imports, err := d.SynthesizeFuncBodyWithImports(sampleSrc, "NormalizeSlug", "", `"  Hello  "=hello;" WORLD "=world`)
	if err != nil {
		t.Fatalf("NormalizeSlug synth failed: %v", err)
	}
	if !strings.Contains(body, "strings.ToLower") || !strings.Contains(body, "strings.TrimSpace") || len(imports) == 0 || imports[0] != "strings" {
		t.Fatalf("unexpected NormalizeSlug synth (%q, %v)", body, imports)
	}

	bBody, _, err := d.SynthesizeFuncBodyWithImports(sampleSrc, "HasAtSign", "", `"a@b.com"=true;"plain"=false`)
	if err != nil || !strings.Contains(bBody, "strings.Contains(s, \"@\")") {
		t.Fatalf("HasAtSign synth = (%q, %v), want strings.Contains(@)", bBody, err)
	}

	iBody, _, err := d.SynthesizeFuncBodyWithImports(sampleSrc, "WordCount", "", `"one two"=2;"alpha beta gamma"=3`)
	if err != nil || !strings.Contains(iBody, "strings.Fields(s)") {
		t.Fatalf("WordCount synth = (%q, %v), want strings.Fields(s)", iBody, err)
	}

	errBody, errImps, err := d.SynthesizeFuncBodyWithImports(sampleSrc, "DoublePositive", "", "0=err;-2=err;2=4;3=6")
	if err != nil {
		t.Fatalf("DoublePositive synth failed: %v", err)
	}
	if !strings.Contains(errBody, "errors.New") || !strings.Contains(errBody, "<= 0") || len(errImps) == 0 {
		t.Fatalf("unexpected DoublePositive synth (%q, %v)", errBody, errImps)
	}

	sErrBody, sErrImps, err := d.SynthesizeFuncBodyWithImports(sampleSrc, "CleanTitle", "", `""=err;"  "=err;" go "=GO;"doc"=DOC`)
	if err != nil {
		t.Fatalf("CleanTitle synth failed: %v", err)
	}
	if !strings.Contains(sErrBody, "errors.New") || !strings.Contains(sErrBody, "strings.ToUpper") || len(sErrImps) < 2 {
		t.Fatalf("unexpected CleanTitle synth (%q, %v)", sErrBody, sErrImps)
	}

	stBody, _, err := d.SynthesizeFuncBodyWithImports(sampleSrc, "CanVote", "", `User{Age:20,Active:true}=true;User{Age:20,Active:false}=false;User{Age:15,Active:true}=false`)
	if err != nil {
		t.Fatalf("CanVote struct synth failed: %v", err)
	}
	if !strings.Contains(stBody, "u.Age") || !strings.Contains(stBody, "u.Active") {
		t.Fatalf("expected multi-field struct predicate using Age and Active, got %q", stBody)
	}

	methBody, _, err := d.SynthesizeFuncBodyWithImports(sampleSrc, "DisplayName", "User", `User{Name:" ada "}=ada;User{Name:"bob"}=bob`)
	if err != nil || !strings.Contains(methBody, "strings.TrimSpace(u.Name)") {
		t.Fatalf("DisplayName method synth = (%q, %v), want TrimSpace(u.Name)", methBody, err)
	}

	// EnsureImports injects missing stdlib imports cleanly while keeping valid formatting.
	withImp, err := code.EnsureImports(sampleSrc, "errors", "strings")
	if err != nil {
		t.Fatalf("EnsureImports failed: %v", err)
	}
	if !strings.Contains(withImp, "\"errors\"") || !strings.Contains(withImp, "\"strings\"") {
		t.Fatalf("missing expected imports after EnsureImports:\n%s", withImp)
	}
}

func TestDiagnosePackageTestsAndSynthesizeFix(t *testing.T) {
	d, _ := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf
	d.home = t.TempDir()

	srcDir := t.TempDir()
	goMod := "module diagapp\n\ngo 1.23\n"
	mainGo := `package main

func NormalizeTag(s string) string {
	return s
}

func main() {}
`
	mainTest := `package main

import "testing"

func TestNormalizeTag(t *testing.T) {
	if got := NormalizeTag("  GOLEM "); got != "golem" {
		t.Fatalf("NormalizeTag returned %q, want %q", got, "golem")
	}
	if got := NormalizeTag("TEST"); got != "test" {
		t.Fatalf("NormalizeTag(TEST) returned %q, want %q", got, "test")
	}
}
`
	if err := os.WriteFile(filepath.Join(srcDir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "main.go"), []byte(mainGo), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "main_test.go"), []byte(mainTest), 0o644); err != nil {
		t.Fatal(err)
	}
	d.cfg.RuntimeEnabled = true
	d.cfg.SourcePath = srcDir
	d.cfg.MainPackage = "."

	diag, err := d.DiagnosePackageTests(".")
	if err != nil {
		t.Fatalf("DiagnosePackageTests failed: %v", err)
	}
	if diag.Passed || len(diag.Failures) != 1 {
		t.Fatalf("expected 1 failing test, got %+v", diag)
	}
	f := diag.Failures[0]
	if f.Test != "TestNormalizeTag" || f.File != "main_test.go" || f.Line == 0 {
		t.Fatalf("unexpected failure details: %+v", f)
	}
	foundSuspect := false
	for _, s := range f.Suspects {
		if strings.Contains(s, "NormalizeTag") {
			foundSuspect = true
			break
		}
	}
	if !foundSuspect {
		t.Fatalf("expected NormalizeTag among suspects, got %v", f.Suspects)
	}

	resp := d.handleCode(wire.Request{Cmd: "code", Arg: "diagnose", Query: "."})
	if !resp.OK || !strings.Contains(resp.Say, "TestNormalizeTag") || !strings.Contains(resp.Say, "NormalizeTag") {
		t.Fatalf("unexpected handleCode diagnose response: %+v", resp)
	}
	if nlSay, ok := d.planCodeQuery("diagnose tests in ."); !ok || !strings.Contains(nlSay, "TestNormalizeTag") {
		t.Fatalf("unexpected natural-language diagnose response (%v, %q)", ok, nlSay)
	}

	d.reqPrincipal = principal{architectSigned: true}
	patchResp := d.handleCode(wire.Request{
		Cmd:     "code",
		Arg:     "patch",
		Command: "synth",
		Query:   "main.go",
		Content: `NormalizeTag||"  GOLEM "=golem;"TEST"=test`,
	})
	if !patchResp.OK || !strings.Contains(patchResp.Say, "building and testing a candidate patch") {
		t.Fatalf("expected async build start for NormalizeTag synth patch, got %+v", patchResp)
	}
	select {
	case ev := <-d.execDone:
		delete(d.running, ev.id)
		ev.finish(ev.ran, ev.ok, ev.outcome)
		if !ev.ok {
			t.Fatalf("synthesized NormalizeTag patch failed isolated build/test: %s", logBuf.String())
		}
	case <-time.After(60 * time.Second):
		t.Fatal("timed out waiting for async NormalizeTag patch build")
	}
	if _, err := os.Stat(filepath.Join(d.home, "stage", operatorCandidate)); err != nil {
		t.Fatalf("expected staged candidate binary: %v", err)
	}
}
