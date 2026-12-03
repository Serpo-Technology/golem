package code

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

// Go AST comprehension and AST-located logic patching.
//
// Moves GOLEM beyond flat top-level declarations and scalar constant retuning:
// parses real Go source files and packages via go/parser and go/types into
// inspectable function summaries (signatures, callees, branches, loops,
// ordered control-flow nodes) and provides syntax-verified AST logic splicers
// (guard clause insertion, return expression rewriting, function body
// replacement) so proposed patches never edit source blind.

// CFNode is one control-flow or effectful step inside a Go function body.
type CFNode struct {
	Kind   string // branch, loop, call, return, defer
	Detail string
	Line   int
}

// FunctionSummary is a structured Go AST + go/types reading of one function or
// method declaration.
type FunctionSummary struct {
	File        string
	Package     string
	Receiver    string
	Name        string
	Signature   string
	Params      []string
	Results     []string
	Calls       []string
	Branches    int
	Loops       int
	Returns     int
	ControlFlow []CFNode
	StartLine   int
	EndLine     int
	TypeChecked bool
}

// FullName returns "<Receiver>.<Name>" for methods or "<Name>" for functions.
func (f FunctionSummary) FullName() string {
	if f.Receiver != "" {
		return f.Receiver + "." + f.Name
	}
	return f.Name
}

// ParseGoAST parses one Go source file with go/parser and runs go/types
// checking (gracefully tolerating missing external package imports) to extract
// structured FunctionSummary records.
func ParseGoAST(filename, src string) ([]FunctionSummary, error) {
	if filename == "" {
		filename = "source.go"
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs:  make(map[*ast.Ident]types.Object),
		Uses:  make(map[*ast.Ident]types.Object),
	}
	conf := types.Config{
		Importer: importer.Default(),
		Error:    func(error) {},
	}
	_, typeErr := conf.Check(file.Name.Name, fset, []*ast.File{file}, info)
	return extractFileFunctions(fset, filename, file, info, typeErr == nil), nil
}

// ParsePackageAST parses all non-test Go files in dir and type-checks them
// together via go/types, returning sorted FunctionSummary records across the
// package.
func ParsePackageAST(dir string) ([]FunctionSummary, error) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, dir, func(fi fs.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	var out []FunctionSummary
	pkgNames := make([]string, 0, len(pkgs))
	for name := range pkgs {
		pkgNames = append(pkgNames, name)
	}
	sort.Strings(pkgNames)

	for _, pkgName := range pkgNames {
		pkg := pkgs[pkgName]
		fileNames := make([]string, 0, len(pkg.Files))
		for fn := range pkg.Files {
			fileNames = append(fileNames, fn)
		}
		sort.Strings(fileNames)
		astFiles := make([]*ast.File, 0, len(fileNames))
		for _, fn := range fileNames {
			astFiles = append(astFiles, pkg.Files[fn])
		}
		info := &types.Info{
			Types: make(map[ast.Expr]types.TypeAndValue),
			Defs:  make(map[*ast.Ident]types.Object),
			Uses:  make(map[*ast.Ident]types.Object),
		}
		conf := types.Config{
			Importer: importer.Default(),
			Error:    func(error) {},
		}
		_, typeErr := conf.Check(pkgName, fset, astFiles, info)
		for _, fn := range fileNames {
			rel := filepath.Base(fn)
			out = append(out, extractFileFunctions(fset, rel, pkg.Files[fn], info, typeErr == nil)...)
		}
	}
	return out, nil
}

