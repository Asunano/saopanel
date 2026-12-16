package jobs

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	bkp "saopanel/internal/backup"
	"saopanel/pkg/protocol"
)

// TestSiteBackupRecordsJobNode: the archive manifest must name the node the job
// was queued for. It used to be the "local" literal, which after P1-6 is not a
// node id at all: a restore reads the manifest to find where the files came
// from, and "local" would point at a node that does not exist.
func TestSiteBackupRecordsJobNode(t *testing.T) {
	siteRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(siteRoot, "index.html"), []byte("<h1>hi</h1>"), 0o644); err != nil {
		t.Fatalf("write site file: %v", err)
	}
	archive := filepath.Join(t.TempDir(), "b1.tar.gz")
	spec := Spec{Kind: KindSiteBackup, Node: "node-1", Backup: &protocol.BackupRun{
		ID: "b1", SiteID: "blog", SiteJSON: `{"id":"blog","name":"blog"}`,
		Conf: "server { listen 80; }", Root: siteRoot, Archive: archive,
	}}
	if err := siteBackup(context.Background(), spec, func(int, string) {}, io.Discard); err != nil {
		t.Fatalf("siteBackup: %v", err)
	}
	manifest, err := bkp.ReadSidecar(archive)
	if err != nil {
		t.Fatalf("read sidecar: %v", err)
	}
	if manifest.Node != "node-1" {
		t.Fatalf("manifest node = %q, want node-1", manifest.Node)
	}
}
