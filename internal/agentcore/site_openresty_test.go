package agentcore

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/agentapi"
)

// OpenResty provides the same web-server capability as nginx but ships
// sbin/openresty; the site manager must resolve whichever app the store
// activated instead of reporting nginx_missing.
func TestSiteManagerResolvesOpenRestyApp(t *testing.T) {
	root := t.TempDir()
	cur := filepath.Join(root, "openresty", "current")
	bin := filepath.Join(cur, "sbin", "openresty")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := NewSiteManager(SiteOptions{AppsRoot: root, ServiceUser: "saopanel"}, nil)
	target, err := m.nginx()
	if err != nil {
		t.Fatalf("nginx resolution: %v", err)
	}
	if target.bin != bin || !target.owned || target.user != "saopanel" {
		t.Fatalf("target = %+v", target)
	}
	if len(target.args) != 4 || target.args[0] != "-c" ||
		target.args[1] != filepath.Join(cur, "conf", "nginx.conf") ||
		target.args[2] != "-p" || target.args[3] != cur {
		t.Fatalf("args = %v", target.args)
	}
	if got, code, msg := m.NginxStatus(); got != bin || code != "" || msg != "" {
		t.Fatalf("status = %q %q %q", got, code, msg)
	}
}

func TestSiteManagerOpenRestyBinFallback(t *testing.T) {
	root := t.TempDir()
	cur := filepath.Join(root, "openresty", "current")
	bin := filepath.Join(cur, "sbin", "nginx")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := NewSiteManager(SiteOptions{AppsRoot: root}, nil)
	target, err := m.nginx()
	if err != nil || target.bin != bin || !target.owned {
		t.Fatalf("target = %+v err=%v", target, err)
	}
}

// Applying a site on an OpenResty-only node must test and reload through the
// OpenResty binary with its own -c/-p, and must not write a distro nginx
// include pointer because the app config already includes site-conf.
func TestSiteApplyUsesOpenRestyTarget(t *testing.T) {
	base := t.TempDir()
	appRoot := filepath.Join(base, "apps")
	cur := filepath.Join(appRoot, "openresty", "current")
	bin := filepath.Join(cur, "sbin", "openresty")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fake := &fakeNginx{}
	m := NewSiteManager(SiteOptions{
		AppsRoot:    appRoot,
		ConfDir:     filepath.Join(base, "site-conf"),
		IncludePath: filepath.Join(base, "nginx", "conf.d", "saopanel.conf"),
		WebRoot:     filepath.Join(base, "www"),
		LogDir:      filepath.Join(base, "logs", "sites"),
		TrashDir:    filepath.Join(base, "trash"),
	}, nil)
	m.run = fake.run
	m.lookupUser = noServiceUser
	root := filepath.Join(base, "www", "blog")
	res := m.Apply(context.Background(), SiteApplyRequest{ID: "blog", Conf: "server { listen 80; }\n", Root: root})
	if !res.OK {
		t.Fatalf("apply failed: %+v", res)
	}
	reloaded := false
	for i, c := range fake.calls {
		if fake.bins[i] != bin || !strings.Contains(strings.Join(c, " "), cur) {
			t.Fatalf("call %d = %s %v, want the OpenResty target", i, fake.bins[i], c)
		}
		if len(c) >= 2 && c[len(c)-2] == "-s" && c[len(c)-1] == "reload" {
			reloaded = true
		}
	}
	if !reloaded {
		t.Fatalf("openresty was not reloaded: %v", fake.calls)
	}
	if _, err := os.Stat(m.opts.IncludePath); !os.IsNotExist(err) {
		t.Fatalf("owned OpenResty must not need the distro include pointer: err=%v", err)
	}
}

// The site list carries the real resolution result, so a node with neither app
// nor PATH nginx reports not-ready instead of the UI hardcoding ready.
func TestAPISiteListReportsNginxResolution(t *testing.T) {
	fx := newSiteFixture(t)
	root := t.TempDir()
	cur := filepath.Join(root, "openresty", "current")
	bin := filepath.Join(cur, "sbin", "openresty")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fx.s.agent.site = NewSiteManager(SiteOptions{AppsRoot: root}, nil)
	rec := apiDo(t, fx.s, http.MethodGet, apiPathSites, apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	list := dataAs[agentapi.SiteList](t, envelopeOf(t, rec))
	if list.Nginx == nil || !list.Nginx.OK || list.Nginx.Bin != bin || list.Nginx.Code != "" {
		t.Fatalf("nginx status = %+v, want bin %s", list.Nginx, bin)
	}
}
