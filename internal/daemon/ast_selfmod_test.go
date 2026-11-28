package daemon

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golem/internal/code"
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
