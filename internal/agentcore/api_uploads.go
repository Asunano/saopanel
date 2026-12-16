package agentcore

// Chunked upload, first phase and plumbing (P8 upload sessions).
//
// The synchronous POST /v1/files/upload buffers a 64 MiB body. A GB file
// cannot: it would have to be held in memory before the pipeline sees it. This
// surface splits the transfer into metadata, ordered 8 MiB chunks written
// straight to an agent-owned staging file, and one commit that streams the
// staging file through the same write pipeline as every other upload.
//
//   POST   /v1/files/uploads                       init, approval files.upload
//   PUT    /v1/files/uploads/{id}/chunks/{index}   raw chunk, authenticated only
//   POST   /v1/files/uploads/{id}/complete         commit, approval spend at init
//   DELETE /v1/files/uploads/{id}                  cancel, removes staging file
//
// The approval is spent at init because that is the only call whose body is
// metadata: it binds the target path, size, hash and mode. Chunk and complete
// requests carry no approval; they are authorised by the session id created
// under that token, and the id is 128 bits of crypto/rand. A complete is a
// single-writer claim, so two browsers cannot commit the same session.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/internal/core/uploadrepo"
	"saopanel/internal/paths"
)

const (
	// apiPathFilesUploads is the collection endpoint. Its children are the
	// session, chunk and complete routes.
	apiPathFilesUploads = "/v1/files/uploads"

	// uploadMaxBytes is the per-session declared-size ceiling. 8 GiB matches
	// the tunnel's documented stream capacity and covers a Docker build
	// context, a site archive and a database dump.
	uploadMaxBytes = 8 << 30
	// uploadChunkSize is the 8 MiB chunk the init answer advertises. It is the
	// upper half of the 4-8 MiB band: a GB transfer is ~128 requests, and one
	// chunk is the largest buffer a handler ever allocates.
	uploadChunkSize = 8 << 20
	// uploadMaxSessions bounds concurrent sessions per node.
	uploadMaxSessions = 8
	// uploadTempQuotaBytes bounds the sum of declared sizes of live sessions:
	// two full-size uploads can coexist without the staging tree crowding out
	// the node's own data.
	uploadTempQuotaBytes = 16 << 30
	// uploadSessionTTL is the idle-agnostic deadline of one session. A client
	// that cannot finish in a day starts over.
	uploadSessionTTL = 24 * time.Hour
	// uploadCleanupEvery is the periodic sweep interval.
	uploadCleanupEvery = 5 * time.Minute
	// uploadChunkReadTimeout extends the server's 30s read deadline while one
	// chunk body is consumed. 8 MiB on a 1 Mbit/s uplink is ~64s.
	uploadChunkReadTimeout = 10 * time.Minute
	// uploadCompleteTimeout extends the write deadline for the commit: it
	// hashes the staging file and streams it through the pipeline.
	uploadCompleteTimeout = 30 * time.Minute
	// uploadStaleComplete is how long a commit may hold the completing state
	// before the cleanup pass returns it to open after a crash.
	uploadStaleComplete = time.Hour
	// uploadDoneRetention is how long a committed session keeps its result so
	// a complete whose 200 was lost can be replayed. The staging file is gone;
	// only the small JSON row remains.
	uploadDoneRetention = time.Hour
	// uploadOrphanAge protects a staging file created a moment before its row.
	uploadOrphanAge = time.Hour
	// uploadMaxChunkIndex bounds the index parse before strconv.
	uploadMaxChunkIndex = 1 << 30
)

// Stable failure codes of the chunked upload surface.
const (
	codeUploadUnavailable   = "upload_unavailable"
	codeUploadNotFound      = "upload_not_found"
	codeUploadExpired       = "upload_expired"
	codeUploadConflict      = "upload_conflict"
	codeUploadOutOfOrder    = "upload_out_of_order"
	codeUploadChunkDup      = "upload_chunk_conflict"
	codeUploadIncomplete    = "upload_incomplete"
	codeUploadSizeMismatch  = "upload_size_mismatch"
	codeUploadHashMismatch  = "upload_hash_mismatch"
	codeUploadQuotaExceeded = "upload_quota_exceeded"
)

// uploadManager owns the staging directory and the session repository. It is
// nil when the agent has no data root or no node database; the endpoints then
// answer upload_unavailable and the synchronous upload stays available.
type uploadManager struct {
	repo *uploadrepo.Repo
	dir  string
	now  func() time.Time
	log  *slog.Logger

	chunkSize int64
	maxBytes  int64
	quota     uploadrepo.Limits
	ttl       time.Duration

	// locks serialises the requests of one session. The row CAS makes the
	// state transitions safe across processes, but two chunks that both read
	// the same received_bytes would write the same byte range before one CAS
	// loses, so the byte range itself needs one writer at a time. One agent
	// process owns the sessions, so a per-id mutex is enough.
	locks sync.Map

	started   atomic.Bool
	stop      chan struct{}
	stopOnce  sync.Once
	done      chan struct{}
	startOnce sync.Once
}

