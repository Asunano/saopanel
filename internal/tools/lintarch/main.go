// Command lintarch enforces the structure rules of 01 §2.4, 05 §M0-6b and the
// modularity budget of 06 §3.
//
// It is a plain go/parser walk (no x/tools dependency) so it runs fast in CI
// and cannot drift with go.mod. Rules, all hard:
//
//  1. internal/modules/<a> must not import internal/modules/<b> (a != b)
//  2. internal/api must not import internal/modules/*  (registry only)
//  3. internal/config must not import internal/api or internal/modules
//  4. internal/core must not import internal/api or internal/modules
//  5. internal/agentcore must not import internal/api or internal/modules
//  6. internal/api must not import internal/agentcore
//  7. internal/modules/<a> must not import internal/api or internal/agentcore
//  8. a file must not exceed 400 lines
//  9. a function must not exceed 60 lines nor nest control blocks deeper than 4
//
// 10. a file must not import both net/http and database/sql
// 11. no bare `go` statement under internal/ outside internal/core/rt
//
// modules/registry.go is the composition root and is exempt from rule 1.
//
// Rules 8-10 apply to every file, tests included, and there is no exemption
// for generated code: a generator that emits an unreadable file is a generator
// to fix, not a file to whitelist.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	modulePath = "saopanel/"
	maxFile    = 400
	maxFunc    = 60
	maxNesting = 4
)

type violation struct {
	file   string
	line   int
	what   string
	reason string
}

func main() {
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "lint-arch: %v\n", err)
		os.Exit(2)
	}
	// Resolve symlinks: WalkDir does not follow a symlinked root, so a checkout
	// reached through a symlink would silently scan zero files.
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "lint-arch: %v\n", err)
		os.Exit(2)
	}

	var vs []violation
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", "bin", "web":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		vs = append(vs, check(rel)...)
		return nil
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "lint-arch: %v\n", err)
		os.Exit(2)
	}

	sort.Slice(vs, func(i, j int) bool {
		if vs[i].file != vs[j].file {
			return vs[i].file < vs[j].file
		}
		return vs[i].line < vs[j].line
	})

	for _, v := range vs {
		fmt.Printf("%s:%d: %s — %s\n", v.file, v.line, v.what, v.reason)
	}
	fmt.Printf("lint-arch: %d violation(s)\n", len(vs))
	if len(vs) > 0 {
		os.Exit(1)
	}
}

func check(rel string) []violation {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, nil, parser.ParseComments)
	if err != nil {
		fmt.Fprintf(os.Stderr, "lint-arch: parse %s: %v\n", rel, err)
		return nil
	}

	out := checkImports(fset, rel, f)
	out = append(out, checkSize(fset, rel, f)...)
	out = append(out, checkFuncs(fset, rel, f)...)
	return append(out, checkGoroutines(fset, rel, f)...)
}

// checkImports applies rules 1-7 and 10.
func checkImports(fset *token.FileSet, rel string, f *ast.File) []violation {
	dir := filepath.ToSlash(filepath.Dir(rel))
	self, isModule := moduleName(dir)

	var out []violation
	hasHTTP, hasSQL := false, false
	for _, spec := range f.Imports {
		imp, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		line := fset.Position(spec.Pos()).Line
		switch imp {
		case "net/http":
			hasHTTP = true
		case "database/sql":
			hasSQL = true
		}
		if !strings.HasPrefix(imp, modulePath) {
			continue
		}
		if reason := violates(dir, self, isModule, strings.TrimPrefix(imp, modulePath)); reason != "" {
			out = append(out, violation{file: rel, line: line, what: fmt.Sprintf("import %q", imp), reason: reason})
		}
	}
	if hasHTTP && hasSQL {
		out = append(out, violation{
			file: rel, line: 1,
			what:   "imports net/http and database/sql",
			reason: "transport and SQL live in different layers (rule 10)",
		})
	}
	return out
}

// checkSize applies rule 8.
func checkSize(fset *token.FileSet, rel string, f *ast.File) []violation {
	lines := fset.Position(f.End()).Line
	if lines <= maxFile {
		return nil
	}
	return []violation{{
		file: rel, line: 1,
		what:   fmt.Sprintf("%d lines", lines),
		reason: fmt.Sprintf("over the %d-line budget; split by handler/service/store/render/types (rule 8)", maxFile),
	}}
}

// checkFuncs applies rule 9 to declared functions and methods. Closures are not
// measured separately: they are part of the function that owns them.
func checkFuncs(fset *token.FileSet, rel string, f *ast.File) []violation {
	var out []violation
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		name := fn.Name.Name
		if fn.Recv != nil && len(fn.Recv.List) > 0 {
			name = typeName(fn.Recv.List[0].Type) + "." + name
		}
		start := fset.Position(fn.Pos()).Line
		lines := fset.Position(fn.End()).Line - start + 1
		if lines > maxFunc {
			out = append(out, violation{
				file: rel, line: start,
				what:   fmt.Sprintf("%s is %d lines", name, lines),
				reason: fmt.Sprintf("over the %d-line limit; extract a helper (rule 9)", maxFunc),
			})
		}
		if d := blockDepth(fn.Body); d > maxNesting {
			out = append(out, violation{
				file: rel, line: start,
				what:   fmt.Sprintf("%s nests %d blocks", name, d),
				reason: fmt.Sprintf("deeper than %d; return early or extract a helper (rule 9)", maxNesting),
			})
		}
	}
	return out
}

