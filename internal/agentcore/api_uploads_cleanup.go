package agentcore

// The staging cleanup pass: expired sessions, crashed commits, orphan files.

import (
	"context"
	"os"
	"strings"
	"time"
)

// cleanupLoop is the periodic pass. It is started by uploadManager.start and
// ends when stopLoop closes the stop channel.
func (m *uploadManager) cleanupLoop() {
	defer close(m.done)
	ticker := time.NewTicker(uploadCleanupEvery)
	defer ticker.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
			m.purgeExpired(context.Background())
		}
	}
}

// recoverSessions runs before the listener serves. No request from a previous
// process can still be streaming, so every row and staging file is dead weight;
// deleting them now is cheaper and safer than waiting 24h for expiry.
func (m *uploadManager) recoverSessions() {
	ctx := context.Background()
	sessions, err := m.repo.DeleteAll(ctx)
	if err != nil {
		m.log.Warn("agent api: cannot clear upload sessions at startup", "err", err)
	}
	for _, s := range sessions {
		if temp, ok := m.safeTemp(s); ok {
			_ = os.Remove(temp)
		}
	}
	m.sweepOrphans(ctx)
}

// purgeExpired is one cleanup pass:
//  1. a commit that stopped updating its row for an hour returns to open, so a
//     crashed handler does not wedge the session;
//  2. expired open sessions are deleted and their staging files removed;
//  3. files no row references are removed once they are older than an hour,
//     which protects the create-file-then-insert window.
func (m *uploadManager) purgeExpired(ctx context.Context) {
	now := m.now().UTC()
	if n, err := m.repo.ResetStaleCompleting(ctx, now.Add(-uploadStaleComplete)); err != nil {
		m.log.Warn("agent api: cannot reset stale upload commits", "err", err)
	} else if n > 0 {
		m.log.Info("agent api: returned stale upload commits to open", "count", n)
	}
	expired, err := m.repo.ExpiredOpen(ctx, now, 128)
	if err != nil {
		m.log.Warn("agent api: cannot list expired upload sessions", "err", err)
	}
	removed := 0
	for _, s := range expired {
		unlock := m.lockSession(s.ID)
		deleted, err := m.repo.DeleteOpen(ctx, s.ID)
		if err != nil {
			m.log.Warn("agent api: cannot delete an expired upload session", "id", s.ID, "err", err)
			continue
		}
		if !deleted {
			unlock()
			continue // complete claimed the row first
		}
		if temp, ok := m.safeTemp(s); ok {
			_ = os.Remove(temp)
		}
		unlock()
		m.locks.Delete(s.ID)
		removed++
	}
	// A committed session is kept for one hour so a lost complete answer can be
	// replayed. After that the row is dead weight: the staging file is gone and
	// the target is the file.
	done, err := m.repo.ExpiredDone(ctx, now.Add(-uploadDoneRetention), 128)
	if err != nil {
		m.log.Warn("agent api: cannot list finished upload sessions", "err", err)
	}
	for _, s := range done {
		unlock := m.lockSession(s.ID)
		if _, err := m.repo.Finish(ctx, s.ID); err == nil {
			if temp, ok := m.safeTemp(s); ok {
				_ = os.Remove(temp)
			}
			m.locks.Delete(s.ID)
			removed++
		}
		unlock()
	}
	m.sweepOrphans(ctx)
	if removed > 0 {
		m.log.Info("agent api: removed expired upload sessions", "count", removed)
	}
}

// sweepOrphans removes staging files with no live row. Only the manager's own
// `<id>.part` names are touched, and only after uploadOrphanAge, so a file
// created just before its INSERT is never mistaken for garbage. The age uses
// the wall clock, not the session clock: file mtimes come from the kernel and
// a pinned test clock must not make every orphan look future-dated.
func (m *uploadManager) sweepOrphans(ctx context.Context) {
	now := time.Now()
	live, err := m.repo.TempPaths(ctx)
	if err != nil {
		m.log.Warn("agent api: cannot read live upload staging paths", "err", err)
		return
	}
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		m.log.Warn("agent api: cannot read the upload staging directory", "err", err)
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".part") {
			continue
		}
		full := m.dir + string(os.PathSeparator) + name
		if _, ok := live[full]; ok {
			continue
		}
		info, err := entry.Info()
		if err != nil || now.Sub(info.ModTime()) < uploadOrphanAge {
			continue
		}
		if err := os.Remove(full); err == nil {
			m.log.Debug("agent api: removed an orphan upload staging file", "name", name)
		}
	}
}
