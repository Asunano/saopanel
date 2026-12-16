package agentcore

// P12-3: project-bundle import sessions. The browser uploads the archive in
// ordered 8 MiB chunks into an agent-owned directory (docker/imports); nothing
// here accepts a host path. Complete verifies the declared size and hash and
// then reads the bundle with the same validator a restore uses, so a corrupt
// archive fails at upload time, before any Docker call.
//
// State is in memory, like the image inbox: a transfer is one browser tab's
// short-lived work and a restart simply makes it start over. The staging files
// and extraction trees are removed on cancel, failure and expiry, and what a
// crashed process left behind is swept when the node starts.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"saopanel/internal/dockerbackup"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const (
	// backupImportChunkSize matches the browser transport's one buffer.
	backupImportChunkSize = 8 << 20
	// backupImportTTL is the deadline of one session; a day-old unfinished
	// upload is abandoned, not resumed after unknown code changes.
	backupImportTTL = 24 * time.Hour
	// backupImportMaxSessions bounds concurrent imports per node.
	backupImportMaxSessions = 2
	// backupImportNameMax bounds the client-supplied basename.
	backupImportNameMax = 96
	// backupImportReserve keeps the staging disk usable for the rest of the
	// node; it mirrors the reader's free-space floor.
	backupImportReserve = 256 << 20
)

var (
	errBackupImportName   = errors.New("filename must be a .tar.gz or .tgz archive name")
	errBackupImportEmpty  = errors.New("the archive is empty")
	errBackupImportIndex  = errors.New("chunk index is outside this session")
	errBackupImportOrder  = errors.New("chunks must be sent in order")
	errBackupImportShort  = errors.New("the staged bytes are not the declared size")
	errBackupImportHash   = errors.New("the staged bytes do not match the declared sha256")
	errBackupImportClosed = errors.New("the import session is not open")
	errBackupImportBusy   = errors.New("the import session is restoring")
	// errBackupImportSHA is coded: a malformed digest is a request error, so
	// the init route answers 422 instead of the 502 an uncoded failure maps to.
	errBackupImportSHA = dockerctl.Coded(protocol.CodeDockerRequestInvalid,
		"sha256 must be 64 hex characters")
)

// backupBundleVerifier is the reader seam: production reads the staged archive
// into a validated bundle; the API tests replace it only through a fake
// backend, never here.
type backupBundleVerifier func(ctx context.Context, archive, dest,
	password string) (dockerbackup.Bundle, error)

// backupImportSession is one transfer plus its validated bundle.
type backupImportSession struct {
	mu sync.Mutex

	ID       string
	Filename string
	Size     int64
	SHA256   string
	Received int64
	State    string

	PartPath   string
	Archive    string
	ExtractDir string

	Manifest  *protocol.DockerBackupManifest
	Bundle    *dockerbackup.Bundle
	Encrypted bool
	Conflicts []protocol.DockerBackupConflict
	Result    *protocol.DockerBackupRestoreResult
	Error     string

	CreatedAt time.Time
	ExpiresAt time.Time
}

// backupImportManager owns the sessions and the staging directory.
type backupImportManager struct {
	dir    string
	now    func() time.Time
	verify backupBundleVerifier
	limits dockerbackup.Limits

	mu       sync.Mutex
	sessions map[string]*backupImportSession
}

func newBackupImportManager(dir string, verify backupBundleVerifier,
	limits dockerbackup.Limits) *backupImportManager {
	return &backupImportManager{
		dir: filepath.Clean(dir), now: time.Now, verify: verify, limits: limits,
		// 0 means no product cap: the disk guard decides.
		sessions: make(map[string]*backupImportSession),
	}
}

