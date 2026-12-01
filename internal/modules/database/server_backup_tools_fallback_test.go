package database

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/jobs"
)

func writePackagedBackupTool(t *testing.T, appsRoot, app, rel string) string {
	t.Helper()
	path := filepath.Join(appsRoot, app, "current", filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir packaged tool: %v", err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write packaged tool: %v", err)
	}
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatalf("chmod packaged tool: %v", err)
	}
	return path
}

func TestAdoptedServerBackupToolsFallBackToInstalledPackage(t *testing.T) {
	h := newHarness(t)
	mysqlDump := writePackagedBackupTool(t, h.module.deps.AppsRoot,
		"mariadb", "rootfs/usr/bin/mariadb-dump")
	mysqlImport := writePackagedBackupTool(t, h.module.deps.AppsRoot,
		"mariadb", "rootfs/usr/bin/mariadb")
	pgDump := writePackagedBackupTool(t, h.module.deps.AppsRoot,
		"postgresql", "sbin/pg_dump")
	pgImport := writePackagedBackupTool(t, h.module.deps.AppsRoot,
		"postgresql", "sbin/psql")

	// Real LookPath: a bare name must fail on an empty PATH, while an absolute
	// candidate succeeds only when the file exists and is executable.
	t.Setenv("PATH", "")
	h.module.lookPath = exec.LookPath

	cases := []struct {
		name string
		srv  Server
		dump string
		imp  string
	}{
		{
			name: "mariadb",
			srv: Server{
				Engine: engineMySQL, ManagementMode: managementAdopted,
				AuthMode: authModeSecret,
			},
			dump: mysqlDump, imp: mysqlImport,
		},
		{
			name: "postgresql",
			srv: Server{
				Engine: enginePostgres, ManagementMode: managementAdopted,
				AuthMode: authModeSecret,
			},
			dump: pgDump, imp: pgImport,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bins, err := h.module.defaultServerBackupTools(tc.srv, "restore")
			if err != nil {
				t.Fatalf("fallback resolver: %v", err)
			}
			if bins.DumpBin != tc.dump || bins.ImportBin != tc.imp {
				t.Fatalf("fallback bins = %+v, want %s / %s", bins, tc.dump, tc.imp)
			}
		})
	}
}

func TestAdoptedServerBackupToolsPreferPath(t *testing.T) {
	h := newHarness(t)
	// The package tree exists too, so a PASS cannot be explained by the
	// fallback having nothing else to choose.
	writePackagedBackupTool(t, h.module.deps.AppsRoot,
		"mariadb", "rootfs/usr/bin/mariadb-dump")
	writePackagedBackupTool(t, h.module.deps.AppsRoot,
		"mariadb", "rootfs/usr/bin/mariadb")
	h.module.lookPath = fakeLookPath("mariadb-dump", "mariadb")

	bins, err := h.module.defaultServerBackupTools(Server{
		Engine: engineMySQL, ManagementMode: managementAdopted,
		AuthMode: authModeSecret,
	}, "restore")
	if err != nil {
		t.Fatalf("path resolver: %v", err)
	}
	if bins.DumpBin != "/usr/bin/mariadb-dump" || bins.ImportBin != "/usr/bin/mariadb" {
		t.Fatalf("path bins = %+v, want PATH lookup", bins)
	}
}

func TestAdoptedServerBackupToolsUnsupportedWithoutPathOrPackage(t *testing.T) {
	h := newHarness(t)
	h.module.lookPath = fakeLookPath()

	cases := []struct {
		name   string
		engine string
		want   string
	}{
		{"mariadb", engineMySQL, "mariadb-dump"},
		{"postgresql", enginePostgres, "pg_dump"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := h.module.defaultServerBackupTools(Server{
				Engine: tc.engine, ManagementMode: managementAdopted,
				AuthMode: authModeSecret,
			}, "backup")
			if codeOf(err) != CodeBackupUnsupported {
				t.Fatalf("missing tools code = %s (%v)", codeOf(err), err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("missing tools message = %q, want %q", err, tc.want)
			}
		})
	}
}

func TestAdoptedTCPServerBackupUsesPackageToolsWithoutServiceIdentity(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	dsn := "mysql://backup_admin:secret@127.0.0.1:3306/appdb"
	ref, err := h.module.ensureServerAdminSecret("mariadb-adopted", dsn)
	if err != nil {
		t.Fatalf("stage adopted secret: %v", err)
	}
	if err := h.module.servers.UpsertServer(ctx, Server{
		ID: "mariadb-adopted", Engine: engineMySQL, Listen: "127.0.0.1:3306",
		ManagementMode: managementAdopted, AuthMode: authModeSecret,
		AdminSecretRef: ref, State: serverStateRunning,
	}); err != nil {
		t.Fatalf("insert adopted server: %v", err)
	}
	if _, err := h.module.servers.UpsertDatabase(ctx, Database{
		ID: serverDatabaseID("mariadb-adopted", "appdb"), ServerID: "mariadb-adopted",
		Name: "appdb", State: databaseStateReady, SizeBytes: 8192,
	}); err != nil {
		t.Fatalf("insert adopted database: %v", err)
	}

	dump := writePackagedBackupTool(t, h.module.deps.AppsRoot,
		"mariadb", "rootfs/usr/bin/mariadb-dump")
	imp := writePackagedBackupTool(t, h.module.deps.AppsRoot,
		"mariadb", "rootfs/usr/bin/mariadb")
	t.Setenv("PATH", "")
	h.module.lookPath = exec.LookPath
	q := &serverBackupQueue{status: jobs.StatusQueued}
	h.module.deps.Jobs = q

	if _, _, err := h.module.CreateServerBackup(adminBackupContext(),
		"mariadb-adopted", "appdb", CreateServerBackupInput{}); err != nil {
		t.Fatalf("adopted tcp create: %v", err)
	}
	if len(q.submits) != 1 {
		t.Fatalf("adopted tcp submits = %d", len(q.submits))
	}
	spec := q.submits[0]
	if spec.RunAs != "" {
		t.Fatalf("adopted tcp run_as = %q, want empty/agent identity", spec.RunAs)
	}
	if spec.Database == nil || spec.Database.DumpBin != dump || spec.Database.ImportBin != imp {
		t.Fatalf("adopted tcp payload = %+v, want package tools", spec.Database)
	}
}
