package manifest

import "testing"

// TestManifestParsesUninstall: the shipped nginx manifest must produce a plan.
// A file that loads but yields an empty remove list was the shape of the bug
// that made an uninstall report success and delete nothing.
func TestManifestParsesUninstall(t *testing.T) {
	m := load(t, sample)
	if len(m.Uninstall.Remove) != 2 {
		t.Fatalf("remove = %v, want the two runtime paths", m.Uninstall.Remove)
	}
	if m.Path == "" {
		t.Fatal("Path is empty: a failed plan must be able to name its file")
	}
	if len(m.Uninstall.Keep) == 0 {
		t.Fatal("keep list was dropped")
	}
}

// TestLoadRejectsAnUnusablePlan: empty, escaping and broad plans are refused
// while loading, not at removal time.
func TestLoadRejectsAnUnusablePlan(t *testing.T) {
	cases := map[string]string{
		"empty remove":     "uninstall:\n  remove: []\n  keep: [/var/www]\n",
		"relative escape":  "uninstall:\n  remove: [../etc/shadow]\n  keep: [/var/www]\n",
		"placeholder dot":  "uninstall:\n  remove: ['{prefix}/../etc/shadow']\n  keep: [/var/www]\n",
		"climbing remove":  "uninstall:\n  remove: [/var/lib/saopanel/apps/../../etc/shadow]\n  keep: [/var/www]\n",
		"too broad remove": "uninstall:\n  remove: [/var]\n  keep: [/var/www]\n",
	}
	head := `id: nginx
name: Nginx
version: 1.31.9
build: sao-r1
runtime: systemd
install:
  type: tarball
  url: https://example.invalid/a.tar.gz
  sha256: "a11c5eeee2e257f4478f0e649f84b0040787d277d2d3e5233952aa6b6dcb80ad"
  size: 1388470
capabilities: [http_ssl]
services:
  - unit: saopanel-nginx
    ports: [80]
`
	for name, tail := range cases {
		dir := t.TempDir()
		path := dir + "/nginx.yaml"
		if err := writeFile(path, head+tail); err != nil {
			t.Fatalf("%s: write: %v", name, err)
		}
		if _, err := Load(path); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}
