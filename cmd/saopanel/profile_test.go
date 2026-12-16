package main

import (
	"testing"

	"saopanel/internal/config"
)

func TestMemoryProfileSelection(t *testing.T) {
	cases := []struct {
		name     string
		profile  string
		override bool
		want     string
	}{
		{name: "default", profile: "", want: "standard"},
		{name: "standard", profile: "standard", want: "standard"},
		{name: "tiny from config", profile: "tiny", want: "tiny"},
		{name: "cli override", profile: "standard", override: true, want: "tiny"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := memoryProfile(config.Config{MemoryProfile: tc.profile}, tc.override)
			if p.Name != tc.want {
				t.Fatalf("profile = %q, want %q", p.Name, tc.want)
			}
		})
	}
}
