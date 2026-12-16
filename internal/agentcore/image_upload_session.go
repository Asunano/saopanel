package agentcore

// Image upload commit, cancel and reclamation. The session lifecycle lives in
// image_upload.go; this file verifies the staged archive into the inbox and
// reclaims files a build/load never consumed.

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"saopanel/internal/core/uploadrepo"
	"saopanel/pkg/agentapi"
)

var errImageFileExists = errors.New("the inbox target already exists")

// complete verifies the staged archive into the inbox and returns its path.
// A done session replays its stored result: a lost 200 must not read as a
// failed transfer. A verification failure discards the session, because those
// bytes can never become the archive the caller declared.
func (m *imageUploadManager) complete(id string) (agentapi.ImageUploadResult, error) {
	sess, err := m.lookup(id)
	if err != nil {
		return agentapi.ImageUploadResult{}, err
	}
	sess.mu.Lock()
	if sess.State == imageUploadStateDone && sess.Result != nil {
		out := *sess.Result
		sess.mu.Unlock()
		return out, nil
	}
	if sess.State != imageUploadStateOpen {
		sess.mu.Unlock()
		return agentapi.ImageUploadResult{}, uploadrepo.ErrConflict
	}
	if !m.now().UTC().Before(sess.ExpiresAt) {
		sess.mu.Unlock()
		return agentapi.ImageUploadResult{}, uploadrepo.ErrExpired
	}
	out, err := m.commitLocked(sess)
	sess.mu.Unlock()
	if err != nil {
		sess.mu.Lock()
		sess.markDeleted()
		sess.mu.Unlock()
		m.forget(id, sess)
		return agentapi.ImageUploadResult{}, err
	}
	return out, nil
}

// commitLocked is size + hash + link into the inbox. The caller holds the
// session lock. Link, not Rename, is what makes an existing random target an
// error instead of a silent replacement.
func (m *imageUploadManager) commitLocked(sess *imageUploadSession) (agentapi.ImageUploadResult, error) {
	f, err := os.OpenFile(sess.TempPath, os.O_RDWR, 0o600)
	if err != nil {
		return agentapi.ImageUploadResult{}, err
	}
	hash, err := hashStagedFile(f, sess.Size)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return agentapi.ImageUploadResult{}, err
	}
	if sess.SHA256 != "" && hash != sess.SHA256 {
		return agentapi.ImageUploadResult{}, errUploadHashMismatch
	}
	if err := os.Link(sess.TempPath, sess.FinalPath); err != nil {
		if errors.Is(err, os.ErrExist) {
			return agentapi.ImageUploadResult{}, errImageFileExists
		}
		return agentapi.ImageUploadResult{}, err
	}
	_ = os.Remove(sess.TempPath)
	info, err := os.Stat(sess.FinalPath)
	if err != nil || info.Size() != sess.Size {
		_ = os.Remove(sess.FinalPath)
		return agentapi.ImageUploadResult{}, errUploadIncomplete
	}
	out := agentapi.ImageUploadResult{
		UploadID: sess.ID, Kind: sess.Kind, Path: sess.FinalPath,
		Filename: sess.Filename, Size: sess.Size, SHA256: hash,
	}
	sess.Result = &out
	sess.State = imageUploadStateDone
	sess.CompletedAt = m.now().UTC()
	return out, nil
}

// cancel removes a session and every file it owned. A done session's inbox
// file is removed too: the page decided not to start the build/load that
// would have consumed it. The map entry is removed only after the session has
// been marked deleted, so a chunk that already holds the pointer sees a
// conflict instead of writing bytes nobody will read.
func (m *imageUploadManager) cancel(id string) (int64, error) {
	sess, err := m.lookup(id)
	if err != nil {
		return 0, err
	}
	sess.mu.Lock()
	var removed int64
	if sess.TempPath != "" {
		removed = sizeOfTemp(sess.TempPath)
	}
	if sess.State == imageUploadStateDone && sess.FinalPath != "" {
		removed += sizeOfTemp(sess.FinalPath)
		_ = os.Remove(sess.FinalPath)
	}
	sess.markDeleted()
	sess.mu.Unlock()
	m.forget(id, sess)
	return removed, nil
}

// purge removes expired sessions, stale committed results and inbox archives
// no build/load consumed. It runs at every init, which is enough: the only
// writer is this manager and a node with no image traffic has nothing to
// reclaim.
func (m *imageUploadManager) purge(now time.Time) {
	m.mu.Lock()
	sessions := make([]*imageUploadSession, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.mu.Unlock()
	live := make(map[string]bool, len(sessions)*2)
	var expired []string
	for _, s := range sessions {
		s.mu.Lock()
		switch {
		case s.State == imageUploadStateOpen && !now.Before(s.ExpiresAt):
			s.markDeleted()
			expired = append(expired, s.ID)
		case s.State == imageUploadStateDone && now.Sub(s.CompletedAt) > imageUploadDoneRetention:
			expired = append(expired, s.ID)
		case s.State == imageUploadStateOpen:
			live[s.TempPath] = true
		case s.State == imageUploadStateDone:
			live[s.FinalPath] = true
		}
		s.mu.Unlock()
	}
	for _, id := range expired {
		if s, err := m.lookup(id); err == nil {
			m.forget(id, s)
		}
	}
	m.sweepInbox(now, live)
}

// sweepInbox removes regular files under the inbox that no live session
// references and that are older than the retention. Only this directory is
// touched, so exports and every user path stay out of reach.
func (m *imageUploadManager) sweepInbox(now time.Time, live map[string]bool) {
	entries, err := os.ReadDir(m.inbox)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		full := filepath.Join(m.inbox, entry.Name())
		if live[full] {
			continue
		}
		info, err := entry.Info()
		if err != nil || now.Sub(info.ModTime()) < imageUploadInboxRetention {
			continue
		}
		_ = os.Remove(full)
	}
}