func extractFileFunctions(fset *token.FileSet, filename string, file *ast.File, info *types.Info, typeOK bool) []FunctionSummary {
	var out []FunctionSummary
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		sum := FunctionSummary{
			File:        filename,
			Package:     file.Name.Name,
			Receiver:    receiverName(fn.Recv),
			Name:        fn.Name.Name,
			Signature:   render(fset, fn.Type),
			Params:      fieldListSummary(fset, fn.Type.Params),
			Results:     fieldListSummary(fset, fn.Type.Results),
			StartLine:   fset.Position(fn.Pos()).Line,
			EndLine:     fset.Position(fn.End()).Line,
			TypeChecked: typeOK,
		}
		if fn.Body != nil {
			callSeen := map[string]bool{}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch node := n.(type) {
				case *ast.IfStmt:
					sum.Branches++
					sum.ControlFlow = append(sum.ControlFlow, CFNode{
						Kind:   "branch",
						Detail: "if " + clipExpr(render(fset, node.Cond)),
						Line:   fset.Position(node.Pos()).Line,
					})
				case *ast.SwitchStmt:
					sum.Branches++
					detail := "switch"
					if node.Tag != nil {
						detail += " " + clipExpr(render(fset, node.Tag))
					}
					sum.ControlFlow = append(sum.ControlFlow, CFNode{
						Kind:   "branch",
						Detail: detail,
						Line:   fset.Position(node.Pos()).Line,
					})
				case *ast.TypeSwitchStmt:
					sum.Branches++
					sum.ControlFlow = append(sum.ControlFlow, CFNode{
						Kind:   "branch",
						Detail: "type-switch",
						Line:   fset.Position(node.Pos()).Line,
					})
				case *ast.ForStmt:
					sum.Loops++
					sum.ControlFlow = append(sum.ControlFlow, CFNode{
						Kind:   "loop",
						Detail: "for " + clipExpr(render(fset, node.Cond)),
						Line:   fset.Position(node.Pos()).Line,
					})
				case *ast.RangeStmt:
					sum.Loops++
					sum.ControlFlow = append(sum.ControlFlow, CFNode{
						Kind:   "loop",
						Detail: "range " + clipExpr(render(fset, node.X)),
						Line:   fset.Position(node.Pos()).Line,
					})
				case *ast.ReturnStmt:
					sum.Returns++
					sum.ControlFlow = append(sum.ControlFlow, CFNode{
						Kind:   "return",
						Detail: clipExpr(render(fset, node)),
						Line:   fset.Position(node.Pos()).Line,
					})
				case *ast.DeferStmt:
					sum.ControlFlow = append(sum.ControlFlow, CFNode{
						Kind:   "defer",
						Detail: clipExpr(render(fset, node.Call)),
						Line:   fset.Position(node.Pos()).Line,
					})
				case *ast.CallExpr:
					callee := calleeName(fset, node.Fun, info)
					if callee != "" {
						if !callSeen[callee] {
							callSeen[callee] = true
							sum.Calls = append(sum.Calls, callee)
						}
						sum.ControlFlow = append(sum.ControlFlow, CFNode{
							Kind:   "call",
							Detail: callee,
							Line:   fset.Position(node.Pos()).Line,
						})
					}
				}
				return true
			})
			sort.Strings(sum.Calls)
		}
		out = append(out, sum)
	}
	return out
}

func receiverName(fl *ast.FieldList) string {
	if fl == nil || len(fl.List) == 0 {
		return ""
	}
	return baseTypeName(fl.List[0].Type)
}

func baseTypeName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.StarExpr:
		return baseTypeName(e.X)
	case *ast.Ident:
		return e.Name
	case *ast.IndexExpr:
		return baseTypeName(e.X)
	case *ast.IndexListExpr:
		return baseTypeName(e.X)
	default:
		return ""
	}
}

func fieldListSummary(fset *token.FileSet, fl *ast.FieldList) []string {
	if fl == nil {
		return nil
	}
	var out []string
	for _, f := range fl.List {
		ty := render(fset, f.Type)
		if len(f.Names) == 0 {
			out = append(out, ty)
			continue
		}
		for _, n := range f.Names {
			out = append(out, n.Name+" "+ty)
		}
	}
	return out
}

func calleeName(fset *token.FileSet, fun ast.Expr, info *types.Info) string {
	if info != nil {
		switch e := fun.(type) {
		case *ast.Ident:
			if obj := info.Uses[e]; obj != nil && obj.Pkg() != nil {
				return obj.Pkg().Name() + "." + obj.Name()
			}
		case *ast.SelectorExpr:
			if obj := info.Uses[e.Sel]; obj != nil && obj.Pkg() != nil {
				return obj.Pkg().Name() + "." + obj.Name()
			}
		}
	}
	return strings.TrimSpace(render(fset, fun))
}

