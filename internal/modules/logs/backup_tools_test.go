package logs

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

func backupTool(t *testing.T, m *Module, name string) tool.Tool {
	t.Helper()
	for _, tl := range m.backupTools() {
		if tl.Name == name {
			return tl
		}
	}
	t.Fatalf("tool %s not found", name)
	return tool.Tool{}
}

func backupCode(err error) string {
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code()
	}
	return ""
}

func logsRegistry(t *testing.T) (*registry.Registry, *Module) {
	t.Helper()
	reg := registry.New()
	m := New(Deps{})
	if err := reg.Register(m); err != nil {
		t.Fatal(err)
	}
	return reg, m
}

func fakeBackupTool(
	name string,
	risk tool.Risk,
	call func(context.Context, json.RawMessage) (any, error),
) tool.Tool {
	return tool.Tool{
		Name: name, Risk: risk,
		Schema: json.RawMessage(`{"type":"object"}`),
		Call:   call,
	}
}

func TestBackupProviderRegisteredWithoutMenu(t *testing.T) {
	reg, _ := logsRegistry(t)
	if reg.Len() != 1 {
		t.Fatalf("module count = %d, want 1", reg.Len())
	}
	if len(reg.AllMenus()) != 1 || len(reg.Menus()) != 1 {
		t.Fatalf("provider added a menu: all=%v enabled=%v", reg.AllMenus(), reg.Menus())
	}
	want := map[string]tool.Risk{
		"backup.site":     tool.RiskWrite,
		"backup.database": tool.RiskWrite,
		"backup.panel":    tool.RiskWrite,
		"backup.list":     tool.RiskRead,
	}
	for name, risk := range want {
		owner, tl, ok := reg.FindTool(name)
		if !ok {
			t.Fatalf("%s not registered", name)
		}
		if owner != backupProvider {
			t.Fatalf("%s owner = %q, want %q", name, owner, backupProvider)
		}
		if tl.Risk != risk {
			t.Fatalf("%s risk = %v, want %v", name, tl.Risk, risk)
		}
	}
}

func TestBackupSiteDelegatesRawArgsAndRoles(t *testing.T) {
	reg, m := logsRegistry(t)
	var got json.RawMessage
	site := fakeBackupTool("site.backup_create", tool.RiskWrite,
		func(_ context.Context, raw json.RawMessage) (any, error) {
			got = append(json.RawMessage(nil), raw...)
			return map[string]any{"backup": map[string]any{"id": "b1"}, "job_id": "j1"}, nil
		})
	if err := reg.RegisterToolProvider("site", site); err != nil {
		t.Fatal(err)
	}
	tl := backupTool(t, m, "backup.site")
	args := json.RawMessage(`{"id":"web1","include_db":true}`)

	if _, err := tl.Call(approval.WithRole(context.Background(), "viewer"), args); backupCode(err) != "backup_admin_required" {
		t.Fatalf("viewer code = %q", backupCode(err))
	}
	if _, err := tl.Call(approval.WithRole(context.Background(), "operator"), args); backupCode(err) != "backup_admin_required" {
		t.Fatalf("operator code = %q", backupCode(err))
	}
	if _, err := tl.Call(approval.WithRole(context.Background(), "admin"), args); err != nil {
		t.Fatal(err)
	}
	if string(got) != string(args) {
		t.Fatalf("delegated args = %s, want %s", got, args)
	}
	if _, err := tl.Call(context.Background(), args); err != nil {
		t.Fatalf("empty role (AI loop) rejected: %v", err)
	}
}

