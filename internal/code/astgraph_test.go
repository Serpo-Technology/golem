package code

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleGoSrc = `package mathutil

import "strings"

type Calc struct{}

func (c *Calc) SafeDiv(a, b int) int {
	if b == 0 {
		return 0
	}
	return a / b
}

func JoinUpper(parts []string) string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.ToUpper(p))
	}
	return strings.Join(out, ",")
}
`

func TestParseGoASTAndPackageWithTypes(t *testing.T) {
	sums, err := ParseGoAST("calc.go", sampleGoSrc)
	if err != nil {
		t.Fatalf("ParseGoAST failed: %v", err)
	}
	if len(sums) != 2 {
		t.Fatalf("expected 2 functions, got %d", len(sums))
	}
	div := sums[0]
	if div.FullName() != "Calc.SafeDiv" || div.Branches != 1 || div.Returns != 2 {
		t.Fatalf("unexpected SafeDiv summary: %+v", div)
	}
	if !div.TypeChecked {
		t.Fatalf("expected stdlib-only source to type-check cleanly: %+v", div)
	}

	join := sums[1]
	if join.FullName() != "JoinUpper" || join.Loops != 1 || join.Returns != 1 {
		t.Fatalf("unexpected JoinUpper summary: %+v", join)
	}
	foundJoin := false
	for _, c := range join.Calls {
		if c == "strings.Join" {
			foundJoin = true
		}
	}
	if !foundJoin {
		t.Fatalf("expected strings.Join in calls, got %v", join.Calls)
	}

	// Package-level directory parsing with go/types.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "calc.go"), []byte(sampleGoSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	pkgSums, err := ParsePackageAST(dir)
	if err != nil || len(pkgSums) != 2 {
		t.Fatalf("ParsePackageAST = (%d, %v), want 2", len(pkgSums), err)
	}
}

func TestASTLogicPatchers(t *testing.T) {
	// 1. InsertGuardClause on method.
	guarded, err := InsertGuardClause(sampleGoSrc, "SafeDiv", "Calc", "a < 0", "return -1")
	if err != nil {
		t.Fatalf("InsertGuardClause failed: %v", err)
	}
	if !strings.Contains(guarded, "if a < 0") || !strings.Contains(guarded, "return -1") {
		t.Fatalf("guard clause missing from patched source:\n%s", guarded)
	}

	// 2. ReplaceReturnExpr on method.
	rewritten, err := ReplaceReturnExpr(sampleGoSrc, "SafeDiv", "Calc", "return a / b", "return (a + b - 1) / b")
	if err != nil {
		t.Fatalf("ReplaceReturnExpr failed: %v", err)
	}
	if !strings.Contains(rewritten, "return (a + b - 1) / b") {
		t.Fatalf("replaced return missing:\n%s", rewritten)
	}

	// 3. ReplaceFuncBody on top-level function.
	replaced, err := ReplaceFuncBody(sampleGoSrc, "JoinUpper", "", `return strings.ToUpper(strings.Join(parts, "-"))`)
	if err != nil {
		t.Fatalf("ReplaceFuncBody failed: %v", err)
	}
	if !strings.Contains(replaced, `strings.Join(parts, "-")`) {
		t.Fatalf("replaced body missing:\n%s", replaced)
	}

	// 4. Invalid syntax is refused before writing.
	if _, err := ReplaceFuncBody(sampleGoSrc, "JoinUpper", "", "return ((( broken"); err == nil {
		t.Fatal("expected syntax error to be refused")
	}
	// 5. Missing function is refused cleanly.
	if _, err := InsertGuardClause(sampleGoSrc, "DoesNotExist", "", "true", "return"); err == nil {
		t.Fatal("expected missing function to be refused")
	}
}
