package jobs

import "testing"

// TestChildArgvShape: only "saopanel job --spec <abs>/spec.json" may start a
// process. Everything else is a bug or an injection, and both must be refused
// before fork.
func TestChildArgvShape(t *testing.T) {
	good := []string{"job", "--spec", "/var/lib/saopanel/jobs/j1/spec.json"}
	if err := validChildArgv("/usr/local/bin/saopanel", "/usr/local/bin/saopanel", good); err != nil {
		t.Fatalf("valid argv rejected: %v", err)
	}
	// The binary is a deployment constant, so a fixture script is fine; what
	// must be refused is an argv a request could have shaped.
	if err := validChildArgv("/tmp/script.sh", "/tmp/script.sh", good); err != nil {
		t.Fatalf("fixture binary rejected: %v", err)
	}
	cases := map[string]struct {
		bin  string
		args []string
	}{
		"shell":           {"/bin/sh", []string{"job", "--spec", "/d/spec.json"}},
		"apt":             {"/usr/bin/apt", []string{"job", "--spec", "/d/spec.json"}},
		"relative binary": {"saopanel", good},
		"extra arg":       {"/usr/local/bin/saopanel", []string{"job", "--spec", "/d/spec.json", "; rm -rf /"}},
		"other verb":      {"/usr/local/bin/saopanel", []string{"serve", "--spec", "/d/spec.json"}},
		"no --spec":       {"/usr/local/bin/saopanel", []string{"job", "/d/spec.json"}},
		"relative spec":   {"/usr/local/bin/saopanel", []string{"job", "--spec", "spec.json"}},
		"not a spec file": {"/usr/local/bin/saopanel", []string{"job", "--spec", "/etc/passwd"}},
		"empty":           {"/usr/local/bin/saopanel", nil},
	}
	for name, c := range cases {
		if err := validChildArgv(c.bin, "/usr/local/bin/saopanel", c.args); err == nil {
			t.Fatalf("%s: accepted %q %q", name, c.bin, c.args)
		}
	}
}
