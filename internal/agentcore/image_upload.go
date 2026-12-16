package agentcore

// Image upload sessions: the browser streams a build context or a
// `docker save` archive straight into the agent's inbox.
//
// The panel never stages these bytes. The file tree is not a user path, so the
// ordinary files.upload pipeline (which is policy-gated) must not be used; this
// manager owns exactly one directory, <root>/state/images/inbox, and accepts
// only the two archive kinds the build and load actions consume. A session
// is a metadata row in memory plus one `<id>.part` staging file; complete()
// verifies the declared size and hash and links the file into the inbox under
// a random name. Build/load then receive that absolute inbox path.
//
// State is deliberately in memory: an image transfer is one browser tab's
// short-lived work, a restart simply makes it start over, and the sweep in
// purge() removes staging files a crashed process left behind. No database
// table and no cross-process claim are involved, so this cannot interfere with
// the persistent files.upload sessions.

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"saopanel/internal/core/uploadrepo"
	"saopanel/pkg/agentapi"
)

const (
	imageUploadKindBuild = "build"
	imageUploadKindLoad  = "load"

	// imageUploadChunkSize is the 8 MiB slice the init answer advertises and
	// the same bound one handler allocates while copying.
	imageUploadChunkSize = 8 << 20
	// imageUploadMaxBytes matches imageManager.stateFile's 4 GiB per-file cap.
	imageUploadMaxBytes = 4 << 30
	// imageUploadMaxSessions bounds concurrent transfers per node.
	imageUploadMaxSessions = 4
	// imageUploadQuotaBytes bounds the sum of declared sizes of open sessions.
	imageUploadQuotaBytes = 16 << 30
	// imageUploadTTL is the idle-agnostic deadline of one session.
	imageUploadTTL = 24 * time.Hour
	// imageUploadDoneRetention keeps a committed result for a replay.
	imageUploadDoneRetention = time.Hour
	// imageUploadInboxRetention removes archives no build/load ever consumed.
	imageUploadInboxRetention = 24 * time.Hour
	// imageUploadNameMax bounds the client-supplied basename.
	imageUploadNameMax = 96
	// imageUploadChunkCopyBytes is the bounded buffer one chunk copy uses.
	imageUploadChunkCopyBytes = 256 << 10
)

const (
	imageUploadStateOpen    = "open"
	imageUploadStateDone    = "done"
	imageUploadStateDeleted = "deleted"
)

var (
	errImageKind       = errors.New("kind must be build or load")
	errImageFilename   = errors.New("filename is not a safe archive name")
	errImageEmpty      = errors.New("the archive is empty")
	errImageTooLarge   = errors.New("the archive exceeds the 4 GiB image limit")
	errImageIndex      = errors.New("chunk index is outside this session")
	errImageOutOfOrder = errors.New("chunks must be sent in order")
	errImageChunkDup   = errors.New("the retried chunk differs from the received chunk")
)

// imageBuildContextExts are the archive names the build extractor understands.
// archive.Detect is name-based, so accepting anything else at init would only
// fail later, after a multi-GiB transfer.
var imageBuildContextExts = []string{".tar.gz", ".tgz"}

// imageUploadSession is one transfer. Fields other than the identity are
// guarded by mu: a chunk append mutates Received while a purge or a complete
// reads it.
type imageUploadSession struct {
	mu sync.Mutex

	ID        string
	Kind      string
	Filename  string
	Size      int64
	SHA256    string
	ChunkSize int64
	Received  int64

	TempPath  string
	FinalPath string
	State     string

	ApprovalID string
	Actor      string

	CreatedAt   time.Time
	ExpiresAt   time.Time
	CompletedAt time.Time

	// Result is the committed answer; set once, before State becomes done.
	Result *agentapi.ImageUploadResult
}

// imageUploadManager owns the sessions and the inbox directory. The zero value
// is not usable.
type imageUploadManager struct {
	inbox string
	now   func() time.Time

	mu       sync.Mutex
	sessions map[string]*imageUploadSession

	chunkSize   int64
	maxBytes    int64
	maxSessions int
	quotaBytes  int64
	ttl         time.Duration
}

