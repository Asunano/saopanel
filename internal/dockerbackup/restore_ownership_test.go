package dockerbackup

// Ownership tests: the default is the bundle's own uid/gid, an override wins,
// and a skipped volume is never touched. They need root because that is what the
// agent runs as; an unprivileged run skips them.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"saopanel/pkg/protocol"
)

func TestRestoreBindOwnershipDefaultIsManifest(t *testing.T) {
	fixture := newOptionsFixture(t)
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle, RestoreOptions{})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	dir := fixture.projectDir()
	wantOwner(t, filepath.Join(dir, "data"), bindOwnerUID, bindOwnerGID)
	wantOwner(t, filepath.Join(dir, "data", "hello.txt"), bindOwnerUID, bindOwnerGID)
	record := findOwnership(result.Ownership, "bind", "./data")
	if record == nil || record.Source != "manifest" || record.UID == nil ||
		*record.UID != bindOwnerUID || record.GID == nil || *record.GID != bindOwnerGID {
		t.Fatalf("ownership = %+v", result.Ownership)
	}
}

func TestRestoreVolumeOwnershipDefaultIsArchive(t *testing.T) {
	fixture := newOptionsFixture(t)
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle, RestoreOptions{})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	mountpoint := fixture.docker.volumes["demo_dbdata"].Mountpoint
	wantOwner(t, mountpoint, 0, 0)
	wantOwner(t, filepath.Join(mountpoint, "db.txt"), volOwnerUID, volOwnerGID)
	record := findOwnership(result.Ownership, "volume", "demo_dbdata")
	if record == nil || record.Source != "manifest" || record.UID != nil {
		t.Fatalf("ownership = %+v", result.Ownership)
	}
}

func TestRestoreOwnershipGlobalOverride(t *testing.T) {
	fixture := newOptionsFixture(t)
	uid, gid := 2000, 2000
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle,
		RestoreOptions{UID: &uid, GID: &gid})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	dir := fixture.projectDir()
	wantOwner(t, filepath.Join(dir, "data", "hello.txt"), uid, gid)
	mountpoint := fixture.docker.volumes["demo_dbdata"].Mountpoint
	wantOwner(t, mountpoint, uid, gid)
	wantOwner(t, filepath.Join(mountpoint, "db.txt"), uid, gid)
	for _, record := range result.Ownership {
		if record.Source != "global" || record.UID == nil || *record.UID != uid {
			t.Fatalf("ownership = %+v", result.Ownership)
		}
	}
}

func TestRestoreOwnershipPerTarget(t *testing.T) {
	fixture := newOptionsFixture(t)
	bindUID, volumeGID := 2100, 2200
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle,
		RestoreOptions{
			BindOwnership: []protocol.DockerBackupPathOwnership{{Name: "data", UID: &bindUID}},
			VolumeOwnership: []protocol.DockerBackupPathOwnership{
				{Name: "demo_dbdata", GID: &volumeGID}},
		})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	dir := fixture.projectDir()
	wantOwner(t, filepath.Join(dir, "data", "hello.txt"), bindUID, bindOwnerGID)
	mountpoint := fixture.docker.volumes["demo_dbdata"].Mountpoint
	wantOwner(t, filepath.Join(mountpoint, "db.txt"), volOwnerUID, volumeGID)
	if record := findOwnership(result.Ownership, "bind", "./data"); record == nil ||
		record.Source != "bind_ownership" {
		t.Fatalf("bind ownership = %+v", result.Ownership)
	}
	if record := findOwnership(result.Ownership, "volume", "demo_dbdata"); record == nil ||
		record.Source != "volume_ownership" {
		t.Fatalf("volume ownership = %+v", result.Ownership)
	}
}

func TestRestoreOwnershipRejectsUnknownTarget(t *testing.T) {
	fixture := newOptionsFixture(t)
	uid := 3000
	for _, opt := range []RestoreOptions{
		{BindOwnership: []protocol.DockerBackupPathOwnership{{Name: "./nope", UID: &uid}}},
		{VolumeOwnership: []protocol.DockerBackupPathOwnership{{Name: "demo_nope", UID: &uid}}},
	} {
		_, err := fixture.restorer.Restore(context.Background(), fixture.bundle, opt)
		if !isInvalid(err) {
			t.Fatalf("error = %v", err)
		}
	}
	negative := -1
	_, err := fixture.restorer.Restore(context.Background(), fixture.bundle,
		RestoreOptions{UID: &negative})
	if !isInvalid(err) {
		t.Fatalf("negative uid error = %v", err)
	}
}

func TestRestoreSkipDoesNotChownExistingVolume(t *testing.T) {
	fixture := newOptionsFixture(t)
	existing := filepath.Join(t.TempDir(), "existing-volume")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(existing, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Lchown(keep, 4242, 4242); err != nil {
		t.Fatal(err)
	}
	fixture.docker.volumes["demo_dbdata"] = protocol.DockerVolume{
		Name: "demo_dbdata", Driver: "local", Mountpoint: existing,
	}
	uid := 2000
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle,
		RestoreOptions{VolumePolicy: protocol.DockerBackupVolumeSkip, UID: &uid})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	wantOwner(t, keep, 4242, 4242)
	if record := findOwnership(result.Ownership, "volume", "demo_dbdata"); record != nil {
		t.Fatalf("a skipped volume recorded ownership: %+v", record)
	}
	if len(result.Volumes) != 1 || result.Volumes[0].Action != "skipped" {
		t.Fatalf("volumes = %+v", result.Volumes)
	}
}

func TestChownTreeNeverFollowsLinks(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	changed, skipped, err := chownTree([]string{root}, 3000, 3000)
	if err != nil {
		t.Fatalf("chownTree: %v", err)
	}
	if skipped != 0 || changed < 2 {
		t.Fatalf("changed=%d skipped=%d", changed, skipped)
	}
	wantOwner(t, filepath.Join(root, "file.txt"), 3000, 3000)
	wantOwner(t, outside, 0, 0)
	if target, readErr := os.Readlink(link); readErr != nil || target != outside {
		t.Fatalf("link = %q err=%v", target, readErr)
	}
}

func findOwnership(records []protocol.DockerBackupRestoreOwnership, kind,
	name string) *protocol.DockerBackupRestoreOwnership {
	for i := range records {
		if records[i].Kind == kind && records[i].Name == name {
			return &records[i]
		}
	}
	return nil
}
