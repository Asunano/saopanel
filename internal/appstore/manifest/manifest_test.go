package manifest

import (
	"os"
	"strings"
	"testing"
)

const sample = `id: nginx
name: Nginx
version: 1.31.9
build: sao-r1
runtime: systemd
install:
  type: tarball
  url: https://github.com/o/r/releases/download/nginx-v1.31.9-sao-r1/nginx-1.31.9-sao-r1-linux-amd64.tar.gz
  mirrors:
    - https://dl.example.com/apps/nginx/1.31.9-sao-r1/nginx-1.31.9-sao-r1-linux-amd64.tar.gz
    - https://github.com/o/r/releases/download/nginx-v1.31.9-sao-r1/nginx-1.31.9-sao-r1-linux-amd64.tar.gz
  sha256: "a11c5eeee2e257f4478f0e649f84b0040787d277d2d3e5233952aa6b6dcb80ad"
  size: 1388470
capabilities: [http_ssl, http_v2]
services:
  - unit: saopanel-nginx
    ports: [80, 443]
uninstall:
  remove:
    - "{prefix}"
    - /etc/systemd/system/saopanel-nginx.service
  keep:
    - /var/saopanel/site-conf
`

func load(t *testing.T, body string) Manifest {
	t.Helper()
	dir := t.TempDir()
	path := dir + "/nginx.yaml"
	if err := writeFile(path, body); err != nil {
		t.Fatalf("write: %v", err)
	}
	m, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return m
}

func writeFile(path, body string) error { return os.WriteFile(path, []byte(body), 0o644) }

// TestLoadKeepsEveryField the installer reads.
func TestLoadKeepsEveryField(t *testing.T) {
	m := load(t, sample)
	if m.ID != "nginx" || m.Version != "1.31.9" || m.Build != "sao-r1" {
		t.Fatalf("identity = %+v", m)
	}
	if m.Install.Size != 1388470 || len(m.Install.SHA256) != 64 {
		t.Fatalf("install = %+v", m.Install)
	}
	if m.Dir() != "1.31.9-sao-r1" {
		t.Fatalf("Dir = %q", m.Dir())
	}
	if got := m.Services[0].Unit; got != "saopanel-nginx" {
		t.Fatalf("unit = %q", got)
	}
	if len(m.Uninstall.Keep) != 1 {
		t.Fatalf("keep = %v", m.Uninstall.Keep)
	}
}

// TestRuntimeScalarIsReadableButNotInstallable pins the migration policy: an
// old manifest keeps loading, but the installer refuses it until the app is
// re-rendered with runtime.executable.
func TestRuntimeScalarIsReadableButNotInstallable(t *testing.T) {
	m := load(t, sample)
	if m.Runtime.Executable != "" {
		t.Fatalf("legacy runtime gained an executable: %+v", m.Runtime)
	}
	if err := m.Runtime.ValidateForInstall(); err == nil {
		t.Fatal("a legacy scalar runtime was accepted for install")
	}
}

// TestRuntimeMappingParses: the new form carries the executable, test command,
// reload signal and Linux capabilities.
func TestRuntimeMappingParses(t *testing.T) {
	body := strings.Replace(sample, "runtime: systemd", `runtime:
  kind: systemd
  executable: sbin/nginx
  args: ["-c", "{prefix}/conf/nginx.conf", "-p", "{prefix}"]
  test_args: ["-t", "-c", "{prefix}/conf/nginx.conf", "-p", "{prefix}"]
  reload_signal: HUP
  runtime_directory: saopanel/php
  capabilities: [net_bind_service]`, 1)
	m := load(t, body)
	if m.Runtime.Executable != "sbin/nginx" || m.Runtime.ReloadSignal != "HUP" {
		t.Fatalf("runtime = %+v", m.Runtime)
	}
	if len(m.Runtime.Args) != 4 || len(m.Runtime.TestArgs) != 5 {
		t.Fatalf("args(%d) = %+v test(%d) = %+v", len(m.Runtime.Args), m.Runtime.Args,
			len(m.Runtime.TestArgs), m.Runtime.TestArgs)
	}
	if got := m.Runtime.SystemdCapabilities(); len(got) != 1 || got[0] != "CAP_NET_BIND_SERVICE" {
		t.Fatalf("capabilities = %v", got)
	}
	if m.Runtime.RuntimeDirectory != "saopanel/php" {
		t.Fatalf("runtime_directory = %q", m.Runtime.RuntimeDirectory)
	}
	if err := m.Runtime.ValidateForInstall(); err != nil {
		t.Fatalf("mapped runtime refused: %v", err)
	}
}

