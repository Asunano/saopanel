package policy

// Concurrency under -race: AddGrant appends to the rule list while the request
// path decides paths and the AI reads roots. The test is the acceptance item —
// 10 readers, 1 writer, 1000 iterations each, no race report and no panic from
// a torn slice header.

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// readLoop runs one reader for 1000 iterations. mode picks Decide, Roots or
// ExpandRoots so the three read paths are all exercised under the writer.
func readLoop(t *testing.T, p *Policy, mode int, target string) {
	t.Helper()
	for j := 0; j < 1000; j++ {
		switch mode {
		case 0:
			if d := p.Decide(target, ModeWrite); !d.Allowed {
				t.Errorf("managed path denied: %s", d.Reason)
				return
			}
		case 1:
			if len(p.Roots(ZoneManaged)) == 0 {
				t.Error("managed ring empty")
				return
			}
		case 2:
			if _, err := p.ExpandRoots([]string{PlaceholderManaged}); err != nil {
				t.Errorf("ExpandRoots: %v", err)
				return
			}
		}
	}
}

func TestConcurrentReadAndGrantAreRaceFree(t *testing.T) {
	// A real directory, so Decide resolves parents instead of failing at
	// unresolvable_parent and testing nothing.
	dir := t.TempDir()
	p := New(Options{Extra: []Grant{{
		Path: dir, Mode: "rw", Zone: string(ZoneManaged), Source: "user",
	}}})
	target := filepath.Join(dir, "site", "index.html")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(target, []byte("hello"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	var wg sync.WaitGroup

	// Readers: the three ways the panel reads the allowlist.
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			readLoop(t, p, i%3, target)
		}(i)
	}

	// Writer: one goroutine adds and revokes grants while the readers run.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 1000; j++ {
			path := filepath.Join(dir, fmt.Sprintf("grants/g%d", j%50))
			if err := p.AddGrant(Grant{Path: path, Mode: "rw", Zone: string(ZoneWorkspace), Source: "user"}); err != nil {
				t.Errorf("AddGrant: %v", err)
				return
			}
		}
	}()

	wg.Wait()

	// The writes landed: the workspace ring grew past its built-ins.
	if got := len(p.Roots(ZoneWorkspace)); got <= 5 {
		t.Fatalf("workspace roots = %d, expected the grants to accumulate", got)
	}
}
