package manifest

import (
	"strings"
	"testing"
)

// TestRuntimeGroupMustBeAnOwnGroup: a database package names the shared group
// its socket and data directory use. root is refused for the same reason as
// runtime.user, and the name has the same account-name shape.
func TestRuntimeGroupMustBeAnOwnGroup(t *testing.T) {
	body := strings.Replace(sample, "runtime: systemd",
		"runtime:\n  executable: sbin/mariadbd\n  user: mysql\n  group: saopanel-db", 1)
	if got := load(t, body).Runtime.Group; got != "saopanel-db" {
		t.Fatalf("runtime.group = %q", got)
	}
	for name, group := range map[string]string{
		"root":      "root",
		"uppercase": "Saopanel-db",
		"dash":      "-x",
		"dot":       "saopanel.db",
		"too long":  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	} {
		t.Run(name, func(t *testing.T) {
			path := t.TempDir() + "/app.yaml"
			body := strings.Replace(sample, "runtime: systemd",
				"runtime:\n  executable: sbin/mariadbd\n  group: "+group, 1)
			if err := writeFile(path, body); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatalf("runtime.group %q was accepted", group)
			}
		})
	}
}
