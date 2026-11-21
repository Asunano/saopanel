package agentcore

// The agent's half of M3 S2: what is on disk, and what happens to a site's
// configuration when the site is deleted.
//
// The trash is the interesting part. A delete that removes the file and stops
// there leaves a panel that says the site exists and an nginx that does not
// serve it. A delete that removes the file and cannot put it back is worse:
// the operator's configuration is gone and the only copy is whatever the
// panel happened to have in memory.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeSiteConf puts a configuration file where the manager expects it.
func writeSiteConf(t *testing.T, m *SiteManager, id, conf string) string {
	t.Helper()
	if err := os.MkdirAll(m.opts.ConfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(m.opts.ConfDir, id+".conf")
	if err := os.WriteFile(path, []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// digestOf is the sha256 of a string, the same way the agent computes it.
func digestOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// TestStatReportsWhatIsOnDisk: the panel asks the node what the file says,
// because the panel may not be on that machine.
func TestStatReportsWhatIsOnDisk(t *testing.T) {
	m, fake, _ := newTestSite(t)
	conf := "server {\n    listen 80;\n}\n"
	path := writeSiteConf(t, m, "blog", conf)

	res := m.Stat("blog")
	if !res.OK {
		t.Fatalf("stat failed: %+v", res)
	}
	if !res.Exists {
		t.Fatal("the file exists but stat says it does not")
	}
	if res.SHA256 != digestOf(conf) {
		t.Fatalf("sha256 = %q, want %q", res.SHA256, digestOf(conf))
	}
	if res.Size != int64(len(conf)) {
		t.Fatalf("size = %d, want %d", res.Size, len(conf))
	}
	if res.ConfigPath != path {
		t.Fatalf("config path = %q, want %q", res.ConfigPath, path)
	}
	// A read must not touch nginx. The whole point of stat is to answer a
	// question without changing anything.
	if len(fake.calls) != 0 {
		t.Fatalf("stat ran nginx: %v", fake.calls)
	}
}

// TestStatOnAMissingFile: "there is no file" is an answer, not an error. The
// crash-recovery routine has to be able to tell the two apart.
func TestStatOnAMissingFile(t *testing.T) {
	m, _, _ := newTestSite(t)
	res := m.Stat("blog")
	if !res.OK {
		t.Fatalf("stat failed: %+v", res)
	}
	if res.Exists {
		t.Fatal("stat says a file exists where there is none")
	}
	if res.SHA256 != "" {
		t.Fatalf("sha256 = %q, want empty", res.SHA256)
	}
}

// TestArchiveMovesTheFileAndReloads: the file goes to the trash and nginx
// stops serving the site.
func TestArchiveMovesTheFileAndReloads(t *testing.T) {
	m, fake, _ := newTestSite(t)
	conf := "server {\n    listen 80;\n}\n"
	path := writeSiteConf(t, m, "blog", conf)

	res := m.Archive(context.Background(), "blog")
	if !res.OK {
		t.Fatalf("archive failed: %+v", res)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the site file is still there: %v", err)
	}
	if res.TrashPath == "" {
		t.Fatal("no trash path was reported")
	}
	trashed, err := os.ReadFile(res.TrashPath)
	if err != nil {
		t.Fatalf("the trash file: %v", err)
	}
	if string(trashed) != conf {
		t.Fatalf("trash holds %q, want %q", trashed, conf)
	}
	if !fake.reloaded() {
		t.Fatalf("nginx was not reloaded: %v", fake.calls)
	}
}

// TestArchiveRestoresTheFileWhenNginxRefusesIt: the file goes back where it
// came from and nginx is told again. A site that was serving before the
// delete must still be serving after it.
func TestArchiveRestoresTheFileWhenNginxRefusesIt(t *testing.T) {
	m, fake, _ := newTestSite(t)
	conf := "server {\n    listen 80;\n}\n"
	path := writeSiteConf(t, m, "blog", conf)
	fake.failTest = 1 // the first -t fails

	res := m.Archive(context.Background(), "blog")
	if res.OK {
		t.Fatalf("archive succeeded although nginx refused it: %+v", res)
	}
	if res.Code != "nginx_test_failed" {
		t.Fatalf("code = %q, want nginx_test_failed", res.Code)
	}
	if !res.Restored {
		t.Fatal("the file was not put back")
	}
	back, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the site file: %v", err)
	}
	if string(back) != conf {
		t.Fatalf("the file came back as %q, want %q", back, conf)
	}
	// The site is serving again, so nginx was told a second time.
	reloads := 0
	for _, c := range fake.calls {
		if len(c) == 2 && c[0] == "-s" && c[1] == "reload" {
			reloads++
		}
	}
	if reloads < 1 {
		t.Fatalf("nginx was not reloaded after the restore: %v", fake.calls)
	}
}

// TestArchiveKeepsTheWebRoot: the directory is the operator's data. The
// panel does not delete it, and the agent does not either.
func TestArchiveKeepsTheWebRoot(t *testing.T) {
	m, _, dir := newTestSite(t)
	root := filepath.Join(dir, "www", "blog")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeSiteConf(t, m, "blog", "server {}\n")

	if arc := m.Archive(context.Background(), "blog"); !arc.OK {
		t.Fatalf("archive: %+v", arc)
	}
	body, err := os.ReadFile(filepath.Join(root, "index.html"))
	if err != nil {
		t.Fatalf("the web root was touched: %v", err)
	}
	if string(body) != "mine" {
		t.Fatalf("the file in the web root changed to %q", body)
	}
}

// TestUnarchivePutsTheFileBack: this is what the panel calls when the row
// deletion failed after the archive succeeded. The site has to serve again.
func TestUnarchivePutsTheFileBack(t *testing.T) {
	m, _, _ := newTestSite(t)
	conf := "server {\n    listen 80;\n}\n"
	path := writeSiteConf(t, m, "blog", conf)

	if arc := m.Archive(context.Background(), "blog"); !arc.OK {
		t.Fatalf("archive: %+v", arc)
	}
	res := m.Unarchive(context.Background(), "blog")
	if !res.OK {
		t.Fatalf("unarchive failed: %+v", res)
	}
	back, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the site file: %v", err)
	}
	if string(back) != conf {
		t.Fatalf("the file came back as %q, want %q", back, conf)
	}
	// The trash copy stays: whether the deletion happened is the panel's
	// decision, and a copy that vanished would make a failed deletion
	// unrecoverable.
	if _, err := os.Stat(res.TrashPath); err != nil {
		t.Fatalf("the trash copy is gone: %v", err)
	}
}

// TestUnarchiveOnAnEmptyTrash: there is nothing to put back, and the answer
// says so rather than pretending it worked.
func TestUnarchiveOnAnEmptyTrash(t *testing.T) {
	m, _, _ := newTestSite(t)
	res := m.Unarchive(context.Background(), "blog")
	if res.OK {
		t.Fatalf("unarchive succeeded with an empty trash: %+v", res)
	}
	if res.Code != "trash_not_found" {
		t.Fatalf("code = %q, want trash_not_found", res.Code)
	}
}

// TestPurgeTrashRemovesTheFileAndNothingElse: the configuration goes, the
// web root stays.
func TestPurgeTrashRemovesTheFileAndNothingElse(t *testing.T) {
	m, _, dir := newTestSite(t)
	root := filepath.Join(dir, "www", "blog")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSiteConf(t, m, "blog", "server {}\n")

	arc := m.Archive(context.Background(), "blog")
	if !arc.OK {
		t.Fatalf("archive failed: %+v", arc)
	}
	res := m.PurgeTrash(context.Background(), "blog")
	if !res.OK {
		t.Fatalf("purge failed: %+v", res)
	}
	if !res.Purged {
		t.Fatal("purge says nothing was removed")
	}
	if _, err := os.Stat(arc.TrashPath); !os.IsNotExist(err) {
		t.Fatalf("the trashed file is still there: %v", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("the web root was removed: %v", err)
	}
}

// TestPurgeTrashOnNothing: purging an empty trash is already the desired
// state.
func TestPurgeTrashOnNothing(t *testing.T) {
	m, _, _ := newTestSite(t)
	res := m.PurgeTrash(context.Background(), "blog")
	if !res.OK {
		t.Fatalf("purge failed: %+v", res)
	}
	if res.Purged {
		t.Fatal("purge claims it removed something from an empty trash")
	}
}

// TestApplyReportsTheDigest: the panel records the version's identity, and it
// can only learn it from the node.
func TestApplyReportsTheDigest(t *testing.T) {
	m, _, dir := newTestSite(t)
	conf := "server {\n    listen 80;\n}\n"
	res := m.Apply(context.Background(), SiteApplyRequest{
		ID: "blog", Conf: conf, Root: filepath.Join(dir, "www", "blog")})
	if !res.OK {
		t.Fatalf("apply failed: %+v", res)
	}
	if res.SHA256 != digestOf(conf) {
		t.Fatalf("sha256 = %q, want %q", res.SHA256, digestOf(conf))
	}
}

// TestArchiveOnAMissingFile: a site whose file is already gone is already
// archived.
func TestArchiveOnAMissingFile(t *testing.T) {
	m, _, _ := newTestSite(t)
	res := m.Archive(context.Background(), "blog")
	if !res.OK {
		t.Fatalf("archive failed: %+v", res)
	}
	if res.TrashPath != "" {
		t.Fatalf("a trash path was reported for a file that was never there: %q", res.TrashPath)
	}
}

// TestBadSiteIDsAreRefused: the id becomes a path, so it has to be checked
// before it is used as one.
func TestBadSiteIDsAreRefused(t *testing.T) {
	m, _, _ := newTestSite(t)
	for _, id := range []string{"../etc/passwd", "A B", ""} {
		if res := m.Stat(id); res.Code != "args_invalid" {
			t.Fatalf("stat(%q) = %+v, want args_invalid", id, res)
		}
		if res := m.Archive(context.Background(), id); res.Code != "args_invalid" {
			t.Fatalf("archive(%q) = %+v, want args_invalid", id, res)
		}
		if res := m.Unarchive(context.Background(), id); res.Code != "args_invalid" {
			t.Fatalf("unarchive(%q) = %+v, want args_invalid", id, res)
		}
		if res := m.PurgeTrash(context.Background(), id); res.Code != "args_invalid" {
			t.Fatalf("purge(%q) = %+v, want args_invalid", id, res)
		}
	}
}

// TestMoveFileFailsWithoutLosingTheOriginal: a copy that fails leaves the
// file where it was. Losing it is the one failure that cannot be recovered
// from.
func TestMoveFileFailsWithoutLosingTheOriginal(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "a.conf")
	if err := os.WriteFile(from, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A destination inside a file that is not a directory cannot be created.
	to := filepath.Join(from, "nested.conf")
	if err := moveFile(from, to); err == nil {
		t.Fatal("the move succeeded into a path that cannot exist")
	}
	body, err := os.ReadFile(from)
	if err != nil {
		t.Fatalf("the original is gone: %v", err)
	}
	if string(body) != "keep me" {
		t.Fatalf("the original changed to %q", body)
	}
}

// TestMoveFileMovesTheBytes: the ordinary case, on one filesystem.
func TestMoveFileMovesTheBytes(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "a.conf")
	to := filepath.Join(dir, "b.conf")
	if err := os.WriteFile(from, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := moveFile(from, to); err != nil {
		t.Fatalf("move: %v", err)
	}
	body, err := os.ReadFile(to)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "payload" {
		t.Fatalf("the moved file holds %q", body)
	}
	if _, err := os.Stat(from); !os.IsNotExist(err) {
		t.Fatalf("the original is still there: %v", err)
	}
}

// TestLatestTrashFilePicksTheNewest: two archives of one site, and the newer
// one is the one to restore.
func TestLatestTrashFilePicksTheNewest(t *testing.T) {
	m, _, _ := newTestSite(t)
	if err := ensureTrashDir(m.opts.TrashDir); err != nil {
		t.Fatal(err)
	}
	older := trashPath(m.opts.TrashDir, "blog", time.Unix(1000, 0))
	newer := trashPath(m.opts.TrashDir, "blog", time.Unix(2000, 0))
	for _, p := range []string{older, newer} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := m.latestTrashFile("blog")
	if err != nil {
		t.Fatalf("latest: %v", err)
	}
	if !strings.HasSuffix(got, "blog.2000000000000.conf") {
		t.Fatalf("latest = %q, want the newer one", got)
	}
}

// TestLatestTrashFileOnAnEmptyTrash: there is no file, and the error says so
// rather than returning an empty path.
func TestLatestTrashFileOnAnEmptyTrash(t *testing.T) {
	m, _, _ := newTestSite(t)
	if _, err := m.latestTrashFile("blog"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("err = %v, want os.ErrNotExist", err)
	}
}