func clipExpr(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 80 {
		return s[:80]
	}
	return s
}

func findFuncDecl(fset *token.FileSet, file *ast.File, funcName, receiver string) (*ast.FuncDecl, error) {
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != funcName {
			continue
		}
		if receiver != "" && receiverName(fn.Recv) != receiver {
			continue
		}
		if receiver == "" && fn.Recv != nil {
			continue
		}
		if fn.Body == nil {
			return nil, fmt.Errorf("function %s has no body", funcName)
		}
		return fn, nil
	}
	if receiver != "" {
		return nil, fmt.Errorf("method (%s).%s not found in source", receiver, funcName)
	}
	return nil, fmt.Errorf("function %s not found in source", funcName)
}

func formatAndVerifyGo(src string) (string, error) {
	if _, err := parser.ParseFile(token.NewFileSet(), "patched.go", src, parser.ParseComments); err != nil {
		return "", fmt.Errorf("patched source would not parse: %w", err)
	}
	formatted, err := format.Source([]byte(src))
	if err != nil {
		return "", fmt.Errorf("patched source would not format: %w", err)
	}
	return string(formatted), nil
}

// ReplaceFuncBody locates the named Go function (or method when receiver != "")
// in src, replaces its block body with newBody (the statements inside { ... }),
// formats the result with go/format, and verifies it parses cleanly.
func ReplaceFuncBody(src, funcName, receiver, newBody string) (string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "source.go", src, parser.ParseComments)
	if err != nil {
		return "", err
	}
	fn, err := findFuncDecl(fset, file, funcName, receiver)
	if err != nil {
		return "", err
	}
	lo := fset.Position(fn.Body.Lbrace).Offset
	hi := fset.Position(fn.Body.Rbrace).Offset + 1
	body := strings.TrimSpace(newBody)
	var b bytes.Buffer
	b.WriteString(src[:lo])
	b.WriteString("{\n")
	if body != "" {
		b.WriteString(body)
		b.WriteString("\n")
	}
	b.WriteString("}")
	b.WriteString(src[hi:])
	return formatAndVerifyGo(b.String())
}

// InsertGuardClause splices an early guard ("if <condExpr> { <returnStmt> }")
// right after the opening brace of the named function or method, formats the
// result, and verifies it parses cleanly.
func InsertGuardClause(src, funcName, receiver, condExpr, returnStmt string) (string, error) {
	if strings.TrimSpace(condExpr) == "" || strings.TrimSpace(returnStmt) == "" {
		return "", fmt.Errorf("guard clause needs both condition and return statement")
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "source.go", src, parser.ParseComments)
	if err != nil {
		return "", err
	}
	fn, err := findFuncDecl(fset, file, funcName, receiver)
	if err != nil {
		return "", err
	}
	insertAt := fset.Position(fn.Body.Lbrace).Offset + 1
	guard := fmt.Sprintf("\n\tif %s {\n\t\t%s\n\t}\n", strings.TrimSpace(condExpr), strings.TrimSpace(returnStmt))
	patched := src[:insertAt] + guard + src[insertAt:]
	return formatAndVerifyGo(patched)
}

// ReplaceReturnExpr locates a return statement inside the named function whose
// formatted text matches oldReturn (e.g. "return a + b") and replaces it with
// newReturn (e.g. "return a * b"), formatting and verifying the result.
func ReplaceReturnExpr(src, funcName, receiver, oldReturn, newReturn string) (string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "source.go", src, parser.ParseComments)
	if err != nil {
		return "", err
	}
	fn, err := findFuncDecl(fset, file, funcName, receiver)
	if err != nil {
		return "", err
	}
	want := strings.TrimSpace(oldReturn)
	lo, hi := -1, -1
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if lo >= 0 {
			return false
		}
		ret, ok := n.(*ast.ReturnStmt)
		if !ok {
			return true
		}
		if strings.TrimSpace(render(fset, ret)) == want {
			lo = fset.Position(ret.Pos()).Offset
			hi = fset.Position(ret.End()).Offset
			return false
		}
		return true
	})
	if lo < 0 {
		return "", fmt.Errorf("return statement %q not found in %s", want, funcName)
	}
	patched := src[:lo] + strings.TrimSpace(newReturn) + src[hi:]
	return formatAndVerifyGo(patched)
}

