package site

// The fakes for the version history, the trash and the node link.
//
// They are in memory on purpose: the rules under test are the panel's, and
// they are the same rules whether the database is SQLite or a map. The
// database's own rules - one current per site, a version number that cannot
// be claimed twice - are tested in internal/site, against SQLite.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	sitemodel "saopanel/internal/site"
)

// testLogger is a logger that throws its output away. The tests are about
// what happened, not about what was said about it.
func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// fakeVersions is a version history in memory.
type fakeVersions struct {
	mu   sync.Mutex
	rows map[string]map[int]sitemodel.Version
	// next is the number the next version of a site gets.
	next map[string]int
	// commitErr makes the commit fail, which is how the "the file is on the
	// node but the database does not know" case is set up.
	commitErr error
	// createErr makes the pending write fail.
	createErr error
	// current records which version is current per site.
	current map[string]int
	// store is the site table, when there is one. The commit moves the
	// row's version column, the same way the real store's commit does.
	store *fakeStore
}

func newFakeVersions() *fakeVersions {
	return &fakeVersions{
		rows:    map[string]map[int]sitemodel.Version{},
		next:    map[string]int{},
		current: map[string]int{},
	}
}

func (f *fakeVersions) CreatePending(_ context.Context, v sitemodel.Version) (sitemodel.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return sitemodel.Version{}, f.createErr
	}
	if f.rows[v.SiteID] == nil {
		f.rows[v.SiteID] = map[int]sitemodel.Version{}
	}
	f.next[v.SiteID]++
	v.Version = f.next[v.SiteID]
	v.Status = sitemodel.StatusPending
	if v.SHA256 == "" {
		v.SHA256 = sitemodel.SHA256Hex(v.Conf)
	}
	f.rows[v.SiteID][v.Version] = v
	return v, nil
}

func (f *fakeVersions) CommitVersion(_ context.Context, siteID string, version int) (sitemodel.Site, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.commitErr != nil {
		return sitemodel.Site{}, f.commitErr
	}
	v, ok := f.rows[siteID][version]
	if !ok {
		return sitemodel.Site{}, sitemodel.ErrVersionNotFound
	}
	if v.Status != sitemodel.StatusPending {
		return sitemodel.Site{}, fmt.Errorf("version %d is %s", version, v.Status)
	}
	v.Status = sitemodel.StatusCurrent
	f.rows[siteID][version] = v
	if old, ok := f.current[siteID]; ok {
		if o, ok := f.rows[siteID][old]; ok {
			o.Status = sitemodel.StatusSuperseded
			f.rows[siteID][old] = o
		}
	}
	f.current[siteID] = version
	if f.store != nil {
		f.store.setVersion(siteID, version)
	}
	return sitemodel.Site{ID: siteID, Version: version}, nil
}

func (f *fakeVersions) RollbackVersion(_ context.Context, siteID string, version int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.rows[siteID][version]
	if !ok {
		return sitemodel.ErrVersionNotFound
	}
	v.Status = sitemodel.StatusRolledBack
	f.rows[siteID][version] = v
	return nil
}

func (f *fakeVersions) MarkVersionFailed(_ context.Context, siteID string, version int, note string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.rows[siteID][version]
	if !ok {
		return sitemodel.ErrVersionNotFound
	}
	v.Status = sitemodel.StatusFailed
	v.Note = note
	f.rows[siteID][version] = v
	return nil
}

func (f *fakeVersions) GetVersion(_ context.Context, siteID string, version int) (sitemodel.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.rows[siteID][version]
	if !ok {
		return sitemodel.Version{}, sitemodel.ErrVersionNotFound
	}
	return v, nil
}

func (f *fakeVersions) ListVersions(_ context.Context, siteID string) ([]sitemodel.VersionMeta, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]sitemodel.VersionMeta, 0, len(f.rows[siteID]))
	for _, v := range f.rows[siteID] {
		out = append(out, v.Meta())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version > out[j].Version })
	return out, nil
}

func (f *fakeVersions) CurrentVersion(_ context.Context, siteID string) (sitemodel.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	version, ok := f.current[siteID]
	if !ok {
		return sitemodel.Version{}, sitemodel.ErrNoCurrent
	}
	v, ok := f.rows[siteID][version]
	if !ok {
		return sitemodel.Version{}, sitemodel.ErrVersionNotFound
	}
	return v, nil
}

