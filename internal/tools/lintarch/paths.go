package main

// Rule 14: a root path literal belongs to internal/paths and nowhere else.
//
// The migration that introduced the single root had to edit thirty-odd files
// because each one had spelled the tree itself. Nothing stopped that from
// happening again, so the layout is now a gate: production code derives every
// path from internal/paths, and a literal that names a slot is a second answer
// waiting to disagree with the first.
//
// Tests are exempt. A test fixture that names /www is describing the host it is
// faking (an `nginx -T` dump, a legacy database row), not asking the panel to
// use that tree; refusing those would make the fixtures less honest.

import (
	"go/ast"
	"go/token"
	"strconv"
	"strings"
)

// rootPrefixes are the trees the layout owns. A literal that contains one of
// them outside internal/paths is a path the package should have answered.
var rootPrefixes = []string{
	"/opt/saopanel",
	"/var/lib/saopanel",
	"/var/log/saopanel",
	"/run/saopanel",
	"/var/run/saopanel",
	"/usr/share/saopanel",
	"/etc/saopanel",
	"/etc/nginx",
	"/www",
}

func checkPaths(fset *token.FileSet, rel string, f *ast.File) []violation {
	if strings.HasSuffix(rel, "_test.go") ||
		strings.HasPrefix(rel, "internal/paths/") ||
		strings.HasPrefix(rel, "internal/tools/lintarch/") {
		return nil
	}
	var out []violation
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		value, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		if prefix, ok := namesRootPath(value); ok {
			out = append(out, violation{
				file: rel, line: fset.Position(lit.Pos()).Line,
				what:   "root path literal " + prefix,
				reason: "derive every path from internal/paths (rule 14); a literal here is a second answer",
			})
		}
		return true
	})
	return out
}

// namesRootPath reports the first owned tree the value names. The match is on a
// whole component: /wwwroot is not /www, and /run/saopanel2 is not a slot.
func namesRootPath(value string) (string, bool) {
	for _, p := range rootPrefixes {
		idx := strings.Index(value, p)
		if idx < 0 {
			continue
		}
		rest := value[idx+len(p):]
		if rest == "" || !continuesName(rest[0]) {
			return p, true
		}
	}
	return "", false
}

// continuesName reports whether b would extend the path's last component, which
// is how /wwwroot must fail to match /www.
func continuesName(b byte) bool {
	switch {
	case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9':
		return true
	case b == '-', b == '_', b == '.':
		return true
	}
	return false
}
