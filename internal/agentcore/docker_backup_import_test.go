package agentcore

// P12-3 session tests: ordering, hash verification, the validator hand-off,
// and cancel/claim transitions. The verifier is a seam here; the real archive
// validation is covered by internal/dockerbackup's round-trip tests.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/dockerbackup"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

func newImportManagerFixture(t *testing.T) (*backupImportManager, *int) {
	t.Helper()
	verifications := 0
	manager := newBackupImportManager(filepath.Join(t.TempDir(), "imports"),
		func(_ context.Context, archive, dest, password string) (dockerbackup.Bundle, error) {
			verifications++
			if password == "wrong" {
				return dockerbackup.Bundle{}, dockerctl.Coded(
					protocol.CodeDockerBackupEncrypted, "密码错误或加密归档已损坏")
			}
			return dockerbackup.Bundle{
				Archive: archive, ExtractDir: dest, Bytes: 1,
				Manifest: protocol.DockerBackupManifest{
					Format: protocol.DockerBackupFormatV1, Project: "demo",
					Source: protocol.DockerBackupSource{Arch: "amd64"},
				},
			}, nil
		}, dockerbackup.DefaultLimits())
	manager.now = func() time.Time { return time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC) }
	return manager, &verifications
}

func startImport(t *testing.T, manager *backupImportManager, size int64,
	sum string) string {
	t.Helper()
	out, err := manager.Create(agentapi.DockerBackupImportInitRequest{
		Filename: "demo-backup.tar.gz", Size: size, SHA256: sum,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return out.ImportID
}

func TestBackupImportSessionHappyPath(t *testing.T) {
	manager, verifications := newImportManagerFixture(t)
	body := bytes.Repeat([]byte("a"), 1024)
	sum := sha256.Sum256(body)
	id := startImport(t, manager, int64(len(body)), hex.EncodeToString(sum[:]))
	out, err := manager.AppendChunk(id, 0, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("AppendChunk: %v", err)
	}
	if !out.Complete || out.ReceivedBytes != int64(len(body)) {
		t.Fatalf("chunk result = %+v", out)
	}
	status, err := manager.Complete(context.Background(), id, "")
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if status.State != protocol.DockerBackupImportReady || status.Manifest == nil ||
		status.Manifest.Project != "demo" {
		t.Fatalf("status = %+v", status)
	}
	if *verifications != 1 {
		t.Fatalf("verifications = %d", *verifications)
	}
	bundle, err := manager.Claim(id)
	if err != nil || bundle.Manifest.Project != "demo" {
		t.Fatalf("Claim = %+v err=%v", bundle, err)
	}
	if _, err := manager.Claim(id); err == nil {
		t.Fatal("a session was claimed twice")
	}
	manager.Finish(id, protocol.DockerBackupRestoreResult{Project: "demo"}, nil)
	final, err := manager.Status(id)
	if err != nil || final.State != protocol.DockerBackupImportDone ||
		final.Restore == nil || final.Restore.Project != "demo" {
		t.Fatalf("final = %+v err=%v", final, err)
	}
}

func TestBackupImportChunkOrdering(t *testing.T) {
	manager, _ := newImportManagerFixture(t)
	size := int64(9 << 20)
	id := startImport(t, manager, size, "")
	if _, err := manager.AppendChunk(id, 1, bytes.NewReader([]byte("x"))); !errors.Is(err, errBackupImportOrder) {
		t.Fatalf("out-of-order error = %v", err)
	}
	if _, err := manager.AppendChunk(id, 0, bytes.NewReader(make([]byte, 8<<20))); err != nil {
		t.Fatalf("first chunk: %v", err)
	}
	if _, err := manager.AppendChunk(id, 2, bytes.NewReader([]byte("x"))); !errors.Is(err, errBackupImportIndex) {
		t.Fatalf("out-of-range error = %v", err)
	}
	if _, err := manager.AppendChunk(id, 1, bytes.NewReader(make([]byte, 1<<20))); err != nil {
		t.Fatalf("second chunk: %v", err)
	}
}

func TestBackupImportHashMismatchFails(t *testing.T) {
	manager, verifications := newImportManagerFixture(t)
	body := []byte("payload")
	id := startImport(t, manager, int64(len(body)), hex.EncodeToString(make([]byte, 32)))
	if _, err := manager.AppendChunk(id, 0, bytes.NewReader(body)); err != nil {
		t.Fatalf("AppendChunk: %v", err)
	}
	if _, err := manager.Complete(context.Background(), id, ""); !errors.Is(err, errBackupImportHash) {
		t.Fatalf("error = %v", err)
	}
	status, err := manager.Status(id)
	if err != nil || status.State != protocol.DockerBackupImportFailed || status.Error == "" {
		t.Fatalf("status = %+v err=%v", status, err)
	}
	if *verifications != 0 {
		t.Fatal("the verifier ran on a hash mismatch")
	}
	if _, err := manager.Claim(id); err == nil {
		t.Fatal("a failed session was claimable")
	}
}

func TestBackupImportVerifierFailureAndCancel(t *testing.T) {
	manager, _ := newImportManagerFixture(t)
	body := []byte("payload")
	id := startImport(t, manager, int64(len(body)), "")
	if _, err := manager.AppendChunk(id, 0, bytes.NewReader(body)); err != nil {
		t.Fatalf("AppendChunk: %v", err)
	}
	if _, err := manager.Complete(context.Background(), id, "wrong"); dockerctl.CodeOf(err) !=
		protocol.CodeDockerBackupEncrypted {
		t.Fatalf("password error = %v", err)
	}
	status, err := manager.Status(id)
	if err != nil || status.State != protocol.DockerBackupImportOpen {
		t.Fatalf("a password retry must keep the session open: %+v err=%v", status, err)
	}
	if _, err := manager.Complete(context.Background(), id, "right"); err != nil {
		t.Fatalf("retry with the right password: %v", err)
	}
	cancelled, err := manager.Cancel(id)
	if err != nil || !cancelled.Cancelled {
		t.Fatalf("cancel = %+v err=%v", cancelled, err)
	}
	if _, err := manager.Status(id); err != nil {
		t.Fatalf("status after cancel: %v", err)
	}
}

func TestBackupImportRejectsBadMetadata(t *testing.T) {
	manager, _ := newImportManagerFixture(t)
	for _, req := range []agentapi.DockerBackupImportInitRequest{
		{Filename: "../x.tar.gz", Size: 1},
		{Filename: "x.zip", Size: 1},
		{Filename: "x.tar.gz", Size: 0},
		{Filename: "x.tar.gz", Size: 1, SHA256: "zz"},
	} {
		if _, err := manager.Create(req); err == nil {
			t.Fatalf("accepted %+v", req)
		}
	}
}

func TestBackupImportPurgeRemovesExpiredFiles(t *testing.T) {
	manager, _ := newImportManagerFixture(t)
	id := startImport(t, manager, 10, "")
	manager.mu.Lock()
	part := manager.sessions[id].PartPath
	manager.mu.Unlock()
	if err := os.WriteFile(part, []byte("1234567890"), 0o600); err != nil {
		t.Fatal(err)
	}
	manager.now = func() time.Time { return time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC) }
	if _, err := manager.Status(id); !errors.Is(err, errBackupImportNotFound) {
		t.Fatalf("expired session error = %v", err)
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatal("expired staging file survived the purge")
	}
}

// TestBackupImportSessionCapCountsLiveSessionsOnly: a finished session keeps
// its row so the status route can replay the outcome, but it no longer holds
// staging state and must not lock the node out of the next import until its
// TTL. An open or validated session still takes a slot.
func TestBackupImportSessionCapCountsLiveSessionsOnly(t *testing.T) {
	manager, _ := newImportManagerFixture(t)
	body := []byte("payload")
	open := startImport(t, manager, int64(len(body)), "")
	ready := startImport(t, manager, int64(len(body)), "")
	if _, err := manager.AppendChunk(ready, 0, bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Complete(context.Background(), ready, ""); err != nil {
		t.Fatal(err)
	}
	req := agentapi.DockerBackupImportInitRequest{Filename: "demo-backup.tar.gz", Size: 10}
	if _, err := manager.Create(req); dockerctl.CodeOf(err) != protocol.CodeDockerConflict {
		t.Fatalf("open + ready sessions did not fill the cap: %v", err)
	}
	bundle, err := manager.Claim(ready)
	if err != nil {
		t.Fatal(err)
	}
	manager.Finish(ready, protocol.DockerBackupRestoreResult{Project: bundle.Manifest.Project}, nil)
	if _, err := manager.Create(req); err != nil {
		t.Fatalf("a restored session still occupied a slot: %v", err)
	}
	if _, err := manager.Cancel(open); err != nil {
		t.Fatal(err)
	}
	// One slot is taken by the session created above; the cancelled one freed
	// the other, and no more than that.
	startImport(t, manager, 10, "")
	if _, err := manager.Create(req); dockerctl.CodeOf(err) != protocol.CodeDockerConflict {
		t.Fatalf("two live sessions did not fill the cap: %v", err)
	}
}

// TestBackupImportStagingSweptAtStartup: the node wiring removes what a
// crashed agent left in the staging directory, and only the three shapes a
// session owns: <id>.part, <id>.tar.gz and the <id>/ extraction tree.
func TestBackupImportStagingSweptAtStartup(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "docker", "imports")
	tree := filepath.Join(dir, importTestID)
	if err := os.MkdirAll(tree, 0o700); err != nil {
		t.Fatal(err)
	}
	orphans := []string{
		filepath.Join(dir, importTestID+".part"),
		filepath.Join(dir, importTestID+".tar.gz"),
		filepath.Join(tree, "manifest.json"),
	}
	kept := []string{
		filepath.Join(dir, "notes.txt"),
		filepath.Join(dir, "not-an-id.part"),
		filepath.Join(dir, "keep", "file"),
	}
	for _, path := range append(append([]string{}, orphans...), kept...) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("staged"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	newNodeBackupImportManager(root)
	for _, path := range orphans {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("orphan %s survived the startup sweep: %v", path, err)
		}
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Fatalf("extraction tree survived the startup sweep: %v", err)
	}
	for _, path := range kept {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("the sweep removed %s, which no session owns: %v", path, err)
		}
	}
}

// TestBackupImportStagingNotSweptAtRuntime: only the node wiring sweeps. A
// manager built at runtime, and a session's own operations, never delete a
// file they do not own.
func TestBackupImportStagingNotSweptAtRuntime(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(dir, importTestID+".part")
	if err := os.WriteFile(other, []byte("staged"), 0o600); err != nil {
		t.Fatal(err)
	}
	manager := newBackupImportManager(dir,
		func(context.Context, string, string, string) (dockerbackup.Bundle, error) {
			return dockerbackup.Bundle{}, nil
		}, dockerbackup.DefaultLimits())
	id := startImport(t, manager, 10, "")
	if _, err := manager.Cancel(id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("a runtime path removed a staging file: %v", err)
	}
}
