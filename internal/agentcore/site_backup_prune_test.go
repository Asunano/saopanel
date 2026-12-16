package agentcore

// P3c tests for the create-time retention prune.
//
// The handler path is tested through eight real POSTs, so the rows and archives
// are exactly the ones the API wrote and the eighth create is the one that must
// retire the first. The prune function is also tested alone with directly
// inserted rows, where keep=0, a negative keep, a missing archive and an archive
// that cannot be unlinked are cheap to arrange and do not need seven tar.gz
// files to set up.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

// siteBackupPruneFixture is the backup fixture plus the prune tests' helpers.
type siteBackupPruneFixture struct {
	*siteBackupFixture
}

func newSiteBackupPruneFixture(t *testing.T) *siteBackupPruneFixture {
	t.Helper()
	return &siteBackupPruneFixture{siteBackupFixture: newSiteBackupFixture(t)}
}

func (fx *siteBackupPruneFixture) repo() *siterepo.Repo {
	return siterepo.New(fx.db.SQL(), fx.s.agent.NodeID(), fx.s.now)
}

// seedPruneBackups inserts n ready rows one minute apart. pathAt may be nil,
// which leaves the row path empty so a prune skips the unlink entirely.
func (fx *siteBackupPruneFixture) seedPruneBackups(t *testing.T, siteID string, n int,
	pathAt func(int) string) []siterepo.Backup {
	t.Helper()
	repo := fx.repo()
	out := make([]siterepo.Backup, n)
	for i := 0; i < n; i++ {
		b := siterepo.Backup{
			ID: fmt.Sprintf("bak_prune_%02d", i), SiteID: siteID,
			State: siterepo.BackupReady,
			// Distinct created_at values make "oldest" unambiguous; ids are
			// deliberately ascending too, but the sort key is the timestamp.
			CreatedAt: apiTestNow.Add(time.Duration(i) * time.Minute),
		}
		if pathAt != nil {
			b.Path = pathAt(i)
		}
		if err := repo.InsertBackup(context.Background(), b); err != nil {
			t.Fatalf("seed backup %d: %v", i, err)
		}
		out[i] = b
	}
	return out
}