// newUploadManager builds the manager and makes the staging directory 0700:
// the bytes of an uncommitted upload are not for any other local account.
func newUploadManager(repo *uploadrepo.Repo, dir string, now func() time.Time, log *slog.Logger) *uploadManager {
	return &uploadManager{
		repo: repo, dir: dir, now: now, log: log,
		chunkSize: uploadChunkSize, maxBytes: uploadMaxBytes,
		quota: uploadrepo.Limits{MaxSessions: uploadMaxSessions, MaxBytes: uploadTempQuotaBytes},
		ttl:   uploadSessionTTL, stop: make(chan struct{}), done: make(chan struct{}),
	}
}

// wireUploads connects the endpoints only when both a node database and an
// absolute data root exist. A failure is a warning, not a startup failure: the
// synchronous upload keeps working and the chunked routes fail closed.
func (s *APIServer) wireUploads(root string) {
	if s.db == nil || strings.TrimSpace(root) == "" {
		return
	}
	dir := paths.Under(root).Uploads()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		s.log.Error("agent api: cannot create the upload staging directory", "path", dir, "err", err)
		return
	}
	// MkdirAll keeps an existing mode. The staging tree is agent-only even if
	// an earlier release or an operator created it wider.
	if err := os.Chmod(dir, 0o700); err != nil {
		s.log.Warn("agent api: cannot tighten the upload staging directory", "path", dir, "err", err)
	}
	s.uploads = newUploadManager(uploadrepo.New(s.db.SQL(), s.agent.NodeID(), s.now), dir, s.now, s.log)
}

// start begins the periodic sweep and clears sessions left by a previous
// process. Startup recovery is synchronous so no request sees a stale row.
func (m *uploadManager) start() {
	if m == nil {
		return
	}
	m.startOnce.Do(func() {
		m.started.Store(true)
		m.recoverSessions()
		rt.Go("agent.api.uploads.cleanup", func(context.Context) { m.cleanupLoop() })
	})
}

// stop ends the loop and waits for the current pass to return.
func (m *uploadManager) stopLoop() {
	if m == nil || !m.started.Load() {
		return
	}
	m.stopOnce.Do(func() { close(m.stop) })
	select {
	case <-m.done:
	case <-time.After(5 * time.Second):
	}
}

// uploadWired is the fail-closed gate of the collection and cancel routes.
func (s *APIServer) uploadWired(w http.ResponseWriter, rid string) bool {
	if s.uploads != nil {
		return true
	}
	writeAPIError(w, http.StatusServiceUnavailable, codeUploadUnavailable,
		"chunked upload is not wired on this node", rid)
	return false
}

// routeUploads dispatches the whole chunked surface and reports false for a
// path it does not own, which then answers the ordinary JSON 404.
func (s *APIServer) routeUploads(w http.ResponseWriter, r *http.Request, rid string) bool {
	if r.URL.Path == apiPathFilesUploads {
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, rid, http.MethodPost)
			return true
		}
		s.runWrite(w, r, apiToolFilesUpload, rid, s.handleUploadInit)
		return true
	}
	rest, ok := strings.CutPrefix(r.URL.Path, apiPathFilesUploads+"/")
	if !ok || rest == "" {
		return false
	}
	parts := strings.Split(rest, "/")
	switch {
	case len(parts) == 1:
		if r.Method != http.MethodDelete {
			writeMethodNotAllowed(w, rid, http.MethodDelete)
			return true
		}
		s.handleUploadCancel(w, r, rid, parts[0])
	case len(parts) == 2 && parts[1] == "complete":
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, rid, http.MethodPost)
			return true
		}
		s.handleUploadComplete(w, r, rid, parts[0])
	case len(parts) == 3 && parts[1] == "chunks":
		if r.Method != http.MethodPut {
			writeMethodNotAllowed(w, rid, http.MethodPut)
			return true
		}
		s.handleUploadChunk(w, r, rid, parts[0], parts[2])
	default:
		return false
	}
	return true
}

// chunkCount is the number of chunk indexes a session with size bytes accepts.
func chunkCount(size, chunkSize int64) int {
	if size <= 0 || chunkSize <= 0 {
		return 0
	}
	return int((size + chunkSize - 1) / chunkSize)
}

