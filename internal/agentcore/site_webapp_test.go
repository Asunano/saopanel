package agentcore

import (
	"os"
	"os/user"
	"path/filepath"
	"testing"
)

func webAppFixture(t *testing.T) (*SiteManager, string, string) {
	t.Helper()
	root := t.TempDir()
	apps := filepath.Join(root, "apps")
	web := filepath.Join(root, "www")
	payload := filepath.Join(apps, "phpmyadmin", "5.2.2-sao-r1", "payload")
	if err := os.MkdirAll(filepath.Join(payload, "themes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(payload, "index.php"), []byte("<?php echo 1;"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(payload, "themes", "a.css"), []byte("body{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewSiteManager(SiteOptions{
		AppsRoot: apps, WebRoot: web, ConfDir: filepath.Join(root, "conf"),
		LogDir: filepath.Join(root, "log"), ServiceUser: "root",
	}, nil)
	m.lookupUser = func(string) (*user.User, error) { return &user.User{Uid: "0", Gid: "0"}, nil }
	return m, payload, filepath.Join(web, "phpmyadmin")
}

func TestStageWebAppCopiesAndReplacesOwnedRoot(t *testing.T) {
	m, payload, target := webAppFixture(t)
	res := m.StageWebApp(SiteWebAppRequest{ID: "phpmyadmin", PayloadDir: payload, TargetRoot: target})
	if !res.OK {
		t.Fatalf("stage: %s %s", res.Code, res.Msg)
	}
	body, err := os.ReadFile(filepath.Join(target, "index.php"))
	if err != nil || string(body) != "<?php echo 1;" {
		t.Fatalf("index.php = %q, %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(target, webAppMarker)); err != nil {
		t.Fatalf("marker: %v", err)
	}

	// A second stage replaces a root this app owns.
	if err := os.WriteFile(filepath.Join(payload, "index.php"), []byte("<?php echo 2;"), 0o644); err != nil {
		t.Fatal(err)
	}
	res = m.StageWebApp(SiteWebAppRequest{ID: "phpmyadmin", PayloadDir: payload, TargetRoot: target})
	if !res.OK {
		t.Fatalf("restage: %s %s", res.Code, res.Msg)
	}
	body, _ = os.ReadFile(filepath.Join(target, "index.php"))
	if string(body) != "<?php echo 2;" {
		t.Fatalf("restage did not replace: %q", body)
	}
}

func TestStageWebAppRefusesForeignRoot(t *testing.T) {
	m, payload, _ := webAppFixture(t)
	web := filepath.Dir(filepath.Join(m.opts.WebRoot, "phpmyadmin"))
	// A foreign directory is never replaced.
	foreign := filepath.Join(web, "blog")
	if err := os.MkdirAll(foreign, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(foreign, "index.html"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := m.StageWebApp(SiteWebAppRequest{ID: "phpmyadmin", PayloadDir: payload, TargetRoot: foreign})
	if res.OK || res.Code != "root_exists" {
		t.Fatalf("foreign root: %+v", res)
	}
	if body, _ := os.ReadFile(filepath.Join(foreign, "index.html")); string(body) != "mine" {
		t.Fatal("foreign root was modified")
	}
}

func TestStageWebAppRejectsEscapingPayload(t *testing.T) {
	root := t.TempDir()
	apps := filepath.Join(root, "apps")
	web := filepath.Join(root, "www")
	if err := os.MkdirAll(filepath.Join(root, "outside"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := NewSiteManager(SiteOptions{AppsRoot: apps, WebRoot: web, ServiceUser: "root"}, nil)
	res := m.StageWebApp(SiteWebAppRequest{
		ID: "phpmyadmin", PayloadDir: filepath.Join(root, "outside"),
		TargetRoot: filepath.Join(web, "phpmyadmin"),
	})
	if res.OK || res.Code != "args_invalid" {
		t.Fatalf("outside payload accepted: %+v", res)
	}
}

func TestRemoveWebAppRootOnlyWithMarker(t *testing.T) {
	root := t.TempDir()
	web := filepath.Join(root, "www")
	target := filepath.Join(web, "phpmyadmin")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	m := NewSiteManager(SiteOptions{AppsRoot: filepath.Join(root, "apps"), WebRoot: web}, nil)
	if res := m.RemoveWebAppRoot(SiteWebAppRequest{ID: "phpmyadmin", TargetRoot: target}); res.OK {
		t.Fatal("removed a root without a marker")
	}
	if err := os.WriteFile(filepath.Join(target, webAppMarker), []byte("phpmyadmin\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := m.RemoveWebAppRoot(SiteWebAppRequest{ID: "phpmyadmin", TargetRoot: target}); !res.OK {
		t.Fatalf("remove: %s %s", res.Code, res.Msg)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("root still exists")
	}
}