func (f *fakeVersions) ListPending(_ context.Context) ([]sitemodel.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []sitemodel.Version{}
	for _, versions := range f.rows {
		for _, v := range versions {
			if v.Status == sitemodel.StatusPending {
				out = append(out, v)
			}
		}
	}
	return out, nil
}

func (f *fakeVersions) PruneVersions(context.Context, string) error { return nil }

// status returns a version's status, for the assertions.
func (f *fakeVersions) status(siteID string, version int) string {
	v, ok := f.rows[siteID][version]
	if !ok {
		return ""
	}
	return v.Status
}

// currentOf returns the version that is current for a site.
func (f *fakeVersions) currentOf(siteID string) int { return f.current[siteID] }

// countCurrent returns how many versions are current for a site.
//
// It is the assertion that matters most: a site with two current versions is
// a state no operator should ever have to look at.
func (f *fakeVersions) countCurrent(siteID string) int {
	n := 0
	for _, v := range f.rows[siteID] {
		if v.Status == sitemodel.StatusCurrent {
			n++
		}
	}
	return n
}

// fakeTrash is the recycle bin in memory.
type fakeTrash struct {
	rows map[string]sitemodel.Trash
	// deleteErr makes the removal of an entry fail, which is how the "the
	// archive worked but the row did not go" case is set up.
	deleteErr error
}

func newFakeTrash() *fakeTrash { return &fakeTrash{rows: map[string]sitemodel.Trash{}} }

func (f *fakeTrash) InsertTrash(_ context.Context, t sitemodel.Trash) error {
	if t.DeletedAt.IsZero() {
		t.DeletedAt = time.Now().UTC()
	}
	if t.ExpiresAt.IsZero() {
		t.ExpiresAt = t.DeletedAt.AddDate(0, 0, sitemodel.MaxTrashDays)
	}
	f.rows[t.ID] = t
	return nil
}

func (f *fakeTrash) GetTrash(_ context.Context, id string) (sitemodel.Trash, error) {
	t, ok := f.rows[id]
	if !ok {
		return sitemodel.Trash{}, sitemodel.ErrTrashNotFound
	}
	if t.Expired(time.Now().UTC()) {
		return sitemodel.Trash{}, sitemodel.ErrTrashExpired
	}
	return t, nil
}

func (f *fakeTrash) ListTrash(_ context.Context) ([]sitemodel.TrashMeta, error) {
	out := make([]sitemodel.TrashMeta, 0, len(f.rows))
	for _, t := range f.rows {
		out = append(out, t.Meta())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DeletedAt.After(out[j].DeletedAt) })
	return out, nil
}

func (f *fakeTrash) RestoreTrash(ctx context.Context, id string) (sitemodel.Trash, error) {
	t, err := f.GetTrash(ctx, id)
	if err != nil {
		return sitemodel.Trash{}, err
	}
	now := time.Now().UTC()
	t.RestoredAt = &now
	f.rows[id] = t
	return t, nil
}

func (f *fakeTrash) PurgeTrash(_ context.Context, before time.Time) ([]sitemodel.Trash, error) {
	out := []sitemodel.Trash{}
	for id, t := range f.rows {
		if !t.Restored() && t.ExpiresAt.Before(before) {
			out = append(out, t)
			delete(f.rows, id)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ExpiresAt.Before(out[j].ExpiresAt) })
	return out, nil
}

func (f *fakeTrash) DeleteTrash(_ context.Context, id string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	delete(f.rows, id)
	return nil
}

// ListUnrestoredTrash returns the entries that were never restored.
func (f *fakeTrash) ListUnrestoredTrash(_ context.Context) ([]sitemodel.Trash, error) {
	out := []sitemodel.Trash{}
	for _, t := range f.rows {
		if !t.Restored() {
			out = append(out, t)
		}
	}
	return out, nil
}

// MarkTrashFailed records that an entry could not be settled.
func (f *fakeTrash) MarkTrashFailed(_ context.Context, id, note string) error {
	t, ok := f.rows[id]
	if !ok {
		return sitemodel.ErrTrashNotFound
	}
	t.Note = note
	f.rows[id] = t
	return nil
}

// count returns how many entries the bin holds.
func (f *fakeTrash) count() int { return len(f.rows) }

