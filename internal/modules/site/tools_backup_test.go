package site

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/auth"
	"saopanel/internal/backup"
	"saopanel/internal/core/approval"
	"saopanel/internal/jobs"
	sitemodel "saopanel/internal/site"
	"saopanel/pkg/tool"
)

func TestSiteBackupListToolListsAllAndOneSite(t *testing.T) {
	st := newFakeBackupCatalog()
	st.rows["blog"] = sitemodel.Site{ID: "blog", Name: "Blog", Domains: []string{"blog.test"}}
	st.rows["shop"] = sitemodel.Site{ID: "shop", Name: "Shop", Domains: []string{"shop.test"}}
	now := time.Now().UTC()
	st.backups["blog-old"] = sitemodel.Backup{
		ID: "blog-old", SiteID: "blog", State: sitemodel.BackupReady,
		SizeBytes: 10, SHA256: "aa", DBIncluded: false, CreatedAt: now.Add(-2 * time.Hour),
	}
	st.backups["shop-new"] = sitemodel.Backup{
		ID: "shop-new", SiteID: "shop", State: sitemodel.BackupReady,
		SizeBytes: 20, SHA256: "bb", DBIncluded: true, CreatedAt: now.Add(-time.Hour),
	}
	st.backups["gone"] = sitemodel.Backup{
		ID: "gone", SiteID: "blog", State: sitemodel.BackupDeleted, CreatedAt: now,
	}
	m := New(Deps{Store: st, Backups: st, Logger: testLogger()})

	out, err := callTool(t, m, "site.backup_list", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	all, ok := out.(siteBackupListResult)
	if !ok {
		t.Fatalf("list result type = %T", out)
	}
	if all.Count != 2 || len(all.Backups) != 2 {
		t.Fatalf("all backups = %+v", all)
	}
	if all.Backups[0].ID != "shop-new" || all.Backups[1].ID != "blog-old" {
		t.Fatalf("backup order = %s, %s", all.Backups[0].ID, all.Backups[1].ID)
	}

	out, err = callTool(t, m, "site.backup_list", map[string]any{"id": "blog"})
	if err != nil {
		t.Fatal(err)
	}
	one := out.(siteBackupListResult)
	if one.Count != 1 || one.Backups[0].ID != "blog-old" {
		t.Fatalf("site backups = %+v", one)
	}

	if _, err := callTool(t, m, "site.backup_list", map[string]any{"id": "missing"}); codeOf(err) != CodeSiteNotFound {
		t.Fatalf("missing site code = %q, want %q", codeOf(err), CodeSiteNotFound)
	}
}

func newIncludeDBBackupToolModule(t *testing.T) (*Module, *fakeBackupQueue, *fakeDatabaseBackups) {
	t.Helper()
	dir := t.TempDir()
	st := newFakeBackupCatalog()
	site := sitemodel.Site{
		ID: "blog", Name: "Blog", Domains: []string{"blog.test"},
		Root: filepath.Join(dir, "www", "blog"), Runtime: sitemodel.RuntimeStatic,
	}
	st.rows["blog"] = site
	confDir := filepath.Join(dir, "site-conf")
	if err := os.MkdirAll(confDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(confDir, "blog.conf"),
		[]byte("server { listen 80; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dumps := &fakeDatabaseBackups{
		dumps: map[string]backup.DatabaseSource{
			"mariadb:app": dumpSourceFromBody(t, dir, "app.sql", "app"),
		},
		dumpErr: map[string]error{},
	}
	bindings := &fakeBindings{rows: []sitemodel.SiteDatabase{{
		SiteID: "blog", ServerID: "mariadb", DatabaseID: "mariadb:app",
		DatabaseName: "app",
	}}}
	m := New(Deps{
		Store: st, Backups: st, Bindings: bindings, Databases: dumps,
		ConfDir: confDir, WebRoot: filepath.Join(dir, "www"),
		BackupDir: filepath.Join(dir, "backups"), Node: "local", Logger: testLogger(),
	})
	queue := &fakeBackupQueue{}
	m.jobs = queue
	return m, queue, dumps
}

func TestSiteBackupCreateToolPassesIncludeDB(t *testing.T) {
	m, queue, dumps := newIncludeDBBackupToolModule(t)
	raw, err := json.Marshal(map[string]any{"id": "blog", "include_db": true})
	if err != nil {
		t.Fatal(err)
	}
	ctx := approval.WithID(approval.WithRole(context.Background(), "admin"), "ap-backup")
	out, err := toolByName(t, m, "site.backup_create").Call(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	res, ok := out.(BackupResult)
	if !ok {
		t.Fatalf("create result type = %T", out)
	}
	if !res.Backup.DBIncluded || res.Backup.JobID != "j1" {
		t.Fatalf("backup = %+v", res.Backup)
	}
	if queue.spec.Kind != jobs.KindSiteBackup || queue.spec.Backup == nil {
		t.Fatalf("job spec = %+v", queue.spec)
	}
	if len(queue.spec.Backup.Databases) != 1 ||
		queue.spec.Backup.Databases[0].Database != "app" {
		t.Fatalf("database dumps = %+v", queue.spec.Backup.Databases)
	}
	if len(dumps.discarded) != 1 {
		t.Fatalf("discarded dumps = %+v", dumps.discarded)
	}
}

func TestSiteBackupRestoreToolNeedsConfirmAndKnownBackup(t *testing.T) {
	dir := t.TempDir()
	st := newFakeBackupCatalog()
	st.rows["blog"] = sitemodel.Site{ID: "blog", Name: "Blog", Domains: []string{"blog.test"}}
	st.backups["bready"] = sitemodel.Backup{
		ID: "bready", SiteID: "blog", State: sitemodel.BackupReady,
		Conf: "server { listen 80; }", SiteJSON: sitemodel.SiteSnapshot(st.rows["blog"]),
	}
	m := New(Deps{
		Store: st, Backups: st, Node: "local", BackupDir: filepath.Join(dir, "backups"),
		Logger: testLogger(),
	})
	m.jobs = &jobs.Service{}

	if _, err := callTool(t, m, "site.backup_restore", map[string]any{
		"backup_id": "bmissing", "confirm": "blog",
	}); codeOf(err) != CodeBackupNotFound {
		t.Fatalf("missing backup code = %q, want %q (err=%v)",
			codeOf(err), CodeBackupNotFound, err)
	}
	if _, err := callTool(t, m, "site.backup_restore", map[string]any{
		"backup_id": "bready", "confirm": "shop",
	}); codeOf(err) != CodeConfirmRequired {
		t.Fatalf("wrong confirm code = %q, want %q (err=%v)",
			codeOf(err), CodeConfirmRequired, err)
	}
	if _, err := callTool(t, m, "site.backup_restore", map[string]any{
		"backup_id": "bready", "confirm": "",
	}); codeOf(err) != CodeConfirmRequired {
		t.Fatalf("empty confirm code = %q, want %q", codeOf(err), CodeConfirmRequired)
	}
}

func TestSiteBackupToolsRejectUnknownArguments(t *testing.T) {
	m := New(Deps{Logger: testLogger()})
	cases := []struct {
		tool string
		raw  string
	}{
		{"site.backup_create", `{"id":"blog","nope":true}`},
		{"site.backup_create", `{"id":"../blog"}`},
		{"site.backup_list", `{"id":"blog","nope":true}`},
		{"site.backup_restore", `{"backup_id":"b1","confirm":"blog","nope":true}`},
		{"site.backup_restore", `{"backup_id":"../b1","confirm":"blog"}`},
	}
	for _, tc := range cases {
		t.Run(tc.tool+" "+tc.raw, func(t *testing.T) {
			_, err := toolByName(t, m, tc.tool).Call(context.Background(), json.RawMessage(tc.raw))
			if codeOf(err) != "args_invalid" {
				t.Fatalf("code = %q, want args_invalid (err=%v)", codeOf(err), err)
			}
		})
	}
}

func TestSiteBackupToolRolesFollowInvokePolicy(t *testing.T) {
	m, _, _, _, _, _ := newChangeModule(t)
	cases := []struct {
		name string
		role string
		risk tool.Risk
		want bool
	}{
		{"ai create", "", tool.RiskWrite, true},
		{"ai restore", "", tool.RiskDestructive, true},
		{"admin restore", auth.RoleAdmin, tool.RiskDestructive, true},
		{"operator create", auth.RoleOperator, tool.RiskWrite, true},
		{"operator restore", auth.RoleOperator, tool.RiskDestructive, false},
		{"viewer list", auth.RoleViewer, tool.RiskRead, true},
		{"viewer create", auth.RoleViewer, tool.RiskWrite, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := auth.Can(tc.role, tc.risk); got != tc.want {
				t.Fatalf("Can(%q, %s) = %v, want %v", tc.role, tc.risk, got, tc.want)
			}
		})
	}
	if got := toolByName(t, m, "site.backup_restore").Risk; got != tool.RiskDestructive {
		t.Fatalf("restore risk = %s", got)
	}
}
