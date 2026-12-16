package config

import (
	"fmt"
	"strings"
)

// normalizeMemoryProfile canonicalizes the panel memory profile. Empty means
// standard so an existing panel.yaml without the key keeps its behaviour.
func normalizeMemoryProfile(raw string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(raw))
	if p == "" {
		return "standard", nil
	}
	switch p {
	case "standard", "tiny":
		return p, nil
	default:
		return "", fmt.Errorf("memory_profile must be standard or tiny")
	}
}