// RenderComputationBody renders a synthesized Computation into clean Go body
// statements suitable for ReplaceFuncBody. Conditionals emit explicit if/return
// blocks rather than inline function literals.
func RenderComputationBody(e *Engine, c Computation) (string, bool) {
	if c.Cond != nil {
		left, ok1 := e.ToCode(c.Cond.Left)
		right, ok2 := e.ToCode(c.Cond.Right)
		thenCode, ok3 := e.ToCode(c.Cond.Then)
		elseCode, ok4 := e.ToCode(c.Cond.Else)
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return "", false
		}
		return fmt.Sprintf("if %s %s %s {\n\treturn %s\n}\nreturn %s",
			left, c.Cond.Cmp, right, thenCode, elseCode), true
	}
	expr, ok := e.ToCode(c)
	if !ok {
		return "", false
	}
	return "return " + expr, true
}

// StructField describes one field of a Go struct definition.
type StructField struct {
	Name string
	Type string
}

// ParseStructsAST extracts struct type definitions and their ordered fields
// from a Go source file.
func ParseStructsAST(src string) (map[string][]StructField, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "source.go", src, 0)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]StructField)
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok || st.Fields == nil {
				continue
			}
			var fields []StructField
			for _, f := range st.Fields.List {
				typ := render(fset, f.Type)
				if len(f.Names) == 0 {
					fields = append(fields, StructField{Name: typ, Type: typ})
					continue
				}
				for _, ident := range f.Names {
					fields = append(fields, StructField{Name: ident.Name, Type: typ})
				}
			}
			out[ts.Name.Name] = fields
		}
	}
	return out, nil
}

// ParseReceiverIdent returns the receiver identifier of funcName if it is a
// method with an explicit receiver parameter name.
func ParseReceiverIdent(src, funcName, receiver string) string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "source.go", src, 0)
	if err != nil {
		return ""
	}
	wantRecv := strings.TrimPrefix(strings.TrimSpace(receiver), "*")
	for _, decl := range file.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Name.Name != funcName || fd.Recv == nil || len(fd.Recv.List) == 0 {
			continue
		}
		recvField := fd.Recv.List[0]
		gotRecv := strings.TrimPrefix(render(fset, recvField.Type), "*")
		if wantRecv != "" && gotRecv != wantRecv {
			continue
		}
		if len(recvField.Names) > 0 {
			return recvField.Names[0].Name
		}
	}
	return ""
}

// EnsureImports adds any missing standard library or package imports to a Go
// source file and returns formatted, verified Go source.
func EnsureImports(src string, pkgs ...string) (string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "source.go", src, parser.ParseComments)
	if err != nil {
		return "", err
	}
	existing := make(map[string]bool, len(file.Imports))
	for _, imp := range file.Imports {
		existing[strings.Trim(imp.Path.Value, "\"")] = true
	}
	var missing []string
	seen := make(map[string]bool, len(pkgs))
	for _, p := range pkgs {
		p = strings.Trim(strings.TrimSpace(p), "\"")
		if p == "" || existing[p] || seen[p] {
			continue
		}
		seen[p] = true
		missing = append(missing, p)
	}
	if len(missing) == 0 {
		return src, nil
	}

	var block strings.Builder
	for _, p := range missing {
		fmt.Fprintf(&block, "\t%q\n", p)
	}

	var updated string
	var importBlock *ast.GenDecl
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if ok && gd.Tok == token.IMPORT && gd.Lparen.IsValid() && gd.Rparen.IsValid() {
			importBlock = gd
			break
		}
	}
	if importBlock != nil {
		off := fset.Position(importBlock.Rparen).Offset
		updated = src[:off] + block.String() + src[off:]
	} else {
		off := fset.Position(file.Name.End()).Offset
		updated = src[:off] + "\n\nimport (\n" + block.String() + ")\n" + src[off:]
	}
	return formatAndVerifyGo(updated)
}
