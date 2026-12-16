package paths

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestEverythingIsUnderOneRoot: the whole point of the package is that a single
// value moves the tree, and that no accessor reaches outside it.
func TestEverythingIsUnderOneRoot(t *testing.T) {
	t.Cleanup(func() { SetRoot("") })
	SetRoot("/tmp/saopanel-test-root")
	root := "/tmp/saopanel-test-root"

	for name, got := range map[string]string{
		"bin":               Bin(),
		"etc":               Etc(),
		"manifests":         Manifests(),
		"units":             Units(),
		"apps":              Apps(),
		"data":              Data(),
		"state":             State(),
		"www":               WWW(),
		"log":               Log(),
		"panel config":      PanelConfig(),
		"agent config":      AgentConfig(),
		"agent token":       AgentToken(),
		"agent api token":   AgentAPIToken(),
		"nginx include":     NginxInclude(),
		"db":                DB(),
		"node db":           NodeDB(),
		"node token":        NodeToken(),
		"ai key":            AIKey(),
		"panel private key": PanelPrivateKey(),
		"agent panel key":   AgentPanelPubKey(),
		"database secrets":  DatabaseSecrets(),
		"docker root":       DockerRoot(),
		"docker data":       DockerData(),
		"compose root":      ComposeRoot(),
		"binds root":        BindsRoot(),
		"compose backups":   ComposeBackupsRoot(),
		"project backups":   ProjectBackupsRoot(),
		"container backups": ContainerBackupsRoot(),
		"site conf":         SiteConf(),
		"site trash":        SiteTrash(),
		"certs":             Certs(),
		"acme":              Acme(),
		"backups":           Backups(),
		"snapshots":         Snapshots(),
		"work":              Work(),
		"app":               App("nginx"),
		"app version":       AppVersion("nginx", "1.31.9-sao-r4"),
		"app current":       AppCurrent("nginx"),
		"app data":          AppData("mysql"),
		"site root":         SiteRoot("blog"),
		"site log":          SiteLog("blog", "access"),
		"app log":           AppLog("php-fpm"),
		"layout":            LayoutFile(),
	} {
		if !filepath.IsAbs(got) {
			t.Fatalf("%s = %q, want an absolute path", name, got)
		}
		if rel, err := filepath.Rel(root, got); err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			t.Fatalf("%s = %q, want it under %s", name, got, root)
		}
	}
}

// TestDockerLayoutIsCanonical pins the P11 tree: every panel-owned Docker path
// hangs off <root>/docker, and the old <root>/compose is not one of them.
func TestDockerLayoutIsCanonical(t *testing.T) {
	l := Under("/srv/saopanel")
	want := map[string]string{
		"docker root":       "/srv/saopanel/docker",
		"docker data":       "/srv/saopanel/docker/data",
		"compose root":      "/srv/saopanel/docker/compose",
		"binds root":        "/srv/saopanel/docker/binds",
		"compose backups":   "/srv/saopanel/docker/backups/compose",
		"project backups":   "/srv/saopanel/docker/backups/projects",
		"container backups": "/srv/saopanel/docker/backups/containers",
	}
	got := map[string]string{
		"docker root":       l.DockerRoot(),
		"docker data":       l.DockerData(),
		"compose root":      l.ComposeRoot(),
		"binds root":        l.BindsRoot(),
		"compose backups":   l.ComposeBackupsRoot(),
		"project backups":   l.ProjectBackupsRoot(),
		"container backups": l.ContainerBackupsRoot(),
	}
	for name, wantPath := range want {
		if got[name] != wantPath {
			t.Fatalf("%s = %q, want %q", name, got[name], wantPath)
		}
	}
	if l.ComposeRoot() == filepath.Join(l.Root(), "compose") {
		t.Fatal("compose root must not be the legacy <root>/compose")
	}
}

// TestRootFallsBackToTheDeploymentDefault: a panel started without --root and
// without SAOPANEL_ROOT still has one answer, not a scattering of defaults.
func TestRootFallsBackToTheDeploymentDefault(t *testing.T) {
	t.Cleanup(func() { SetRoot("") })
	t.Setenv("SAOPANEL_ROOT", "")
	t.Setenv("SAOPANEL_DATA", "")
	SetRoot("")
	if got := Root(); got != DefaultRoot {
		t.Fatalf("Root() = %q, want %q", got, DefaultRoot)
	}
	if got := DB(); got != filepath.Join(DefaultRoot, "state", "saopanel.db") {
		t.Fatalf("DB() = %q", got)
	}
}

// TestRootIsCleanedAndPinned: a trailing slash must not produce "//" in every
// derived path, and the pin must survive the call.
func TestRootIsCleanedAndPinned(t *testing.T) {
	t.Cleanup(func() { SetRoot("") })
	SetRoot("/tmp/saopanel-test-root/")
	if got := DB(); got != "/tmp/saopanel-test-root/state/saopanel.db" {
		t.Fatalf("DB() = %q", got)
	}
}

