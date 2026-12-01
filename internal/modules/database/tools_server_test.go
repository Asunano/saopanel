package database

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
	"saopanel/internal/jobs"
	"saopanel/pkg/tool"
)

func TestDatabaseServerToolSetAndRisks(t *testing.T) {
	m := New(Deps{})
	want := map[string]tool.Risk{
		"database.create":             tool.RiskWrite,
		"database.drop":               tool.RiskDestructive,
		"database.user_grant":         tool.RiskWrite,
		"database.user_revoke":        tool.RiskDestructive,
		"database.user_password":      tool.RiskWrite,
		"database.import":             tool.RiskWrite,
		"database.export":             tool.RiskWrite,
		"database.server_backup":      tool.RiskWrite,
		"database.server_restore":     tool.RiskDestructive,
		"database.servers":            tool.RiskRead,
		"database.server_databases":   tool.RiskRead,
		"database.server_users":       tool.RiskRead,
		"database.server_backups":     tool.RiskRead,
		"database.server.adopt":       tool.RiskWrite,
		"database.server_user_create": tool.RiskWrite,
		"database.server_user_delete": tool.RiskDestructive,
		"database.stats":              tool.RiskRead,
	}
	seen := map[string]bool{}
	for _, item := range m.Tools() {
		risk, ok := want[item.Name]
		if !ok {
			continue
		}
		seen[item.Name] = true
		if item.Risk != risk {
			t.Fatalf("%s risk = %s, want %s", item.Name, item.Risk, risk)
		}
		if len(item.Schema) == 0 || item.Validate == nil || item.Call == nil {
			t.Fatalf("%s is not callable", item.Name)
		}
	}
	if len(seen) != len(want) {
		t.Fatalf("seen = %v", seen)
	}
}

func TestDatabaseToolRoleGate(t *testing.T) {
	m := New(Deps{})
	servers := findDatabaseTool(t, m, "database.servers")
	if _, err := servers.Call(approval.WithRole(context.Background(), "viewer"), nil); codeOf(err) != CodeAdminRequired {
		t.Fatalf("viewer error = %v", err)
	}
	// The AI loop invokes tools with an empty role. It must pass the admin gate
	// and fail later for the missing store, not at the role check.
	if _, err := servers.Call(context.Background(), nil); codeOf(err) == CodeAdminRequired {
		t.Fatalf("empty role was rejected: %v", err)
	}
}

func TestDatabaseToolValidationRejectsUnknownAndMissingFields(t *testing.T) {
	m := New(Deps{})
	importTool := findDatabaseTool(t, m, "database.import")
	if err := importTool.Validate(json.RawMessage(
		`{"server_id":"s","database":"d","path":"/tmp/x.sql","argv":["x"]}`)); err == nil {
		t.Fatal("unknown import field must fail validation")
	}
	if err := importTool.Validate(json.RawMessage(
		`{"server_id":"s","database":"d"}`)); err == nil {
		t.Fatal("missing path must fail validation")
	}
	dropTool := findDatabaseTool(t, m, "database.drop")
	if err := dropTool.Validate(json.RawMessage(
		`{"server_id":"s","name":"d"}`)); err == nil {
		t.Fatal("missing drop confirm must fail validation")
	}
}

func TestDatabaseInputPathStaysInAllowlist(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	m := New(Deps{DataDir: root, AllowDirs: []string{root}})
	inside := filepath.Join(root, "export.sql")
	if got, err := m.databaseInputPath(inside); err != nil || got != inside {
		t.Fatalf("inside = %q err = %v", got, err)
	}
	if got, err := m.databaseTargetPath(inside); err != nil || got != inside {
		t.Fatalf("target = %q err = %v", got, err)
	}
	if _, err := m.databaseInputPath(filepath.Join(other, "x.sql")); codeOf(err) != CodePathOutside {
		t.Fatalf("outside code = %s", codeOf(err))
	}
	if _, err := m.databaseInputPath("relative.sql"); codeOf(err) != CodePathInvalid {
		t.Fatalf("relative code = %s", codeOf(err))
	}
	if _, err := m.databaseInputPath(inside + "/../x.sql"); codeOf(err) != CodePathInvalid {
		t.Fatalf("unclean code = %s", codeOf(err))
	}
}

func TestExportTargetRefusesExistingFile(t *testing.T) {
	root := t.TempDir()
	m := New(Deps{DataDir: root})
	target := filepath.Join(root, "export.sql")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.checkExportTarget(target); codeOf(err) != CodeBackupExists {
		t.Fatalf("existing target code = %s", codeOf(err))
	}
	if err := m.checkExportTarget(filepath.Join(root, "missing.sql")); err != nil {
		t.Fatalf("missing target: %v", err)
	}
}

func TestDatabaseExportSubmitsNoOverwriteJob(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	queue := &serverBackupQueue{}
	h.module.SetJobs(queue)
	target := filepath.Join(h.dataDir, "export.sql")
	export := findDatabaseTool(t, h.module, "database.export")
	if _, err := export.Call(context.Background(), json.RawMessage(
		`{"server_id":"mariadb","database":"appdb","path":`+quoteJSON(target)+`}`)); err != nil {
		t.Fatal(err)
	}
	if len(queue.submits) != 1 {
		t.Fatalf("submits = %d", len(queue.submits))
	}
	spec := queue.submits[0]
	if spec.Kind != jobs.KindDatabaseDump || spec.Database == nil {
		t.Fatalf("spec = %+v", spec)
	}
	if spec.Database.Archive != target || !spec.Database.NoOverwrite {
		t.Fatalf("export payload = %+v", spec.Database)
	}
	if spec.Database.Operation != "backup" {
		t.Fatalf("operation = %q", spec.Database.Operation)
	}
}

func TestDatabaseExportRefusesExistingTarget(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	h.module.SetJobs(&serverBackupQueue{})
	target := filepath.Join(h.dataDir, "export.sql")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	export := findDatabaseTool(t, h.module, "database.export")
	_, err := export.Call(context.Background(), json.RawMessage(
		`{"server_id":"mariadb","database":"appdb","path":`+quoteJSON(target)+`}`))
	if codeOf(err) != CodeBackupExists {
		t.Fatalf("existing target = %v", err)
	}
}

func TestDatabaseImportStagesAndSubmitsJob(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	queue := &serverBackupQueue{}
	h.module.SetJobs(queue)
	source := filepath.Join(h.dataDir, "import.sql")
	if err := os.WriteFile(source, []byte("SELECT 1;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	importTool := findDatabaseTool(t, h.module, "database.import")
	if _, err := importTool.Call(context.Background(), json.RawMessage(
		`{"server_id":"mariadb","database":"appdb","path":`+quoteJSON(source)+`}`)); err != nil {
		t.Fatal(err)
	}
	if len(queue.submits) != 1 {
		t.Fatalf("submits = %d", len(queue.submits))
	}
	spec := queue.submits[0]
	if spec.Kind != jobs.KindDatabaseImport || spec.Database == nil {
		t.Fatalf("spec = %+v", spec)
	}
	if spec.Database.Operation != "import" {
		t.Fatalf("operation = %q", spec.Database.Operation)
	}
	if !filepath.IsAbs(spec.Database.Archive) ||
		!strings.HasSuffix(spec.Database.Staging, ".safety.sql") {
		t.Fatalf("import payload = %+v", spec.Database)
	}
}

func findDatabaseTool(t *testing.T, m *Module, name string) tool.Tool {
	t.Helper()
	for _, item := range m.Tools() {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("tool %s not found", name)
	return tool.Tool{}
}