// receivedChunks is how many chunk indexes the committed prefix covers. A
// partial last chunk counts as received only once it is the whole file, which
// the caller signals by received == size.
func receivedChunks(received, size, chunkSize int64) int {
	if received <= 0 || chunkSize <= 0 {
		return 0
	}
	if received >= size {
		return chunkCount(size, chunkSize)
	}
	return int(received / chunkSize)
}

// expectedChunkLen is the exact byte count of one index: chunkSize, except the
// last chunk which carries the remainder.
func expectedChunkLen(size, chunkSize int64, index int) int64 {
	offset := int64(index) * chunkSize
	remain := size - offset
	if remain <= 0 {
		return 0
	}
	if remain > chunkSize {
		return chunkSize
	}
	return remain
}

// newUploadID is 128 bits of crypto/rand as 32 hex characters. The id is the
// only handle a chunk or complete call needs, so it must not be guessable.
func newUploadID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// validUploadID accepts exactly the id shape newUploadID produces.
func validUploadID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// tempFor derives the staging path from the id, never from a stored column.
// safeTemp proves a stored path is that same file before it is opened or
// removed, so a corrupted row cannot redirect a write outside the directory.
func (m *uploadManager) tempFor(id string) (string, bool) {
	if !validUploadID(id) {
		return "", false
	}
	return filepath.Join(m.dir, id+".part"), true
}

func (m *uploadManager) safeTemp(s uploadrepo.Session) (string, bool) {
	want, ok := m.tempFor(s.ID)
	if !ok || s.TempPath != want {
		return "", false
	}
	return want, true
}

// lockSession serialises the chunk, complete and cancel calls of one upload.
// The mutex stays in the map after unlock: deleting it there would let a third
// request create a fresh mutex and run beside a waiter that still holds the old
// one. The entry is dropped only when the session itself is finished (discard
// or the cleanup pass), after which no request can write bytes.
func (m *uploadManager) lockSession(id string) func() {
	v, _ := m.locks.LoadOrStore(id, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// finishDone records the committed result and removes the staging file. The
// row stays done for the replay window; the cleanup pass deletes it later. If
// the row update fails the file is still committed, so the caller keeps its
// 200 and the stale-completing reset covers the lost row.
func (m *uploadManager) finishDone(ctx context.Context, id, resultJSON string) {
	switch ok, err := m.repo.MarkDone(ctx, id, resultJSON); {
	case err != nil:
		m.log.Warn("agent api: cannot mark the upload session done", "id", id, "err", err)
	case !ok:
		m.log.Warn("agent api: upload session left the completing state before it was marked done", "id", id)
	}
	if temp, ok := m.tempFor(id); ok {
		_ = os.Remove(temp)
	}
}

// discard removes the session row and its staging file. It is the single
// cleanup of a failed, cancelled or expired session.
func (m *uploadManager) discard(ctx context.Context, id string) {
	if sess, err := m.repo.Finish(ctx, id); err == nil {
		if temp, ok := m.safeTemp(sess); ok {
			_ = os.Remove(temp)
		}
		m.locks.Delete(id)
		return
	}
	if temp, ok := m.tempFor(id); ok {
		_ = os.Remove(temp)
	}
	m.locks.Delete(id)
}

// writeUploadRepoError translates the repository's typed failures.
func writeUploadRepoError(w http.ResponseWriter, err error, rid string) {
	switch {
	case errors.Is(err, uploadrepo.ErrNotFound):
		writeAPIError(w, http.StatusNotFound, codeUploadNotFound,
			"no such upload session", rid)
	case errors.Is(err, uploadrepo.ErrExpired):
		writeAPIError(w, http.StatusGone, codeUploadExpired,
			"the upload session has expired", rid)
	case errors.Is(err, uploadrepo.ErrConflict):
		writeAPIError(w, http.StatusConflict, codeUploadConflict,
			"the upload session is already being committed or cancelled", rid)
	case errors.Is(err, uploadrepo.ErrQuota):
		writeAPIError(w, http.StatusInsufficientStorage, codeUploadQuotaExceeded,
			"the node's upload staging quota is exhausted", rid)
	default:
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"upload session store failed", rid)
	}
}

// extendUploadDeadlines raises the server's per-request deadlines for a slow
// chunk or commit. A ResponseWriter that does not support it (a recorder in a
// test) reports ErrNotSupported and keeps the configured deadline.
func extendUploadDeadlines(w http.ResponseWriter, read, write time.Duration) {
	rc := http.NewResponseController(w)
	if read > 0 {
		_ = rc.SetReadDeadline(time.Now().Add(read))
	}
	if write > 0 {
		_ = rc.SetWriteDeadline(time.Now().Add(write))
	}
}
