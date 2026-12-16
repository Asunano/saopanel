package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestAIExecAllowParsesAndNormalizes(t *testing.T) {
	cfg, err := Load(writeTemp(t, `ai:
  enabled: true
  exec:
    allow: [" /usr/bin/stat ", "/bin/echo", "/usr/bin/stat", "", "   "]
`))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want := []string{"/usr/bin/stat", "/bin/echo"}
	if !reflect.DeepEqual(cfg.AI.Exec.Allow, want) {
		t.Fatalf("ai.exec.allow = %v, want %v", cfg.AI.Exec.Allow, want)
	}
	if !cfg.AIEnabled() {
		t.Fatal("ai.enabled should remain on")
	}

	empty, err := Load(writeTemp(t, "ai:\n  enabled: true\n"))
	if err != nil {
		t.Fatalf("load without exec: %v", err)
	}
	if len(empty.AI.Exec.Allow) != 0 {
		t.Fatalf("absent ai.exec.allow = %v, want empty", empty.AI.Exec.Allow)
	}
}

func TestAIExecAllowRejectsInvalidEntries(t *testing.T) {
	invalid := []string{
		"usr/bin/stat",
		"./stat",
		"/usr/bin/../bin/stat",
		"/usr/bin/..",
		"/usr/bin//stat",
		"/usr/bin/st\x00at",
		"/" + strings.Repeat("a", 512),
	}
	for _, item := range invalid {
		cfg := Config{AI: AI{Exec: AIExec{Allow: []string{item}}}}
		if err := cfg.validate(); err == nil {
			t.Fatalf("ai.exec.allow %q accepted, want an error", item)
		}
	}
	if _, err := Load(writeTemp(t, "ai:\n  exec:\n    allow:\n      - usr/bin/stat\n")); err == nil {
		t.Fatal("Load accepted a relative ai.exec.allow entry")
	}
	if _, err := Load(writeTemp(t, "ai:\n  exec:\n    allow:\n      - /usr/bin/../bin/stat\n")); err == nil {
		t.Fatal("Load accepted an ai.exec.allow entry with ..")
	}
}
