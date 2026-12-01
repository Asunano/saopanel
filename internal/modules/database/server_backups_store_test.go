package database

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/jobs"
	"saopanel/pkg/protocol"
)

func TestServerBackupMigrationAndStore(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	insertManagementServer(t, h, "mariadb", engineMySQL, managementManaged)

	var n int
	if err := h.panelDB.SQL().QueryRow(
		`SELECT COUNT(1) FROM pragma_table_info('sp_database_server_backups')`).Scan(&n); err != nil {
		t.Fatalf("migration table: %v", err)
	}
	if n < 9 {
		t.Fatalf("backup table columns = %d, want at least 9", n)
	}
	entry := ServerBackup{
		ServerID: "mariadb", DatabaseName: "appdb", BackupName: "backup-test",
		State: serverBackupStateQueued,
	}
	if err := h.module.servers.InsertServerBackup(ctx, entry); err != nil {
		t.Fatalf("insert backup: %v", err)
	}
	got, err := h.module.servers.GetServerBackup(ctx, "mariadb", "appdb", "backup-test")
	if err != nil {
		t.Fatalf("get backup: %v", err)
	}
	if got.State != serverBackupStateQueued || got.CreatedAt.IsZero() || got.UpdatedAt.IsZero() {
		t.Fatalf("backup row = %+v", got)
	}
}

func TestServerBackupRunAsPolicy(t *testing.T) {
	socketRun := &protocol.DatabaseRun{Socket: "/run/saopanel/mariadb/mysqld.sock"}
	rootSocketRun := &protocol.DatabaseRun{Socket: "/run/saopanel/mariadb/mysqld.sock", User: "root"}
	tcpRun := &protocol.DatabaseRun{Host: "127.0.0.1", Port: "3306"}
	cases := []struct {
		name string
		srv  Server
		run  *protocol.DatabaseRun
		want string
	}{
		{"managed mysql socket", Server{ManagementMode: managementManaged}, socketRun, jobs.RunAsService},
		{"managed postgres socket", Server{ManagementMode: managementManaged, Engine: enginePostgres}, socketRun, jobs.RunAsService},
		{"adopted secret socket", Server{ManagementMode: managementAdopted, AuthMode: authModeSecret}, socketRun, jobs.RunAsService},
		{"readonly secret socket", Server{ManagementMode: managementReadonly, AuthMode: authModeSecret}, socketRun, jobs.RunAsService},
		{"root socket", Server{ManagementMode: managementAdopted}, rootSocketRun, jobs.RunAsRoot},
		{"adopted tcp", Server{ManagementMode: managementAdopted, AuthMode: authModeSecret}, tcpRun, ""},
		{"auth socket with app id", Server{ManagementMode: managementAdopted, AuthMode: authModeSocket, AppID: "mariadb"}, socketRun, jobs.RunAsService},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := serverBackupRunAs(tc.srv, tc.run); got != tc.want {
				t.Fatalf("run_as = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestServerBackupPackagedToolsDeriveFromAppIDAndListen(t *testing.T) {
	h := newHarness(t)
	h.module.deps.AppsRoot = t.TempDir()
	h.module.lookPath = func(name string) (string, error) {
		if strings.Contains(name, filepath.Join("mariadb", "current")) {
			return name, nil
		}
		return "", errors.New("missing")
	}
	byID := Server{Engine: engineMySQL, ManagementMode: managementManaged, AppID: "mariadb"}
	bins, err := h.module.defaultServerBackupTools(byID, "restore")
	if err != nil {
		t.Fatalf("packaged tools by app id: %v", err)
	}
	if !strings.HasSuffix(bins.DumpBin, filepath.Join("mariadb-dump")) ||
		!strings.HasSuffix(bins.ImportBin, filepath.Join("mariadb")) {
		t.Fatalf("packaged bins by app id = %+v", bins)
	}

	runDir := t.TempDir()
	t.Setenv("SAOPANEL_RUN_DIR", runDir)
	byListen := Server{
		Engine: engineMySQL, ManagementMode: managementManaged,
		Listen: filepath.Join(runDir, "mariadb", "mysqld.sock"),
	}
	bins, err = h.module.defaultServerBackupTools(byListen, "backup")
	if err != nil {
		t.Fatalf("packaged tools by listen: %v", err)
	}
	if !strings.HasSuffix(bins.DumpBin, filepath.Join("mariadb-dump")) {
		t.Fatalf("packaged bins by listen = %+v", bins)
	}
}