// fakeArchiver retires a site.
//
// The archiveErr is what makes the "the configuration was archived but the
// row was not removed" case: the node did its part and the database refuses
// to do its part.
type fakeArchiver struct {
	called     []string
	archiveErr error
	// trashed marks the versions the archiver says are trashed.
	trashed map[string][]int
	// trashIDs records the trash entries the archiver was told about. It is
	// the assertion that the entry is written once: the store checks that the
	// entry exists, and does not write it again.
	trashIDs []string
	// store is the site table, when there is one. The archive removes the
	// row, the way the real transaction does.
	store *fakeStore
}

func newFakeArchiver() *fakeArchiver { return &fakeArchiver{trashed: map[string][]int{}} }

func (f *fakeArchiver) ArchiveSite(_ context.Context, siteID, trashID string) error {
	f.called = append(f.called, siteID)
	f.trashIDs = append(f.trashIDs, trashID)
	if f.archiveErr != nil {
		return f.archiveErr
	}
	f.trashed[siteID] = append(f.trashed[siteID], 1)
	if f.store != nil {
		f.store.deleteRow(siteID)
	}
	return nil
}

// fakeNode is the node link, in memory.
//
// It records the calls in order, because the order is what the six steps are
// about: a version has to be written down before the node is asked, and the
// node has to be asked before the version is committed.
type fakeNode struct {
	mu    sync.Mutex
	calls []string
	// confs records the configuration of each site.apply, in order.
	confs []string
	// applyErr makes site.apply fail.
	applyErr error
	// archiveErr makes site.archive fail.
	archiveErr error
	// unarchiveErr makes site.unarchive fail.
	unarchiveErr error
	// statErr makes site.stat fail, which is how "the node is offline" is
	// set up.
	statErr error
	// stat is what site.stat answers.
	stat statAnswer
	// dump is what site.read answers.
	dump string
	// applyBlock, when set, makes site.apply wait for it. It is how a test
	// holds a change inside the agent call, with the lock held, so the second
	// change is certainly refused rather than probably.
	applyBlock chan struct{}
}

type statAnswer struct {
	Exists bool
	SHA256 string
	Size   int64
}

func (f *fakeNode) Call(_ context.Context, name string, args json.RawMessage) (string, json.RawMessage, error) {
	f.mu.Lock()
	f.calls = append(f.calls, name)
	f.mu.Unlock()
	switch name {
	case "site.read":
		raw, _ := json.Marshal(map[string]any{"ok": true, "dump": f.dump, "bin": "/usr/sbin/nginx"})
		return "n1", raw, nil
	case "site.stat":
		if f.statErr != nil {
			return "n1", nil, f.statErr
		}
		raw, _ := json.Marshal(map[string]any{
			"ok": true, "exists": f.stat.Exists, "sha256": f.stat.SHA256, "size": f.stat.Size,
		})
		return "n1", raw, nil
	case "site.apply":
		var req struct {
			ID   string `json:"id"`
			Conf string `json:"conf"`
			Root string `json:"root"`
		}
		_ = json.Unmarshal(args, &req)
		f.mu.Lock()
		f.confs = append(f.confs, req.Conf)
		f.mu.Unlock()
		if f.applyBlock != nil {
			<-f.applyBlock
		}
		if f.applyErr != nil {
			return "n1", nil, f.applyErr
		}
		return "n1", json.RawMessage(`{"ok":true}`), nil
	case "site.archive":
		if f.archiveErr != nil {
			return "n1", nil, f.archiveErr
		}
		return "n1", json.RawMessage(`{"ok":true,"trash_path":"/var/lib/saopanel/site-trash/blog.1.conf"}`), nil
	case "site.purgeTrash":
		return "n1", json.RawMessage(`{"ok":true,"purged":true}`), nil
	case "site.unarchive":
		if f.unarchiveErr != nil {
			return "n1", nil, f.unarchiveErr
		}
		return "n1", json.RawMessage(`{"ok":true}`), nil
	case "site.delete":
		return "n1", json.RawMessage(`{"ok":true}`), nil
	default:
		return "n1", nil, errors.New("unexpected tool " + name)
	}
}

// count returns how many times a tool was called.
func (f *fakeNode) count(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == name {
			n++
		}
	}
	return n
}

// order returns the calls that change the host, in order.
func (f *fakeNode) order() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for _, c := range f.calls {
		if c != "site.read" && c != "site.stat" {
			out = append(out, c)
		}
	}
	return out
}

// joined renders the call order as one string, for a failure message.
func (f *fakeNode) joined() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, " ")
}
