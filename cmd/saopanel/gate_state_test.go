package main

import (
	"errors"
	"strings"
	"testing"

	"saopanel/internal/config"
	"saopanel/internal/gate"
)

// TestGateStateIsOneTruth pins the startup line to exactly one statement about
// the entrance. The bug it guards: resolve() logged "entrance gate disabled"
// while logStarted() logged gate=true for the same process, so an operator
// reading the journal could not tell whether the panel was reachable.
func TestGateStateIsOneTruth(t *testing.T) {
	off, on := false, true
	tests := []struct {
		name    string
		enabled *bool
		path    string
		want    string
	}{
		{name: "disabled", enabled: &off, path: "k3fn9x2a1b", want: "off"},
		{name: "on", enabled: &on, path: "k3fn9x2a1b", want: "on path=/*** ttl=86400"},
		{name: "on without a door", enabled: &on, path: "", want: "on path=unset (all 404 except /healthz) ttl=86400"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var cfg config.Config
			cfg.Security.Entrance = config.Entrance{
				Enabled: tc.enabled,
				Path:    tc.path,
				GateTTL: "24h",
			}
			st, err := gate.New(cfg)
			if err != nil && !errors.Is(err, gate.ErrNoPath) {
				t.Fatalf("gate.New: %v", err)
			}
			b := &boot{entrance: st}
			if got := b.gateState(); got != tc.want {
				t.Fatalf("gateState() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestGateStateNeverLeaksThePath is 06 §3.2.1: the journal must not become the
// list of doors the gate exists to hide.
func TestGateStateNeverLeaksThePath(t *testing.T) {
	on := true
	const path = "k3fn9x2a1b"
	var cfg config.Config
	cfg.Security.Entrance = config.Entrance{Enabled: &on, Path: path, GateTTL: "24h"}
	st, err := gate.New(cfg)
	if err != nil {
		t.Fatalf("gate.New: %v", err)
	}
	b := &boot{entrance: st}
	if got := b.gateState(); strings.Contains(got, path) {
		t.Fatalf("gateState() = %q leaks the entrance path", got)
	}
}