func TestBackupDatabaseDelegates(t *testing.T) {
	reg, m := logsRegistry(t)
	var got backupDatabaseArgs
	db := fakeBackupTool("database.server_backup", tool.RiskWrite,
		func(_ context.Context, raw json.RawMessage) (any, error) {
			if err := json.Unmarshal(raw, &got); err != nil {
				return nil, err
			}
			return map[string]any{"job": map[string]any{"id": "j1"}}, nil
		})
	if err := reg.RegisterToolProvider("database", db); err != nil {
		t.Fatal(err)
	}
	tl := backupTool(t, m, "backup.database")
	args := json.RawMessage(`{"server_id":"mariadb","database":"appdb"}`)
	if _, err := tl.Call(approval.WithRole(context.Background(), "admin"), args); err != nil {
		t.Fatal(err)
	}
	if got.ServerID != "mariadb" || got.Database != "appdb" {
		t.Fatalf("delegated args = %+v", got)
	}
	if _, err := tl.Call(context.Background(), json.RawMessage(`{"server_id":"mariadb"}`)); backupCode(err) != "args_invalid" {
		t.Fatalf("missing database code = %q", backupCode(err))
	}
	if _, err := tl.Call(context.Background(), json.RawMessage(`{"server_id":"m","database":"d","extra":1}`)); backupCode(err) != "args_invalid" {
		t.Fatalf("unknown field code = %q", backupCode(err))
	}
}

func TestBackupDelegationUnavailable(t *testing.T) {
	_, m := logsRegistry(t)
	ctx := approval.WithRole(context.Background(), "admin")
	if _, err := backupTool(t, m, "backup.site").Call(ctx, json.RawMessage(`{"id":"web1"}`)); backupCode(err) != "backup_tool_unavailable" {
		t.Fatalf("site code = %q", backupCode(err))
	}
	if _, err := backupTool(t, m, "backup.list").Call(ctx, json.RawMessage(`{"kind":"site"}`)); backupCode(err) != "backup_tool_unavailable" {
		t.Fatalf("list code = %q", backupCode(err))
	}
}

func TestBackupListDelegatesSiteAndDatabase(t *testing.T) {
	reg, m := logsRegistry(t)
	site := fakeBackupTool("site.backup_list", tool.RiskRead,
		func(_ context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			id := in.ID
			if id == "" {
				id = "all"
			}
			return map[string]any{
				"backups": []map[string]any{{"id": id}}, "count": 1,
			}, nil
		})
	db := fakeBackupTool("database.server_backups", tool.RiskRead,
		func(_ context.Context, raw json.RawMessage) (any, error) {
			var in backupDatabaseArgs
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			return map[string]any{
				"server": in.ServerID, "database": in.Database,
				"backups": []map[string]any{{"backup_name": in.Database + "-b1"}}, "count": 1,
			}, nil
		})
	if err := reg.RegisterToolProvider("site", site); err != nil {
		t.Fatal(err)
	}
	if err := reg.RegisterToolProvider("database", db); err != nil {
		t.Fatal(err)
	}

	tl := backupTool(t, m, "backup.list")
	viewer := approval.WithRole(context.Background(), "viewer")
	siteOut, err := tl.Call(viewer, json.RawMessage(`{"kind":"site","id":"web1"}`))
	if err != nil {
		t.Fatal(err)
	}
	siteRes := siteOut.(backupListResult)
	if siteRes.Kind != "site" || siteRes.Source != "site" || siteRes.Count != 1 {
		t.Fatalf("site result = %+v", siteRes)
	}

	dbOut, err := tl.Call(viewer, json.RawMessage(`{"kind":"database","server_id":"mariadb","database":"appdb"}`))
	if err != nil {
		t.Fatal(err)
	}
	dbRes := dbOut.(backupListResult)
	if dbRes.Kind != "database" || dbRes.Source != "database" || dbRes.Count != 1 {
		t.Fatalf("database result = %+v", dbRes)
	}
	raw, _ := json.Marshal(dbRes.Items)
	if !strings.Contains(string(raw), "appdb-b1") {
		t.Fatalf("database items = %s", raw)
	}
}

func TestBackupListValidation(t *testing.T) {
	_, m := logsRegistry(t)
	tl := backupTool(t, m, "backup.list")
	for _, raw := range []string{
		`{"kind":"bogus"}`,
		`{"kind":"database"}`,
		`{"kind":"panel","unknown":1}`,
	} {
		if _, err := tl.Call(context.Background(), json.RawMessage(raw)); backupCode(err) != "args_invalid" {
			t.Fatalf("%s code = %q", raw, backupCode(err))
		}
	}
}
