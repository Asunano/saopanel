package manifest

// The two things a manifest can say beyond "here are the bytes": what shape the
// install takes, and what has to exist before it can work.

import (
	"strings"
	"testing"
)

// TestFilesKindIsAnInstallShape: a files app has bytes and nothing that runs.
// Declaring an executable or a unit for it would start a second process that no
// part of the panel owns.
func TestFilesKindIsAnInstallShape(t *testing.T) {
	files := strings.Replace(sample, "runtime: systemd", "kind: files\nruntime: {}", 1)
	files = strings.Replace(files, "services:\n  - unit: saopanel-nginx\n    ports: [80, 443]\n", "", 1)
	files = strings.Replace(files, "    - /etc/systemd/system/saopanel-nginx.service\n", "", 1)
	if m := load(t, files); !m.IsFiles() {
		t.Fatalf("kind = %q, want files", m.Kind)
	}
	for name, body := range map[string]string{
		"executable": strings.Replace(sample, "runtime: systemd",
			"kind: files\nruntime:\n  executable: sbin/php-fpm", 1),
		"services": strings.Replace(sample, "services:", "kind: files\nservices:", 1),
		"kind":     strings.Replace(sample, "runtime: systemd", "kind: webapp\nruntime: {}", 1),
	} {
		t.Run(name, func(t *testing.T) {
			path := t.TempDir() + "/app.yaml"
			if err := writeFile(path, body); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatalf("%s was accepted for kind files", name)
			}
		})
	}
}

// TestRequiresMustBeCapabilityNames: the store refuses a requirement no provider
// could ever satisfy.
func TestRequiresMustBeCapabilityNames(t *testing.T) {
	body := strings.Replace(sample, "capabilities:", "requires: [web-server, php83_fpm, mysql]\ncapabilities:", 1)
	m := load(t, body)
	if len(m.Requires) != 3 {
		t.Fatalf("requires = %v", m.Requires)
	}
	for _, bad := range []string{"Web Server", "", "-x", strings.Repeat("a", 40)} {
		t.Run(bad, func(t *testing.T) {
			path := t.TempDir() + "/app.yaml"
			body := strings.Replace(sample, "capabilities:", "requires: [\""+bad+"\"]\ncapabilities:", 1)
			if err := writeFile(path, body); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatalf("requires %q was accepted", bad)
			}
		})
	}
}
