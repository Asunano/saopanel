package appinstall

import (
	"strings"
	"testing"

	"saopanel/internal/appstore/manifest"
)

// TestUnitRunsAsTheServiceAccount: the unit must not run nginx as root, must
// grant exactly the one capability it needs to bind 80, and must not use a
// PIDFile (the managed config keeps nginx in the foreground).
func TestUnitRunsAsTheServiceAccount(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	app := appFor(h, tarball(t, "ok"), "https://example.invalid/a.tar.gz")
	body, err := h.inst.unitBody(app)
	if err != nil {
		t.Fatalf("unitBody: %v", err)
	}

	for _, want := range []string{
		"Type=simple\n",
		"User=" + h.inst.serviceUser + "\n",
		"Group=" + h.inst.serviceUser + "\n",
		"AmbientCapabilities=CAP_NET_BIND_SERVICE\n",
		"CapabilityBoundingSet=CAP_NET_BIND_SERVICE\n",
		"ExecStart=" + h.inst.Current("nginx") + "/sbin/nginx -c " + h.inst.Current("nginx") + "/conf/nginx.conf -p " + h.inst.Current("nginx") + "\n",
		"WantedBy=multi-user.target\n",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("unit is missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "PIDFile") {
		t.Fatalf("unit still pins a PIDFile:\n%s", body)
	}
	if strings.Contains(body, "Type=forking") {
		t.Fatalf("unit still forks:\n%s", body)
	}
	// Every path in an Exec line has to be absolute: the unit does not inherit
	// the installer's working directory.
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "Exec") && strings.Contains(line, " .") {
			t.Fatalf("relative argument in %q", line)
		}
	}
}

// TestUnitBodyRendersManifestRuntime: a second app with a different executable,
// test command, reload signal and no capabilities is rendered without any
// nginx branch.
func TestUnitBodyRendersManifestRuntime(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	app := manifest.Manifest{
		ID: "php-fpm", Name: "PHP-FPM", Version: "8.3.0", Build: "sao-r1",
		Runtime: manifest.Runtime{
			Kind:             "systemd",
			Executable:       "sbin/php-fpm",
			Args:             []string{"-F", "-y", "{prefix}/etc/php83/php-fpm.conf"},
			TestArgs:         []string{"-t", "-y", "{prefix}/etc/php83/php-fpm.conf"},
			ReloadSignal:     "USR2",
			RuntimeDirectory: "saopanel/php",
		},
		Services: []manifest.Service{{Unit: "saopanel-php-fpm"}},
	}
	body, err := h.inst.unitBody(app)
	if err != nil {
		t.Fatalf("unitBody: %v", err)
	}
	prefix := h.inst.Current("php-fpm")
	for _, want := range []string{
		"ExecStartPre=" + prefix + "/sbin/php-fpm -t -y " + prefix + "/etc/php83/php-fpm.conf\n",
		"ExecStart=" + prefix + "/sbin/php-fpm -F -y " + prefix + "/etc/php83/php-fpm.conf\n",
		"ExecReload=/bin/kill -USR2 $MAINPID\n",
		"RuntimeDirectory=saopanel/php\n",
		"WorkingDirectory=" + prefix + "\n",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("unit is missing %q:\n%s", want, body)
		}
	}
	for _, forbidden := range []string{"nginx", "CAP_NET_BIND_SERVICE", "AmbientCapabilities"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("unit still contains %q:\n%s", forbidden, body)
		}
	}
}

// TestUnitBodyRejectsInvalidRuntime: the manifest is the only place an app can
// name a binary, so every bad shape is refused before a unit is written.
func TestUnitBodyRejectsInvalidRuntime(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	base := manifest.Manifest{
		ID: "bad", Name: "Bad", Version: "1.0.0", Build: "sao-r1",
		Runtime: manifest.Runtime{Kind: "systemd", Executable: "sbin/app"},
	}
	cases := map[string]func(*manifest.Manifest){
		"absolute":         func(m *manifest.Manifest) { m.Runtime.Executable = "/sbin/app" },
		"dot dot":          func(m *manifest.Manifest) { m.Runtime.Executable = "../app" },
		"inner dot dot":    func(m *manifest.Manifest) { m.Runtime.Executable = "sbin/../app" },
		"empty executable": func(m *manifest.Manifest) { m.Runtime.Executable = "" },
		"unknown signal":   func(m *manifest.Manifest) { m.Runtime.ReloadSignal = "FROB" },
		"unknown cap":      func(m *manifest.Manifest) { m.Runtime.Capabilities = []string{"sys_admin"} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			app := base
			mutate(&app)
			if _, err := h.inst.unitBody(app); err == nil {
				t.Fatal("invalid runtime was rendered")
			}
		})
	}
}

// TestUnitRunsAsTheManifestUser: an app that executes other people's code names
// its own account. The panel account can read the data directory, so a unit
// that runs site PHP as saopanel hands every site the panel's database, its AI
// master key and the node token.
func TestUnitRunsAsTheManifestUser(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	app := manifest.Manifest{
		ID: "php-fpm", Name: "PHP-FPM", Version: "8.3.0", Build: "sao-r1",
		Runtime: manifest.Runtime{
			Kind:       "systemd",
			Executable: "sbin/php-fpm",
			User:       "www-php",
		},
		Services: []manifest.Service{{Unit: "saopanel-php-fpm"}},
	}
	body, err := h.inst.unitBody(app)
	if err != nil {
		t.Fatalf("unitBody: %v", err)
	}
	for _, want := range []string{"User=www-php\n", "Group=www-php\n"} {
		if !strings.Contains(body, want) {
			t.Fatalf("unit is missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "User="+h.inst.serviceUser+"\n") {
		t.Fatalf("unit still runs as the panel account:\n%s", body)
	}
}

// TestUnitUsesTheManifestGroup: a database server runs as its own account but
// in the shared saopanel-db group. The runtime directory is 0770 so the panel
// can reach the socket without owning the process.
func TestUnitUsesTheManifestGroup(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	app := manifest.Manifest{
		ID: "mariadb", Name: "MariaDB", Version: "11.4.2", Build: "sao-r1",
		Runtime: manifest.Runtime{
			Kind:             "systemd",
			Executable:       "sbin/mariadbd",
			User:             "mysql",
			Group:            "saopanel-db",
			RuntimeDirectory: "saopanel/mariadb",
		},
		Services: []manifest.Service{{Unit: "saopanel-mariadb"}},
	}
	body, err := h.inst.unitBody(app)
	if err != nil {
		t.Fatalf("unitBody: %v", err)
	}
	for _, want := range []string{
		"User=mysql\n",
		"Group=saopanel-db\n",
		"RuntimeDirectory=saopanel/mariadb\n",
		"RuntimeDirectoryMode=0770\n",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("unit is missing %q:\n%s", want, body)
		}
	}
}