func TestRuntimeLogDirValidation(t *testing.T) {
	body := strings.Replace(sample, "runtime: systemd", "runtime:\n  executable: sbin/nginx\n  log_dir: /var/log/saopanel", 1)
	if err := load(t, body).Runtime.Validate(); err != nil {
		t.Fatalf("valid log dir refused: %v", err)
	}
	bad := Runtime{Kind: "systemd", Executable: "sbin/nginx", LogDir: "../../etc"}
	if err := bad.Validate(); err == nil {
		t.Fatal("relative log dir accepted")
	}
}

// TestRuntimeRejectsUnsafeFields: a manifest is root-owned, but an executable
// path or signal is still not allowed to escape the app tree or name an
// arbitrary signal.
func TestRuntimeRejectsUnsafeFields(t *testing.T) {
	cases := map[string]string{
		"absolute": "/sbin/nginx",
		"dot dot":  "../nginx",
		"inner ..": "sbin/../nginx",
		"colon":    "C:/nginx",
	}
	for name, executable := range cases {
		t.Run(name, func(t *testing.T) {
			body := strings.Replace(sample, "runtime: systemd", "runtime:\n  executable: "+executable, 1)
			path := t.TempDir() + "/nginx.yaml"
			if err := writeFile(path, body); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatalf("unsafe executable %q was accepted", executable)
			}
		})
	}
	for name, runtime := range map[string]string{
		"signal": "runtime:\n  executable: sbin/nginx\n  reload_signal: FROB",
		"cap":    "runtime:\n  executable: sbin/nginx\n  capabilities: [sys_admin]",
		"arg":    "runtime:\n  executable: sbin/nginx\n  args: [\"{unknown}\"]",
		"dir":    "runtime:\n  executable: sbin/nginx\n  runtime_directory: ../run",
	} {
		t.Run(name, func(t *testing.T) {
			body := strings.Replace(sample, "runtime: systemd", runtime, 1)
			path := t.TempDir() + "/nginx.yaml"
			if err := writeFile(path, body); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatalf("invalid runtime %q was accepted", runtime)
			}
		})
	}
}

// TestSourcesOrderAndDedupe: GitHub first, then the mirrors, and a mirror that
// repeats the canonical URL is not visited twice.
func TestSourcesOrderAndDedupe(t *testing.T) {
	m := load(t, sample)
	got := m.Sources("amd64")
	if len(got) != 2 {
		t.Fatalf("sources = %v", got)
	}
	if !strings.HasPrefix(got[0], "https://github.com/") {
		t.Fatalf("first source = %q", got[0])
	}
	if !strings.HasPrefix(got[1], "https://dl.example.com/") {
		t.Fatalf("second source = %q", got[1])
	}
	if !strings.HasSuffix(got[0], "/nginx-1.31.9-sao-r1-linux-amd64.tar.gz") {
		t.Fatalf("artefact name = %q", got[0])
	}
}

// TestCompatibleRejectsAnotherArch: a manifest that names amd64 must not be
// installed on arm64, even if the bytes would run under emulation.
func TestCompatibleRejectsAnotherArch(t *testing.T) {
	m := load(t, sample)
	if err := m.Compatible("x86_64"); err != nil {
		t.Fatalf("amd64 host: %v", err)
	}
	if err := m.Compatible("aarch64"); err == nil {
		t.Fatal("arm64 host accepted an amd64 artefact")
	}
}