// Create opens one session. It never touches a caller-supplied path.
func (m *backupImportManager) Create(req agentapi.DockerBackupImportInitRequest) (
	agentapi.DockerBackupImportInitResult, error) {
	filename, err := backupImportFilename(req.Filename)
	if err != nil {
		return agentapi.DockerBackupImportInitResult{}, err
	}
	if req.Size <= 0 {
		return agentapi.DockerBackupImportInitResult{}, errBackupImportEmpty
	}
	sum, err := normalizeBackupImportSHA(req.SHA256)
	if err != nil {
		return agentapi.DockerBackupImportInitResult{}, err
	}
	if err := m.ensureDir(); err != nil {
		return agentapi.DockerBackupImportInitResult{}, err
	}
	if free, ferr := m.limits.FreeSpace(m.dir); ferr == nil && free > 0 &&
		req.Size+backupImportReserve > free {
		return agentapi.DockerBackupImportInitResult{}, dockerctl.Coded(
			protocol.CodeDockerBackupInvalid, "节点暂存空间不足，无法开始导入")
	}
	id, err := newBackupImportID()
	if err != nil {
		return agentapi.DockerBackupImportInitResult{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.purgeLocked()
	if m.liveSessionsLocked() >= backupImportMaxSessions {
		return agentapi.DockerBackupImportInitResult{}, dockerctl.Coded(
			protocol.CodeDockerConflict, "同时进行的导入任务过多，请稍后再试")
	}
	part := filepath.Join(m.dir, id+".part")
	file, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return agentapi.DockerBackupImportInitResult{}, codedDocker(err, "创建导入暂存文件失败")
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(part)
		return agentapi.DockerBackupImportInitResult{}, codedDocker(err, "创建导入暂存文件失败")
	}
	now := m.now().UTC()
	session := &backupImportSession{
		ID: id, Filename: filename, Size: req.Size, SHA256: sum,
		State: protocol.DockerBackupImportOpen, PartPath: part,
		CreatedAt: now, ExpiresAt: now.Add(backupImportTTL),
	}
	m.sessions[id] = session
	return agentapi.DockerBackupImportInitResult{
		ImportID: id, UploadURL: apiPathDockerBackupImports + "/" + id,
		Filename: filename, Size: req.Size, ChunkSize: backupImportChunkSize,
		Chunks: chunkCount(req.Size, backupImportChunkSize), ExpiresAt: session.ExpiresAt,
	}, nil
}

func (m *backupImportManager) ensureDir() error {
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return codedDocker(err, "创建导入目录失败")
	}
	return nil
}

// liveSessionsLocked counts the sessions that still occupy one of the
// concurrent-import slots. A finished session keeps its row so the status
// route can replay the outcome, but it no longer holds staging state and must
// not lock the node out of the next import until its TTL.
//
// The state is read with TryLock, never with Lock: a verify or a restore holds
// one session's lock for minutes and Create runs under m.mu, so waiting would
// stall every other session. A busy lock means a chunk, verify, restore or
// cancel is in flight, which is exactly the active case, so it counts.
func (m *backupImportManager) liveSessionsLocked() int {
	live := 0
	for _, session := range m.sessions {
		if !session.mu.TryLock() {
			live++
			continue
		}
		switch session.State {
		case protocol.DockerBackupImportOpen, protocol.DockerBackupImportReady,
			protocol.DockerBackupImportRestoring:
			live++
		}
		session.mu.Unlock()
	}
	return live
}

func codedDocker(err error, message string) error {
	return dockerctl.Coded(protocol.CodeDockerError, message+": "+err.Error())
}

var backupImportNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*\.(?:tar\.gz|tgz)$`)

func backupImportFilename(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || len(name) > backupImportNameMax ||
		strings.ContainsAny(name, `/\`) || !backupImportNamePattern.MatchString(name) ||
		strings.Contains(name, "..") {
		return "", errBackupImportName
	}
	return name, nil
}

func normalizeBackupImportSHA(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return "", nil
	}
	if len(value) != 64 {
		return "", errBackupImportSHA
	}
	if _, err := hex.DecodeString(value); err != nil {
		return "", errBackupImportSHA
	}
	return value, nil
}

func newBackupImportID() (string, error) {
	buffer := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, buffer); err != nil {
		return "", codedDocker(err, "生成导入任务 ID 失败")
	}
	return hex.EncodeToString(buffer), nil
}

// lockSession serialises one session's chunk, complete, cancel and status.
func (m *backupImportManager) lockSession(id string) (*backupImportSession, func(), error) {
	m.mu.Lock()
	m.purgeLocked()
	session, ok := m.sessions[id]
	m.mu.Unlock()
	if !ok {
		return nil, nil, errBackupImportNotFound
	}
	session.mu.Lock()
	return session, session.mu.Unlock, nil
}

var errBackupImportNotFound = errors.New("no such import session")

// Status answers the polling route.
func (m *backupImportManager) Status(id string) (protocol.DockerBackupImportStatus, error) {
	session, unlock, err := m.lockSession(id)
	if err != nil {
		return protocol.DockerBackupImportStatus{}, err
	}
	defer unlock()
	return backupImportStatus(session), nil
}

func backupImportStatus(session *backupImportSession) protocol.DockerBackupImportStatus {
	status := protocol.DockerBackupImportStatus{
		ImportID: session.ID, State: session.State, Filename: session.Filename,
		Size: session.Size, Received: session.Received, SHA256: session.SHA256,
		Encrypted: session.Encrypted, Conflicts: session.Conflicts,
		CreatedAt: session.CreatedAt, ExpiresAt: session.ExpiresAt,
		Error: session.Error, Restore: session.Result,
	}
	if session.Manifest != nil {
		manifest := *session.Manifest
		status.Manifest = &manifest
	}
	return status
}

// Cancel removes the staged bytes. It is stop-loss, so the route needs no
// approval token.
func (m *backupImportManager) Cancel(id string) (agentapi.UploadCancelResult, error) {
	session, unlock, err := m.lockSession(id)
	if err != nil {
		return agentapi.UploadCancelResult{}, err
	}
	defer unlock()
	if session.State == protocol.DockerBackupImportRestoring {
		return agentapi.UploadCancelResult{}, errBackupImportBusy
	}
	removed := removeBackupImportFiles(session)
	session.State = protocol.DockerBackupImportCancelled
	return agentapi.UploadCancelResult{
		UploadID: id, Cancelled: true, BytesRemoved: removed,
	}, nil
}

func removeBackupImportFiles(session *backupImportSession) int64 {
	var removed int64
	for _, path := range []string{session.PartPath, session.Archive} {
		if path == "" {
			continue
		}
		if info, err := os.Stat(path); err == nil {
			removed += info.Size()
			_ = os.Remove(path)
		}
	}
	if session.ExtractDir != "" {
		_ = os.RemoveAll(session.ExtractDir)
	}
	return removed
}

// purgeLocked removes expired sessions and the files they own.
func (m *backupImportManager) purgeLocked() {
	now := m.now().UTC()
	for id, session := range m.sessions {
		if session.State == protocol.DockerBackupImportRestoring {
			continue
		}
		if now.Before(session.ExpiresAt) {
			continue
		}
		removeBackupImportFiles(session)
		delete(m.sessions, id)
	}
}

// sweepStaging removes what a previous agent process left in the staging
// directory. The sessions live in memory only, so every <id>.part, <id>.tar.gz
// and <id>/ extraction tree found here belongs to a transfer that died with the
// old process and has no row to purge it. It is called once, by the node
// wiring at startup, when no session can be live; nothing else in the directory
// is touched, and no path is built from anything but an entry's own name.
func (m *backupImportManager) sweepStaging() {
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case entry.IsDir() && validUploadID(name):
			_ = os.RemoveAll(filepath.Join(m.dir, name))
		case !entry.IsDir() && isBackupImportStagingFile(name):
			_ = os.Remove(filepath.Join(m.dir, name))
		}
	}
}

// isBackupImportStagingFile reports whether name is one of the two files a
// session owns: the staging part or the archive complete published from it.
func isBackupImportStagingFile(name string) bool {
	id, ok := strings.CutSuffix(name, ".part")
	if !ok {
		id, ok = strings.CutSuffix(name, ".tar.gz")
	}
	return ok && validUploadID(id)
}
