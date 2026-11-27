package site

// A store and a node link, in memory. Every test in this package runs without a
// database, a socket or an nginx: the rules are the thing under test.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"

	"saopanel/internal/paths"
	sitemodel "saopanel/internal/site"
)

type fakeStore struct {
	mu      sync.Mutex
	rows    map[string]sitemodel.Site
	saveErr error
}

func newFakeStore() *fakeStore { return &fakeStore{rows: map[string]sitemodel.Site{}} }

func (f *fakeStore) Save(_ context.Context, v sitemodel.Site) (sitemodel.Site, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.saveErr != nil {
		return sitemodel.Site{}, f.saveErr
	}
	// The version is the version history's business: an update does not move
	// it, because the version a site is on is decided by the transaction that
	// wrote its configuration. This mirrors the real store, where the commit
	// moves it and the save does not.
	if old, ok := f.rows[v.ID]; ok && v.Version == 0 {
		v.Version = old.Version
	}
	if v.Version == 0 {
		v.Version = 1
	}
	f.rows[v.ID] = v
	return v, nil
}

func (f *fakeStore) Get(_ context.Context, id string) (sitemodel.Site, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.rows[id]
	if !ok {
		return sitemodel.Site{}, sitemodel.ErrNotFound
	}
	return v, nil
}

func (f *fakeStore) List(context.Context) ([]sitemodel.Site, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]sitemodel.Site, 0, len(f.rows))
	for _, v := range f.rows {
		out = append(out, v)
	}
	return out, nil
}

func (f *fakeStore) Delete(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.rows, id)
	return nil
}

func (f *fakeStore) DomainOwner(_ context.Context, domain, exceptID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.rows {
		if v.ID == exceptID {
			continue
		}
		for _, d := range v.Domains {
			if d == domain {
				return v.ID, nil
			}
		}
	}
	return "", nil
}

// setVersion updates the row the version transaction points at. It is used by
// the fake version store so a concurrent test never writes the map directly.
func (f *fakeStore) setVersion(id string, version int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if row, ok := f.rows[id]; ok {
		row.Version = version
		f.rows[id] = row
	}
}

// deleteRow removes the row the fake archiver retires.
func (f *fakeStore) deleteRow(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.rows, id)
}

// fakeCaller answers the three agent tools and records the order.
type fakeCaller struct {
	calls     []string
	conf      []string
	applyErr  error
	deleteErr error
	dump      string
	readCode  string
	// archiveErr makes the archive fail, which is how "the host refused to
	// give the configuration up" is set up.
	archiveErr error
	// archived records the sites that were archived.
	archived []string
}

func (f *fakeCaller) Call(_ context.Context, name string, args json.RawMessage) (string, json.RawMessage, error) {
	f.calls = append(f.calls, name)
	switch name {
	case "site.read":
		if f.readCode != "" {
			return "n1", nil, &sitemodel.Error{CodeName: f.readCode, Msg: "no dump"}
		}
		raw, _ := json.Marshal(map[string]any{"ok": true, "dump": f.dump, "bin": "/usr/sbin/nginx"})
		return "n1", raw, nil
	case "site.apply":
		var req struct {
			ID, Conf, Root string
		}
		_ = json.Unmarshal(args, &req)
		f.conf = append(f.conf, req.Conf)
		if f.applyErr != nil {
			return "n1", nil, f.applyErr
		}
		return "n1", json.RawMessage(`{"ok":true}`), nil
	case "site.delete":
		if f.deleteErr != nil {
			return "n1", nil, f.deleteErr
		}
		return "n1", json.RawMessage(`{"ok":true}`), nil
	case "site.archive":
		if f.archiveErr != nil {
			return "n1", nil, f.archiveErr
		}
		var req struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(args, &req)
		f.archived = append(f.archived, req.ID)
		return "n1", json.RawMessage(`{"ok":true,"trash_path":"` + paths.SiteTrash() + "/" + req.ID + `.1.conf"}`), nil
	case "site.unarchive":
		return "n1", json.RawMessage(`{"ok":true}`), nil
	case "site.stat":
		return "n1", json.RawMessage(`{"ok":true,"exists":false}`), nil
	default:
		return "n1", nil, errors.New("unexpected tool " + name)
	}
}

// only returns the calls that change the host, which is what the order
// assertions are about (a read is not a write).
func (f *fakeCaller) only() []string {
	out := make([]string, 0, len(f.calls))
	for _, c := range f.calls {
		if c != "site.read" {
			out = append(out, c)
		}
	}
	return out
}

func newTestModule(t *testing.T, st *fakeStore, c *fakeCaller) *Module {
	t.Helper()
	versions := newFakeVersions()
	versions.store = st
	trash := newFakeTrash()
	archiver := newFakeArchiver()
	archiver.store = st
	m := New(Deps{
		Store:    st,
		Versions: versions,
		Trash:    trash,
		Archiver: archiver,
		ConfDir:  paths.SiteConf(),
		WebRoot:  paths.WWW(),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if c != nil {
		m.SetAgent(c)
	}
	return m
}

func wantSite() sitemodel.Site {
	return sitemodel.Site{ID: "blog", Name: "博客", Domains: []string{"example.com"}}
}