// TestValidateRejectsUnfinishedReleases: every placeholder and every impossible
// value the installer would otherwise have to guess about.
func TestValidateRejectsUnfinishedReleases(t *testing.T) {
	cases := map[string]string{
		"placeholder url": strings.Replace(sample,
			"https://github.com/o/r/releases", "https://github.com/<org>/<repo>/releases", 1),
		"bad build":              strings.Replace(sample, "sao-r1", "r1", 1),
		"too many version parts": strings.Replace(sample, "version: 1.31.9", "version: 1.31.9.1.1", 1),
		"unit not ours":          strings.Replace(sample, "unit: saopanel-nginx", "unit: nginx", 1),
		"no size":                strings.Replace(sample, "size: 1388470", "size: 0", 1),
		"short sha":              strings.Replace(sample, "a11c5eeee2e257f4478f0e649f84b0040787d277d2d3e5233952aa6b6dcb80ad", "abc", 1),
		"template left":          strings.Replace(sample, "sha256: \"a11c", "sha256: \"<a11c", 1),
		"remove root":            strings.Replace(sample, `"{prefix}"`, `"/"`, 1),
	}
	for name, body := range cases {
		dir := t.TempDir()
		path := dir + "/nginx.yaml"
		if err := writeFile(path, body); err != nil {
			t.Fatalf("%s: write: %v", name, err)
		}
		if _, err := Load(path); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}

// TestFourPartVersion: OpenResty publishes 1.31.9.1, so the manifest identity
// accepts two to four numeric parts (the first three are not always enough).
func TestFourPartVersion(t *testing.T) {
	m := load(t, strings.Replace(sample, "version: 1.31.9", "version: 1.31.9.1", 1))
	if m.Version != "1.31.9.1" {
		t.Fatalf("version = %q", m.Version)
	}
}

// TestUninstallPathsCanFollowTheAppsRoot: {prefix} and a relative path are
// resolved by the installer, so a manifest does not bake in /var/lib/saopanel.
func TestUninstallPathsCanFollowTheAppsRoot(t *testing.T) {
	for _, body := range []string{
		strings.Replace(sample, `"{prefix}"`, `"1.31.9-sao-r1"`, 1),
		strings.Replace(sample, `"{prefix}"`, `"{prefix}/conf"`, 1),
	} {
		m := load(t, body)
		if err := m.ValidateUninstallPlan(); err != nil {
			t.Fatalf("valid uninstall path refused: %v", err)
		}
	}
}

// TestUninstallPathsRejectEscape: a relative or placeholder path may name
// something below the app root, never a parent.
func TestUninstallPathsRejectEscape(t *testing.T) {
	for _, bad := range []string{`"../etc"`, `"../../etc"`, `"{prefix}/../etc"`, `"{prefix}/.."`} {
		body := strings.Replace(sample, `"{prefix}"`, bad, 1)
		path := t.TempDir() + "/nginx.yaml"
		if err := writeFile(path, body); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Fatalf("escaping uninstall path %s was accepted", bad)
		}
	}
}

// TestLoadRejectsUnknownField: a typo in a release is a broken release.
func TestLoadRejectsUnknownField(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/nginx.yaml"
	if err := writeFile(path, sample+"\nunknown_key: 1\n"); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("unknown field accepted")
	}
}

// TestLoadDirMissingIsEmpty: a panel with no packages still starts.
func TestLoadDirMissingIsEmpty(t *testing.T) {
	got, err := LoadDir(t.TempDir() + "/absent")
	if err != nil || len(got) != 0 {
		t.Fatalf("LoadDir = %v, %v", got, err)
	}
}

// multi is a release that ships two architectures in one document, which is what
// a published tag produces: same version, two files, two checksums.
const multi = `id: nginx
name: Nginx
version: 1.31.9
build: sao-r1
runtime: systemd
install:
  type: tarball
  mirrors:
    - https://dl.example.com/apps/nginx/1.31.9-sao-r1/nginx-1.31.9-sao-r1-linux-amd64.tar.gz
  artefacts:
    - arch: amd64
      url: https://github.com/o/r/releases/download/nginx-v1.31.9-sao-r1/nginx-1.31.9-sao-r1-linux-amd64.tar.gz
      sha256: "1111111111111111111111111111111111111111111111111111111111111111"
      size: 1388470
    - arch: arm64
      url: https://github.com/o/r/releases/download/nginx-v1.31.9-sao-r1/nginx-1.31.9-sao-r1-linux-arm64.tar.gz
      sha256: "2222222222222222222222222222222222222222222222222222222222222222"
      size: 1300000
services:
  - unit: saopanel-nginx
    ports: [80]
uninstall:
  remove:
    - /var/lib/saopanel/apps/nginx/1.31.9-sao-r1
`

