package main

// Rules 12 and 13: the single write door and the single exec door.

import (
	"go/ast"
	"go/token"
	"strings"
)

// checkWrites applies rule 12: os.WriteFile and os.Remove exist only in
// safety/pipeline. Modules that want to write call the pipeline; that is what
// makes snapshot/verify/audit impossible to skip by accident.
func checkWrites(fset *token.FileSet, rel string, f *ast.File) []violation {
	if strings.HasSuffix(rel, "_test.go") || writeExempt(rel) {
		return nil
	}
	var out []violation
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Name != "os" {
			return true
		}
		if sel.Sel.Name != "WriteFile" && sel.Sel.Name != "Remove" {
			return true
		}
		out = append(out, violation{
			file: rel, line: fset.Position(call.Pos()).Line,
			what:   "os." + sel.Sel.Name + " outside safety/pipeline",
			reason: "all mutations go through pipeline.Run so they are snapshotted and audited (rule 12)",
		})
		return true
	})
	return out
}

// writeExemptPaths lists the infrastructure that writes its own files, not
// user files: the agent credential, the node token, job specs and rotated job
// logs. Business modules never appear here. The slice is package-level so the
// checking function stays inside the architecture budget.
var writeExemptPaths = []string{
	"internal/core/safety/pipeline/",
	"internal/agentcore/",
	"internal/core/nodehub/",
	"internal/jobs/",
	// Backup artifacts are job outputs like the rotated job log: the
	// archive is built by the privileged child, not a business module
	// editing a user file. The archive format never reaches the panel's
	// write pipeline.
	"internal/backup/",
	// The update request is a panel-owned control file consumed by the root
	// updater path unit, not a user file; no approval or snapshot governs it.
	"internal/update/",
	// The provider's master key is a credential file like the agent token,
	// not a user file: it never passes through the pipeline because no
	// approval or snapshot may govern it (08 §6 ①).
	"internal/ai/provider/",
	// The database password store is a panel-owned credential store like
	// ai/master.key: the key file and the ciphertext file are written here,
	// never through the user-file pipeline, because no approval or snapshot
	// may govern a credential.
	"internal/core/dbpassword/",
	// The auth key encrypts the administrator TOTP secret. It is a
	// credential file like ai/master.key, not a user file: no approval or
	// snapshot may govern it, and the write stays in one file.
	"internal/auth/totp_crypto.go",
	// The panel TLS fallback certificate and key are panel-owned
	// credentials, not user files. They are created once under state/certs
	// and never overwritten; no business module can reach this path.
	"internal/paneltls/",
	// Trash is the panel's recovery store: entries live under
	// state/trash and are written by the panel, never by the user. Moving a
	// user path in or out still goes through pipeline OpTrash/OpRestore;
	// this exemption covers only meta.json and the final purge of an entry
	// the user already deleted.
	"internal/core/trash/",
	// Archive builders write their own scratch file/directory under
	// state/work. Extraction is committed to the user's tree by the
	// pipeline, so this package never becomes a second write door for user
	// paths.
	"internal/archive/",
	// Log rotation writes panel-owned log slots: it renames a file the
	// panel was handed and deletes only archives it created itself. It
	// never edits a user path through this door; the file module remains
	// the only user-file writer.
	"internal/loglife/",
	// Panel self-backup is the database recovery path: VACUUM INTO,
	// manifests and the pre-restore safety copies are panel-owned state,
	// not user files. The CLI restore calls into this package so the
	// remove/rename sequence still has one owner.
	"internal/selfbackup/",
	// Docker project backups are archive artifacts like internal/backup:
	// the exporter writes only its own staging files and final .tar.gz under
	// docker/backups/projects, never a user file through the pipeline. The
	// download route is read-only.
	"internal/dockerbackup/",
	// Remote storage providers write only objects below their configured
	// root/prefix. They are an infrastructure adapter like internal/backup:
	// user files still go through the file module and pipeline.
	"internal/storage/",
	// Audit retention writes monthly gzip archives under log/audit and
	// deletes rows only after the archive has been read back. Those are
	// panel-owned security records, not user files.
	"internal/core/audit/",
	// The portable migration-lock fallback creates and removes one
	// panel-owned lock file next to the database. It is coordination state,
	// not a user path; the flock implementation on Unix needs no removal.
	"internal/core/store/lock_other.go",
}

func writeExempt(rel string) bool {
	for _, p := range writeExemptPaths {
		if strings.HasPrefix(rel, p) {
			return true
		}
	}
	return false
}

// execMarker is the per-file opt-out from rule 13. It exists because the rule
// is a default, not a law: starting a system binary is the agent's job in
// exactly one place (nginx -t / -T / -s reload), and inventing a second process
// runner to satisfy a grep would be worse than naming the exception.
//
// The marker must be paired with the reason on the same comment block, and
// `git grep lint:allow-exec` is the audit: every hit is a file that starts a
// process, and there are meant to be very few.
const execMarker = "lint:allow-exec"

// execAllowed reports whether this file may start a process. Only the agent
// core may opt out: modules answer with data, never with a fork.
func execAllowed(rel string, f *ast.File) bool {
	if !strings.HasPrefix(rel, "internal/agentcore/") {
		return false
	}
	for _, g := range f.Comments {
		for _, c := range g.List {
			if strings.Contains(c.Text, execMarker) {
				return true
			}
		}
	}
	return false
}

// checkExec applies rule 13: exec.Command outside internal/jobs and an
// agentcore file that carries //lint:allow-exec. The panel log module's
// journalctl exception was removed with the module in P7-3; a journal read now
// lives behind the agent's own allowlisted surface, so there is no second
// directory where starting a process is legitimate.
func checkExec(fset *token.FileSet, rel string, f *ast.File) []violation {
	if strings.HasSuffix(rel, "_test.go") || !strings.HasPrefix(rel, "internal/") {
		return nil
	}
	if strings.HasPrefix(rel, "internal/jobs/") {
		return nil
	}
	if execAllowed(rel, f) {
		return nil
	}
	var out []violation
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Name != "exec" || (sel.Sel.Name != "Command" && sel.Sel.Name != "CommandContext") {
			return true
		}
		out = append(out, violation{
			file: rel, line: fset.Position(call.Pos()).Line,
			what:   "exec outside jobs",
			reason: "only the job runner and a //lint:allow-exec file may start a process (rule 13)",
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
