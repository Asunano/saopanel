package docker

import "testing"

func TestContainerAllowlistExactPrefixAndAll(t *testing.T) {
	m := New(Deps{Enabled: true, AllowedContainers: []string{"web", "job-*"}})
	for _, name := range []string{"web", "job-1", "job-worker-2"} {
		if !m.allowed(name) {
			t.Fatalf("%q must be allowed", name)
		}
	}
	for _, name := range []string{"db", "webhook", "/web/x"} {
		if m.allowed(name) {
			t.Fatalf("%q must be denied", name)
		}
	}
	all := New(Deps{Enabled: true, AllowAll: true})
	if !all.allowed("anything") {
		t.Fatal("allow_all must allow a resolved name")
	}
}