func newImageUploadManager(inbox string, now func() time.Time) *imageUploadManager {
	if now == nil {
		now = time.Now
	}
	return &imageUploadManager{
		inbox: filepath.Clean(inbox), now: now,
		sessions:  make(map[string]*imageUploadSession),
		chunkSize: imageUploadChunkSize, maxBytes: imageUploadMaxBytes,
		maxSessions: imageUploadMaxSessions, quotaBytes: imageUploadQuotaBytes,
		ttl: imageUploadTTL,
	}
}

// ensureInbox creates the one directory this manager writes. It is 0700: the
// bytes of an unfinished build context are not for any other local account.
func (m *imageUploadManager) ensureInbox() error {
	if err := os.MkdirAll(m.inbox, 0o700); err != nil {
		return err
	}
	return os.Chmod(m.inbox, 0o700)
}

func (m *imageUploadManager) tempFor(id string) string {
	return filepath.Join(m.inbox, "."+id+".part")
}

// finalFor derives the inbox name from the session id and the validated
// basename. The id keeps two uploads of the same filename apart, and the
// extension stays at the end so archive.Detect still recognises the format.
func (m *imageUploadManager) finalFor(id, filename string) string {
	return filepath.Join(m.inbox, id+"-"+filename)
}

// normalizeImageUploadKind is the closed set the build/load calls understand.
func normalizeImageUploadKind(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case imageUploadKindBuild:
		return imageUploadKindBuild, nil
	case imageUploadKindLoad:
		return imageUploadKindLoad, nil
	default:
		return "", errImageKind
	}
}

// imageUploadFilename reduces a client name to a safe basename and checks the
// extension the kind needs. Rejecting at init is deliberate: a multi-GiB
// transfer must not end in "the extractor cannot read this name".
func imageUploadFilename(kind, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	// A browser File.name is a basename. Reject a path instead of silently
	// reducing it: the declared name is part of what the approval covered.
	if raw == "" || strings.ContainsAny(raw, "/\\") {
		return "", errImageFilename
	}
	name := filepath.Base(raw)
	if name == "" || name == "." || name == ".." {
		return "", errImageFilename
	}
	if len(name) > imageUploadNameMax {
		return "", errImageFilename
	}
	for _, c := range name {
		if c < 0x20 || c == 0x7f {
			return "", errImageFilename
		}
	}
	lower := strings.ToLower(name)
	if kind == imageUploadKindBuild && !hasAnySuffix(lower, imageBuildContextExts) {
		return "", errImageFilename
	}
	return name, nil
}

func hasAnySuffix(name string, suffixes []string) bool {
	for _, suffix := range suffixes {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// create reserves a session and its staging file. The file is created with
// O_EXCL before the session is published, so a map entry never names a file
// somebody else made.
func (m *imageUploadManager) create(kind, filename string, size int64, sha,
	approvalID, actor string) (*imageUploadSession, error) {
	kind, err := normalizeImageUploadKind(kind)
	if err != nil {
		return nil, err
	}
	name, err := imageUploadFilename(kind, filename)
	if err != nil {
		return nil, err
	}
	if size <= 0 {
		return nil, errImageEmpty
	}
	if size > m.maxBytes {
		return nil, errImageTooLarge
	}
	m.purge(m.now().UTC())
	m.mu.Lock()
	defer m.mu.Unlock()
	if count, used := m.usageLocked(); count >= m.maxSessions || used+size > m.quotaBytes {
		return nil, uploadrepo.ErrQuota
	}
	id, err := newUploadID()
	if err != nil {
		return nil, err
	}
	if err := m.ensureInbox(); err != nil {
		return nil, err
	}
	temp := m.tempFor(id)
	f, err := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(temp)
		return nil, err
	}
	now := m.now().UTC()
	sess := &imageUploadSession{
		ID: id, Kind: kind, Filename: name, Size: size, SHA256: strings.ToLower(sha),
		ChunkSize: m.chunkSize, TempPath: temp, FinalPath: m.finalFor(id, name),
		State: imageUploadStateOpen, ApprovalID: approvalID, Actor: actor,
		CreatedAt: now, ExpiresAt: now.Add(m.ttl),
	}
	m.sessions[id] = sess
	return sess, nil
}

// usageLocked sums the sessions that still hold staging space. A done session
// keeps its result for the replay window but no longer reserves bytes.
func (m *imageUploadManager) usageLocked() (count int, bytes int64) {
	for _, s := range m.sessions {
		s.mu.Lock()
		if s.State == imageUploadStateOpen {
			count++
			bytes += s.Size
		}
		s.mu.Unlock()
	}
	return count, bytes
}

// lookup returns a session pointer; state is read under the session lock by
// the caller. A missing id is ErrNotFound, which the handler maps to 404.
func (m *imageUploadManager) lookup(id string) (*imageUploadSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil {
		return nil, uploadrepo.ErrNotFound
	}
	return s, nil
}

// forget removes one session from the map if it is still the entry that was
// looked up. A concurrent cancel that already removed it is a no-op.
func (m *imageUploadManager) forget(id string, s *imageUploadSession) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions[id] == s {
		delete(m.sessions, id)
	}
}