// TestMultiArtefactRelease: one manifest, two architectures, and the installer
// gets the size and the checksum of the file that belongs on the host it is on.
// The flat form could not express this: a single sha256 for two tarballs is a
// release that fails its own checksum on one of the two architectures.
func TestMultiArtefactRelease(t *testing.T) {
	m := load(t, multi)
	for arch, want := range map[string]struct {
		sha  string
		size int64
	}{
		"amd64":   {"1111", 1388470},
		"arm64":   {"2222", 1300000},
		"aarch64": {"2222", 1300000}, // GOARCH spellings are normalised
	} {
		art, ok := m.ArtefactFor(arch)
		if !ok {
			t.Fatalf("%s: no artefact", arch)
		}
		if !strings.HasPrefix(art.SHA256, want.sha) || art.Size != want.size {
			t.Fatalf("%s: artefact = %+v", arch, art)
		}
		if err := m.Compatible(arch); err != nil {
			t.Fatalf("%s: %v", arch, err)
		}
	}
	if got := m.Sources("arm64"); len(got) != 2 ||
		!strings.HasSuffix(got[0], "-linux-arm64.tar.gz") || !strings.HasSuffix(got[1], "-linux-arm64.tar.gz") {
		t.Fatalf("arm64 sources = %v", got)
	}
}

// TestMultiArtefactRejectsHalfFinished: the checksums and the sizes are the
// whole point of the table, so a missing one is a broken release.
func TestMultiArtefactRejectsHalfFinished(t *testing.T) {
	cases := map[string][2]string{
		"placeholder url": {"https://github.com/o/r/releases/download/nginx-v1.31.9-sao-r1/nginx-1.31.9-sao-r1-linux-arm64.tar.gz", "https://github.com/<org>/r/releases/download/nginx-v1.31.9-sao-r1/nginx-1.31.9-sao-r1-linux-arm64.tar.gz"},
		"wrong arch name": {"-linux-arm64.tar.gz", "-linux-armv7.tar.gz"},
		"no size":         {"size: 1300000", "size: 0"},
		"short sha":       {"2222222222222222222222222222222222222222222222222222222222222222", "222"},
		"arch twice":      {"arch: arm64", "arch: amd64"},
		"flat and table":  {"  artefacts:", "  url: https://example.com/x-linux-amd64.tar.gz\n  sha256: \"3333333333333333333333333333333333333333333333333333333333333333\"\n  size: 1\n  artefacts:"},
	}
	for name, repl := range cases {
		dir := t.TempDir()
		path := dir + "/nginx.yaml"
		if err := writeFile(path, strings.Replace(multi, repl[0], repl[1], 1)); err != nil {
			t.Fatalf("%s: write: %v", name, err)
		}
		if _, err := Load(path); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}

// TestRuntimeUserMustBeAnOwnAccount: a manifest may name the account its unit
// and workers run as, but not root -- a unit running as root is the one mistake
// this field must not be able to express.
func TestRuntimeUserMustBeAnOwnAccount(t *testing.T) {
	body := strings.Replace(sample, "runtime: systemd",
		"runtime:\n  executable: sbin/php-fpm\n  user: www-php", 1)
	if got := load(t, body).Runtime.User; got != "www-php" {
		t.Fatalf("runtime.user = %q", got)
	}
	for name, user := range map[string]string{
		"root":      "root",
		"uppercase": "Web",
		"dash":      "-x",
		"dot":       "www.php",
		"too long":  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	} {
		t.Run(name, func(t *testing.T) {
			path := t.TempDir() + "/app.yaml"
			body := strings.Replace(sample, "runtime: systemd",
				"runtime:\n  executable: sbin/php-fpm\n  user: "+user, 1)
			if err := writeFile(path, body); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatalf("runtime.user %q was accepted", user)
			}
		})
	}
}