// TestPointersStayOutsideTheRoot: systemd, the host nginx and /run are the three
// places the host dictates. If one of them ever moves inside the root, that is a
// layout change and this test is the reminder.
func TestPointersStayOutsideTheRoot(t *testing.T) {
	t.Cleanup(func() { SetRoot("") })
	SetRoot("/tmp/saopanel-test-root")
	for name, got := range map[string]string{
		"run dir":    RunDir(),
		"unit dir":   UnitDir(),
		"nginx conf": NginxConfDir(),
	} {
		if filepath.IsAbs(got) && len(got) > len("/tmp/saopanel-test-root") &&
			got[:len("/tmp/saopanel-test-root")] == "/tmp/saopanel-test-root" {
			t.Fatalf("%s = %q, it must not live under the root", name, got)
		}
	}
}

// TestPHPSocketChecksTheVersionFirst: the socket path is built from the version,
// so a version that is not a version must not become a path.
func TestPHPSocketChecksTheVersionFirst(t *testing.T) {
	got, ok := PHPSocket("8.3")
	if !ok || got != "/run/saopanel/php/php-fpm83.sock" {
		t.Fatalf("PHPSocket(8.3) = %q, %v", got, ok)
	}
	for _, bad := range []string{"", "8", "../../etc", "8.3/../../x", "8.3;rm"} {
		if p, ok := PHPSocket(bad); ok {
			t.Fatalf("PHPSocket(%q) = %q, want refusal", bad, p)
		}
	}
}

// TestUnderCarriesItsOwnRoot: a caller that holds a root (the policy with an
// injected data directory, a test) derives paths from it without touching the
// process's root. This is what keeps policy tests from writing to /opt.
func TestUnderCarriesItsOwnRoot(t *testing.T) {
	t.Cleanup(func() { SetRoot("") })
	SetRoot("/opt/elsewhere")

	l := Under("/tmp/saopanel-under/")
	if l.Root() != "/tmp/saopanel-under" {
		t.Fatalf("Root = %q", l.Root())
	}
	if got := l.DB(); got != "/tmp/saopanel-under/state/saopanel.db" {
		t.Fatalf("DB = %q", got)
	}
	if got := l.SiteRoot("blog"); got != "/tmp/saopanel-under/www/blog" {
		t.Fatalf("SiteRoot = %q", got)
	}
	if Under("").Root() != DefaultRoot {
		t.Fatalf("Under(\"\") = %q, want the deployment default", Under("").Root())
	}
}

// TestRootReadsTheDocumentedEnvironmentVariable: the help text promises
// SAOPANEL_ROOT, so the command line has to honour it without a flag.
func TestRootReadsTheDocumentedEnvironmentVariable(t *testing.T) {
	t.Cleanup(func() { SetRoot("") })
	SetRoot("")
	t.Setenv("SAOPANEL_DATA", "")
	t.Setenv("SAOPANEL_ROOT", "/tmp/saopanel-env-root")
	if got := Root(); got != "/tmp/saopanel-env-root" {
		t.Fatalf("Root() = %q", got)
	}
	// A pinned root still wins: SetRoot is what serve() does with -root.
	SetRoot("/tmp/saopanel-pinned")
	if got := Root(); got != "/tmp/saopanel-pinned" {
		t.Fatalf("Root() = %q, want the pin", got)
	}
}

// TestPanelKeyPaths: the signing seed is a secret under state/secrets and the
// public half is published to the agent under etc/agent. Both names are part
// of the layout, so an operator can back up or rotate them by name.
func TestPanelKeyPaths(t *testing.T) {
	t.Cleanup(func() { SetRoot("") })
	SetRoot("/srv/saopanel")

	l := Under("/srv/saopanel")
	if got, want := l.PanelPrivateKey(), filepath.Join("/srv/saopanel", "state", "secrets", "panel_ed25519.key"); got != want {
		t.Fatalf("PanelPrivateKey() = %q, want %q", got, want)
	}
	if got, want := l.AgentPanelPubKey(), filepath.Join("/srv/saopanel", "etc", "agent", "panel_ed25519.pub"); got != want {
		t.Fatalf("AgentPanelPubKey() = %q, want %q", got, want)
	}
	if dir := filepath.Dir(l.PanelPrivateKey()); dir != l.Secrets() {
		t.Fatalf("private key directory = %q, want Secrets() = %q", dir, l.Secrets())
	}
	if dir := filepath.Dir(l.AgentPanelPubKey()); dir != l.AgentDir() {
		t.Fatalf("public key directory = %q, want AgentDir() = %q", dir, l.AgentDir())
	}
	if got := PanelPrivateKey(); got != l.PanelPrivateKey() {
		t.Fatalf("package PanelPrivateKey() = %q, want %q", got, l.PanelPrivateKey())
	}
	if got := AgentPanelPubKey(); got != l.AgentPanelPubKey() {
		t.Fatalf("package AgentPanelPubKey() = %q, want %q", got, l.AgentPanelPubKey())
	}
	if l.PanelPrivateKey() == l.AgentPanelPubKey() {
		t.Fatal("private and public key paths are the same file")
	}
}
