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
// 12. only the pipeline may write or remove user files
// 13. only the job runner, the journal reader and marked files may start a process
// 14. a root path literal lives in internal/paths and nowhere else (tests exempt)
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
	"path"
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
			// Skip VCS, dependency and build trees. .toolchain is a local Go
			// distribution unpacked in the workspace to run tests here: it is
			// not product source, and its ~15k files (many of them deliberately
			// invalid parser testdata) would bury the real findings.
			switch d.Name() {
			case ".git", "node_modules", "vendor", "bin", "web", ".toolchain":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		fsPath, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		vs = append(vs, check(fsPath)...)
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

// check parses fsPath using the host filesystem path and derives the
// slash-separated rel used by every rule, so exemptions behave the same on
// Windows and Unix.
func check(fsPath string) []violation {
	rel := normalizeRel(fsPath)
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, fsPath, nil, parser.ParseComments)
	if err != nil {
		fmt.Fprintf(os.Stderr, "lint-arch: parse %s: %v\n", rel, err)
		return nil
	}

	out := checkImports(fset, rel, f)
	out = append(out, checkSize(fset, rel, f)...)
	out = append(out, checkFuncs(fset, rel, f)...)
	out = append(out, checkGoroutines(fset, rel, f)...)
	out = append(out, checkWrites(fset, rel, f)...)
	out = append(out, checkExec(fset, rel, f)...)
	return append(out, checkPaths(fset, rel, f)...)
}

// normalizeRel converts a host-relative path into the slash-separated form used
// by every rule. filepath.ToSlash only handles the host separator, so replace
// backslashes explicitly as well; this keeps Windows behavior testable on any
// platform.
func normalizeRel(rel string) string {
	return strings.ReplaceAll(filepath.ToSlash(rel), `\`, "/")
}

// checkImports applies rules 1-7 and 10.
func checkImports(fset *token.FileSet, rel string, f *ast.File) []violation {
	dir := path.Dir(rel)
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