// checkGoroutines applies rule 11. Tests are exempt: a test that starts the
// subject under test with `go agent.Run(ctx)` is not production code, and
// wrapping it in rt would hide which line failed to start.
func checkGoroutines(fset *token.FileSet, rel string, f *ast.File) []violation {
	if strings.HasSuffix(rel, "_test.go") || !strings.HasPrefix(rel, "internal/") {
		return nil
	}
	if strings.HasPrefix(rel, "internal/core/rt/") {
		return nil
	}
	var out []violation
	ast.Inspect(f, func(n ast.Node) bool {
		g, ok := n.(*ast.GoStmt)
		if !ok {
			return true
		}
		out = append(out, violation{
			file: rel, line: fset.Position(g.Pos()).Line,
			what:   "bare go statement",
			reason: "use rt.Go or rt.GoTimeout so a panic cannot kill the panel (rule 11)",
		})
		return true
	})
	return out
}

func typeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return typeName(t.X)
	case *ast.Ident:
		return t.Name
	default:
		return "func"
	}
}

// blockDepth is the deepest chain of control blocks inside a function body.
// A plain statement list is 0; `if { for { ... } }` is 2.
func blockDepth(b *ast.BlockStmt) int {
	return stmtListDepth(b.List)
}

func stmtListDepth(list []ast.Stmt) int {
	max := 0
	for _, st := range list {
		if d := stmtDepth(st); d > max {
			max = d
		}
	}
	return max
}

func stmtDepth(st ast.Stmt) int {
	switch s := st.(type) {
	case *ast.IfStmt:
		return 1 + maxInt(stmtListDepth(s.Body.List), elseDepth(s.Else))
	case *ast.ForStmt:
		return 1 + stmtListDepth(s.Body.List)
	case *ast.RangeStmt:
		return 1 + stmtListDepth(s.Body.List)
	case *ast.SwitchStmt:
		return 1 + clauseDepth(s.Body)
	case *ast.TypeSwitchStmt:
		return 1 + clauseDepth(s.Body)
	case *ast.SelectStmt:
		return 1 + clauseDepth(s.Body)
	case *ast.BlockStmt:
		return 1 + stmtListDepth(s.List)
	case *ast.LabeledStmt:
		return stmtDepth(s.Stmt)
	default:
		return 0
	}
}

func elseDepth(st ast.Stmt) int {
	if st == nil {
		return 0
	}
	return stmtDepth(st)
}

func clauseDepth(b *ast.BlockStmt) int {
	max := 0
	for _, st := range b.List {
		clause, ok := st.(*ast.CaseClause)
		if !ok {
			if d := stmtDepth(st); d > max {
				max = d
			}
			continue
		}
		if d := stmtListDepth(clause.Body); d > max {
			max = d
		}
	}
	return max
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// moduleName returns the module id when dir is internal/modules/<id>.
func moduleName(dir string) (string, bool) {
	const prefix = "internal/modules/"
	if !strings.HasPrefix(dir, prefix) {
		return "", false
	}
	rest := strings.TrimPrefix(dir, prefix)
	if rest == "" || rest == dir {
		return "", false
	}
	if strings.Contains(rest, "/") {
		return strings.SplitN(rest, "/", 2)[0], true
	}
	return rest, true
}

func violates(dir, self string, isModule bool, target string) string {
	under := func(prefix string) bool {
		return dir == prefix || strings.HasPrefix(dir, prefix+"/")
	}
	imports := func(prefix string) bool {
		return target == prefix || strings.HasPrefix(target, prefix+"/")
	}

	// Rule 1: modules never import each other.
	if isModule && imports("internal/modules") {
		other, otherIsModule := moduleName(target)
		if otherIsModule && other != self {
			return "modules must not import each other (rule 1)"
		}
	}

	// Rule 2: transport never imports modules.
	if under("internal/api") && imports("internal/modules") {
		return "api must not import internal/modules; go through the registry (rule 2)"
	}

	// Rule 3: config is runtime environment, not a business contract.
	if under("internal/config") && (imports("internal/api") || imports("internal/modules")) {
		return "config must not import api/modules (rule 3)"
	}

	// Rule 4: core sinks, it never reaches up.
	if under("internal/core") && (imports("internal/api") || imports("internal/modules")) {
		return "core must not import api/modules (rule 4)"
	}

	// Rule 5 + 6: api and agentcore only share pkg/protocol.
	if under("internal/agentcore") && (imports("internal/api") || imports("internal/modules")) {
		return "agentcore must not import api/modules; use pkg/protocol (rule 5)"
	}
	if under("internal/api") && imports("internal/agentcore") {
		return "api must not import agentcore; use pkg/protocol (rule 6)"
	}

	// Rule 7: a module never reaches into transport.
	if isModule && (imports("internal/api") || imports("internal/agentcore")) {
		return "modules must not import api/agentcore (rule 7)"
	}

	return ""
}