// markDeleted removes the staging file and makes later calls see a missing
// session. It runs under the session lock.
func (s *imageUploadSession) markDeleted() {
	if s.TempPath != "" {
		_ = os.Remove(s.TempPath)
	}
	s.State = imageUploadStateDeleted
	s.Result = nil
}

// appendChunk writes one ordered index and returns the committed prefix.
// index==received is the only writable one; a lower index is a retry and is
// compared byte for byte, so a lost answer does not become a lost upload.
func (m *imageUploadManager) appendChunk(id string, index int, body io.Reader) (*imageUploadSession, int64, error) {
	sess, err := m.lookup(id)
	if err != nil {
		return nil, 0, err
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.State != imageUploadStateOpen {
		return nil, 0, uploadrepo.ErrConflict
	}
	if !m.now().UTC().Before(sess.ExpiresAt) {
		return nil, 0, uploadrepo.ErrExpired
	}
	if index >= chunkCount(sess.Size, sess.ChunkSize) {
		return nil, 0, errImageIndex
	}
	offset := int64(index) * sess.ChunkSize
	switch {
	case offset > sess.Received:
		return nil, 0, errImageOutOfOrder
	case offset < sess.Received:
		if err := m.verifyDuplicate(sess, index, body); err != nil {
			return nil, 0, err
		}
		return sess, sess.Received, nil
	}
	expected := expectedChunkLen(sess.Size, sess.ChunkSize, index)
	n, err := appendImageChunk(sess.TempPath, offset, body, expected)
	if err != nil {
		return nil, 0, err
	}
	sess.Received += n
	return sess, sess.Received, nil
}

func appendImageChunk(path string, offset int64, body io.Reader, expected int64) (int64, error) {
	f, err := os.OpenFile(path, os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	n, err := io.CopyBuffer(f, io.LimitReader(body, expected+1), make([]byte, imageUploadChunkCopyBytes))
	if err == nil && n != expected {
		err = errChunkSize
	}
	if err != nil {
		_ = f.Truncate(offset)
		return n, err
	}
	return n, nil
}

// verifyDuplicate compares a retried index with the bytes already staged.
func (m *imageUploadManager) verifyDuplicate(sess *imageUploadSession, index int, body io.Reader) error {
	offset := int64(index) * sess.ChunkSize
	expected := sess.Received - offset
	if expected > sess.ChunkSize {
		expected = sess.ChunkSize
	}
	n, got, err := hashChunkBody(body, expected)
	if err != nil {
		return err
	}
	if n != expected {
		return errChunkSize
	}
	want, err := hashUploadRegion(sess.TempPath, offset, expected)
	if err != nil {
		return err
	}
	if got != want {
		return errImageChunkDup
	}
	return nil
}
