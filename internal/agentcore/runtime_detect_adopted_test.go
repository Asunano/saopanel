package agentcore

// nginx's managed_by_panel has two sources: the panel's own package, and a
// distro nginx tied to the panel through the takeover's pointer symlink. The
// second is read from the filesystem only — nothing may be executed to decide
// it — and a foreign file or a link elsewhere is not adoption.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/paths"
	"saopanel/pkg/protocol"
)

type adoptedFixture struct {
	root     string
	confD    string
	httpD    string
	include  string
	siteConf string
	hostBin  string
	runner   *fakeRuntimeRunner
	detector *runtimeDetector
}

func newAdoptedFixture(t *testing.T) *adoptedFixture {
	t.Helper()
	root := t.TempDir()
	layout := paths.Under(root)
	confD := filepath.Join(root, "etc-nginx", "conf.d")
	httpD := filepath.Join(root, "etc-nginx", "http.d")
	for _, dir := range []string{confD, httpD, filepath.Dir(layout.NginxInclude()), layout.SiteConf()} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	hostBin := filepath.Join(root, "host", "nginx")
	if err := os.MkdirAll(filepath.Dir(hostBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hostBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRuntimeRunner{fn: func(name string, args []string) ([]byte, []byte, error) {
		if name == hostBin && strings.Join(args, " ") == "-v" {
			return []byte("nginx version: nginx/1.26.3\n"), nil, nil
		}
		t.Errorf("unexpected probe %s %v", name, args)
		return nil, nil, os.ErrNotExist
	}}
	spec := nginxRuntimeSpec(layout)
	// The package entry stays first so the panel-installed case is exercised
	// too; on a host without it the host binary answers.
	spec.Binaries.Paths = []string{filepath.Join(layout.AppCurrent("nginx"), "sbin", "nginx"), hostBin}
	spec.Binaries.Names = nil
	spec.ConfigDirs = nil
	detector := &runtimeDetector{
		root: root, runner: runner, systemdDir: filepath.Join(t.TempDir(), "missing"),
		siteConfDir: layout.SiteConf(), includePath: layout.NginxInclude(),
		nginxPointers: []string{
			filepath.Join(confD, "saopanel.conf"),
			filepath.Join(httpD, "saopanel.conf"),
		},
		specs: []runtimeSpec{spec},
	}
	return &adoptedFixture{
		root: root, confD: confD, httpD: httpD, include: layout.NginxInclude(),
		siteConf: layout.SiteConf(), hostBin: hostBin, runner: runner, detector: detector,
	}
}

func (f *adoptedFixture) writeInclude(t *testing.T, body string) {
	t.Helper()
	if err := os.WriteFile(f.include, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f *adoptedFixture) detect(t *testing.T) protocol.RuntimeStatus {
	t.Helper()
	out, err := f.detector.Detect(context.Background())
	if err != nil || len(out.Runtimes) != 1 {
		t.Fatalf("detect = %+v err=%v", out, err)
	}
	return out.Runtimes[0]
}

func TestRuntimeDetectNginxHostAdoptedViaConfD(t *testing.T) {
	f := newAdoptedFixture(t)
	f.writeInclude(t, includeBody(f.siteConf))
	if err := os.Symlink(f.include, filepath.Join(f.confD, "saopanel.conf")); err != nil {
		t.Fatal(err)
	}

	got := f.detect(t)
	if !got.ManagedByPanel || !got.Available || got.Binary != f.hostBin ||
		got.Version != "nginx/1.26.3" || got.VersionCode != "" {
		t.Fatalf("status = %+v", got)
	}
	// The managed answer came from the filesystem; the only exec is the same
	// version probe an unmanaged host gets, never -t or -T.
	if len(f.runner.calls) != 1 || strings.Join(f.runner.calls[0].args, " ") != "-v" {
		t.Fatalf("calls = %+v", f.runner.calls)
	}
}

func TestRuntimeDetectNginxHostAdoptedViaHTTPD(t *testing.T) {
	f := newAdoptedFixture(t)
	f.writeInclude(t, includeBody(f.siteConf))
	if err := os.Symlink(f.include, filepath.Join(f.httpD, "saopanel.conf")); err != nil {
		t.Fatal(err)
	}

	if got := f.detect(t); !got.ManagedByPanel || !got.Available || got.Version == "" {
		t.Fatalf("status = %+v", got)
	}
}

// A custom site.conf_dir / include path must be recognised too: the detector
// resolves them the same way the adopt step does.
func TestRuntimeDetectNginxAdoptedWithCustomSiteConfDir(t *testing.T) {
	f := newAdoptedFixture(t)
	customSite := filepath.Join(f.root, "custom-sites")
	customInclude := filepath.Join(f.root, "custom-include.conf")
	if err := os.MkdirAll(customSite, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(customInclude, []byte(includeBody(customSite)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(customInclude, filepath.Join(f.confD, "saopanel.conf")); err != nil {
		t.Fatal(err)
	}
	old := f.detector
	f.detector = newRuntimeDetector(f.root, SiteOptions{ConfDir: customSite, IncludePath: customInclude})
	f.detector.runner = f.runner
	f.detector.systemdDir = old.systemdDir
	f.detector.nginxPointers = []string{filepath.Join(f.confD, "saopanel.conf")}
	f.detector.specs = old.specs

	if got := f.detect(t); !got.ManagedByPanel || !got.Available {
		t.Fatalf("status = %+v", got)
	}
}

func TestRuntimeDetectNginxForeignPointerIsNotManaged(t *testing.T) {
	cases := map[string]func(t *testing.T, f *adoptedFixture){
		"regular file": func(t *testing.T, f *adoptedFixture) {
			if err := os.WriteFile(filepath.Join(f.confD, "saopanel.conf"),
				[]byte("# someone else's file\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"link elsewhere": func(t *testing.T, f *adoptedFixture) {
			other := filepath.Join(f.root, "other.conf")
			if err := os.WriteFile(other, []byte("include /elsewhere/*.conf;\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, filepath.Join(f.confD, "saopanel.conf")); err != nil {
				t.Fatal(err)
			}
		},
		"right link, foreign body": func(t *testing.T, f *adoptedFixture) {
			f.writeInclude(t, "# not the panel's include\n")
			if err := os.Symlink(f.include, filepath.Join(f.confD, "saopanel.conf")); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := newAdoptedFixture(t)
			setup(t, f)
			if got := f.detect(t); got.ManagedByPanel || !got.Available {
				t.Fatalf("status = %+v", got)
			}
		})
	}
}

func TestRuntimeDetectNginxNotAdopted(t *testing.T) {
	f := newAdoptedFixture(t)
	if got := f.detect(t); got.ManagedByPanel || !got.Available || got.Version == "" {
		t.Fatalf("status = %+v", got)
	}
}

// The panel's own package wins over whatever sits at the pointer, and is
// still never executed.
func TestRuntimeDetectNginxPanelInstallWinsOverPointer(t *testing.T) {
	f := newAdoptedFixture(t)
	current := paths.Under(f.root).AppCurrent("nginx")
	entry := filepath.Join(current, "sbin", "nginx")
	if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	writePackageManifest(t, current, "nginx", "1.31.9")
	if err := os.WriteFile(filepath.Join(f.confD, "saopanel.conf"),
		[]byte("# someone else's file\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := f.detect(t)
	if !got.ManagedByPanel || got.Binary != entry || got.Version != "1.31.9" || got.VersionCode != "managed" {
		t.Fatalf("status = %+v", got)
	}
	if len(f.runner.calls) != 0 {
		t.Fatalf("a managed package was executed: %+v", f.runner.calls)
	}
}

func TestHostNginxAdoptedIsFilesystemOnly(t *testing.T) {
	f := newAdoptedFixture(t)
	f.writeInclude(t, includeBody(f.siteConf))
	if err := os.Symlink(f.include, filepath.Join(f.confD, "saopanel.conf")); err != nil {
		t.Fatal(err)
	}
	// Any exec while deciding would be a regression: the check reads links.
	f.detector.runner = &fakeRuntimeRunner{fn: func(name string, args []string) ([]byte, []byte, error) {
		t.Errorf("the managed check executed %s %v", name, args)
		return nil, nil, os.ErrNotExist
	}}
	if !f.detector.hostNginxAdopted() {
		t.Fatal("an adopted host was not recognised")
	}
}
