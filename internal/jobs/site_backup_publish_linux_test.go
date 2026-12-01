//go:build linux

package jobs

import (
	"context"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"saopanel/pkg/protocol"
)

// TestSiteBackupPublishesArchiveToPanel reproduces the multi-user deployment:
// the job child runs as root and the panel runs as the service account. A
// restore opens the archive in the panel process, so the root-owned 0600 file
// has to be handed over (owner, not group read) or restore always fails with
// permission denied.
func TestSiteBackupPublishesArchiveToPanel(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("the job child only chowns when it runs as root")
	}
	account, err := user.Lookup(RunAsService)
	if err != nil {
		t.Skipf("service account %q is absent: %v", RunAsService, err)
	}
	wantUID, err := strconv.Atoi(account.Uid)
	if err != nil {
		t.Fatalf("service account uid: %v", err)
	}

	siteRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(siteRoot, "index.html"), []byte("<h1>hi</h1>"), 0o644); err != nil {
		t.Fatalf("write site file: %v", err)
	}
	archive := filepath.Join(t.TempDir(), "b1.tar.gz")
	spec := Spec{Kind: KindSiteBackup, Backup: &protocol.BackupRun{
		ID: "b1", SiteID: "blog", SiteJSON: `{"id":"blog","name":"blog"}`,
		Conf: "server { listen 80; }", Root: siteRoot, Archive: archive,
	}}
	if err := siteBackup(context.Background(), spec, func(int, string) {}, io.Discard); err != nil {
		t.Fatalf("siteBackup: %v", err)
	}
	info, err := os.Stat(archive)
	if err != nil {
		t.Fatalf("stat archive: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("archive mode = %o, want 600", mode)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("no stat_t for %s", archive)
	}
	if int(stat.Uid) != wantUID {
		t.Fatalf("archive uid = %d, want %d (%s)", stat.Uid, wantUID, RunAsService)
	}
}
