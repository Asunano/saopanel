// Command lintarch enforces the import rules of 01 §2.4.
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
//
// modules/registry.go is the composition root and is exempt from rule 1.
package main

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const modulePath = "saopanel/"

type violation struct {
	file   string
	line   int
	imp    string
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
		fmt.Printf("%s:%d: import %q — %s\n", v.file, v.line, v.imp, v.reason)
	}
	fmt.Printf("lint-arch: %d violation(s)\n", len(vs))
	if len(vs) > 0 {
		os.Exit(1)
	}
}

func check(rel string) []violation {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, nil, parser.ImportsOnly)
	if err != nil {
		fmt.Fprintf(os.Stderr, "lint-arch: parse %s: %v\n", rel, err)
		return nil
	}

	dir := filepath.ToSlash(filepath.Dir(rel))
	self, isModule := moduleName(dir)

	var out []violation
	for _, spec := range f.Imports {
		imp, err := strconv.Unquote(spec.Path.Value)
		if err != nil || !strings.HasPrefix(imp, modulePath) {
			continue
		}
		target := strings.TrimPrefix(imp, modulePath)
		line := fset.Position(spec.Pos()).Line

		if reason := violates(dir, self, isModule, target); reason != "" {
			out = append(out, violation{file: rel, line: line, imp: imp, reason: reason})
		}
	}
	return out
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