// pruneLiveIDs reads the catalogue's live rows newest first, using the same
// filter the prune must use.
func (fx *siteBackupPruneFixture) pruneLiveIDs(t *testing.T, siteID string) []string {
	t.Helper()
	rows, err := fx.db.SQL().Query(`SELECT id FROM sp_site_backups
		WHERE site_id = ? AND state <> ? AND deleted_at IS NULL
		ORDER BY created_at DESC, id DESC`, siteID, siterepo.BackupDeleted)
	if err != nil {
		t.Fatalf("live backups of %s: %v", siteID, err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan live backup: %v", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("live backups of %s: %v", siteID, err)
	}
	return ids
}

func (fx *siteBackupPruneFixture) pruneRow(t *testing.T, id string) siterepo.Backup {
	t.Helper()
	row, err := fx.repo().GetBackup(context.Background(), id)
	if err != nil {
		t.Fatalf("backup row %s: %v", id, err)
	}
	return row
}

// TestAPISiteBackupCreatePrunesOldest is the whole path: eight creates leave
// seven live rows, the first is retired with its archive gone, and a second
// prune is a no-op because retired rows are already outside the count.
func TestAPISiteBackupCreatePrunesOldest(t *testing.T) {
	fx := newSiteBackupPruneFixture(t)
	fx.createBlog(t)
	at := apiTestNow
	fx.s.now = func() time.Time { return at }

	backups := make([]agentapi.SiteBackup, siteBackupKeep+1)
	for i := range backups {
		rec := fx.doBackup(t, "blog")
		if rec.Code != http.StatusCreated {
			t.Fatalf("backup %d status = %d, want 201 (%s)", i, rec.Code, rec.Body)
		}
		backups[i] = dataAs[siteBackupCreateResult](t, envelopeOf(t, rec)).Backup
		if i == 0 {
			if _, err := os.Stat(backups[i].Path); err != nil {
				t.Fatalf("first archive missing before prune: %v", err)
			}
		}
		at = at.Add(time.Minute)
	}

	live := fx.pruneLiveIDs(t, "blog")
	if len(live) != siteBackupKeep {
		t.Fatalf("live backups = %d, want %d", len(live), siteBackupKeep)
	}
	for i := 0; i < len(live); i++ {
		want := backups[len(backups)-1-i].ID
		if live[i] != want {
			t.Fatalf("live[%d] = %q, want %q (newest first)", i, live[i], want)
		}
	}
	oldest := fx.pruneRow(t, backups[0].ID)
	if oldest.State != siterepo.BackupDeleted || oldest.DeletedAt == nil {
		t.Fatalf("oldest state/deleted = %q/%v, want deleted and stamped",
			oldest.State, oldest.DeletedAt)
	}
	if _, err := os.Stat(backups[0].Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("oldest archive still exists or stat failed: %v", err)
	}
	for _, b := range backups[1:] {
		if _, err := os.Stat(b.Path); err != nil {
			t.Fatalf("kept archive %s: %v", b.ID, err)
		}
	}
	if n, err := fx.s.pruneSiteBackups(context.Background(), fx.repo(), "blog",
		siteBackupKeep); n != 0 || err != nil {
		t.Fatalf("second prune = %d, %v; retired rows must not count against keep", n, err)
	}
}

// TestAPISiteBackupPruneKeepDefault pins that 0 and negative keep mean seven,
// not "delete everything".
func TestAPISiteBackupPruneKeepDefault(t *testing.T) {
	for _, keep := range []int{0, -1, -siteBackupKeep} {
		t.Run(strconv.Itoa(keep), func(t *testing.T) {
			fx := newSiteBackupPruneFixture(t)
			seeded := fx.seedPruneBackups(t, "blog", siteBackupKeep+1, nil)
			n, err := fx.s.pruneSiteBackups(context.Background(), fx.repo(), "blog", keep)
			if err != nil {
				t.Fatalf("prune: %v", err)
			}
			if n != 1 {
				t.Fatalf("pruned = %d, want 1", n)
			}
			live := fx.pruneLiveIDs(t, "blog")
			if len(live) != siteBackupKeep || live[0] != seeded[siteBackupKeep].ID {
				t.Fatalf("live = %v, want the newest %d", live, siteBackupKeep)
			}
			if row := fx.pruneRow(t, seeded[0].ID); row.State != siterepo.BackupDeleted ||
				row.DeletedAt == nil {
				t.Fatalf("oldest state/deleted = %q/%v", row.State, row.DeletedAt)
			}
		})
	}
}

// TestAPISiteBackupPruneArchiveFailureStillRetires is the degradation: a
// directory where a file used to be cannot be unlinked, but the row is already
// retired, the call reports no error and the operator gets a warning.
func TestAPISiteBackupPruneArchiveFailureStillRetires(t *testing.T) {
	fx := newSiteBackupPruneFixture(t)
	stuck := filepath.Join(t.TempDir(), "stuck")
	if err := os.MkdirAll(stuck, 0o700); err != nil {
		t.Fatalf("mkdir stuck archive: %v", err)
	}
	if err := os.WriteFile(filepath.Join(stuck, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write stuck archive: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing.tar.gz")
	seeded := fx.seedPruneBackups(t, "blog", siteBackupKeep+1, func(i int) string {
		if i == 0 {
			return stuck
		}
		return missing
	})
	var logs bytes.Buffer
	fx.s.log = slog.New(slog.NewTextHandler(&logs, nil))

	n, err := fx.s.pruneSiteBackups(context.Background(), fx.repo(), "blog", siteBackupKeep)
	if err != nil || n != 1 {
		t.Fatalf("prune = %d, %v; unlink failure must not be an error", n, err)
	}
	if row := fx.pruneRow(t, seeded[0].ID); row.State != siterepo.BackupDeleted ||
		row.DeletedAt == nil {
		t.Fatalf("oldest state/deleted = %q/%v, want deleted and stamped",
			row.State, row.DeletedAt)
	}
	if _, err := os.Stat(filepath.Join(stuck, "keep")); err != nil {
		t.Fatalf("stuck archive was removed despite the expected unlink failure: %v", err)
	}
	got := logs.String()
	if !strings.Contains(got, "left an archive") || !strings.Contains(got, seeded[0].ID) {
		t.Fatalf("warning log = %q, want the unlink failure and backup id", got)
	}
	if live := fx.pruneLiveIDs(t, "blog"); len(live) != siteBackupKeep {
		t.Fatalf("live backups = %d, want %d", len(live), siteBackupKeep)
	}
}

// TestAPISiteBackupPruneNoBackups is the empty catalogue: nothing to list,
// nothing to delete, and no error.
func TestAPISiteBackupPruneNoBackups(t *testing.T) {
	fx := newSiteBackupPruneFixture(t)
	n, err := fx.s.pruneSiteBackups(context.Background(), fx.repo(), "blog", siteBackupKeep)
	if n != 0 || err != nil {
		t.Fatalf("prune = %d, %v; want a no-op", n, err)
	}
	if live := fx.pruneLiveIDs(t, "blog"); len(live) != 0 {
		t.Fatalf("live backups = %v, want none", live)
	}
}
