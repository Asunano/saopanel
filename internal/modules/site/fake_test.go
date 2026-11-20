package site

// A store and a node link, in memory. Every test in this package runs without a
// database, a socket or an nginx: the rules are the thing under test.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"

	sitemodel "saopanel/internal/site"
)

type fakeStore struct {
	rows    map[string]sitemodel.Site
	saveErr error
}

func newFakeStore() *fakeStore { return &fakeStore{rows: map[string]sitemodel.Site{}} }

func (f *fakeStore) Save(_ context.Context, v sitemodel.Site) (sitemodel.Site, error) {
	if f.saveErr != nil {
		return sitemodel.Site{}, f.saveErr
	}
	f.rows[v.ID] = v
	return v, nil
}

func (f *fakeStore) Get(_ context.Context, id string) (sitemodel.Site, error) {
	v, ok := f.rows[id]
	if !ok {
		return sitemodel.Site{}, sitemodel.ErrNotFound
	}
	return v, nil
}

func (f *fakeStore) List(context.Context) ([]sitemodel.Site, error) {
	out := make([]sitemodel.Site, 0, len(f.rows))
	for _, v := range f.rows {
		out = append(out, v)
	}
	return out, nil
}

func (f *fakeStore) Delete(_ context.Context, id string) error {
	delete(f.rows, id)
	return nil
}

func (f *fakeStore) DomainOwner(_ context.Context, domain, exceptID string) (string, error) {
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

// fakeCaller answers the three agent tools and records the order.
type fakeCaller struct {
	calls     []string
	conf      []string
	applyErr  error
	deleteErr error
	dump      string
	readCode  string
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
	m := New(Deps{
		Store:   st,
		ConfDir: "/var/lib/saopanel/site-conf",
		WebRoot: "/www",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if c != nil {
		m.SetAgent(c)
	}
	return m
}

func wantSite() sitemodel.Site {
	return sitemodel.Site{ID: "blog", Name: "博客", Domains: []string{"example.com"}}
}
