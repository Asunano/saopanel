package providerpolicy

import (
	"errors"
	"testing"

	"saopanel/internal/ai/endpoint"
)

func rows() []Row {
	return []Row{
		{ID: "a", Kind: "openai", BaseURL: "https://api.example.com", Model: "gpt", Enabled: true},
		{ID: "b", Kind: "openai", BaseURL: "https://api.example.com/v1/", Model: "gpt", Enabled: true},
		{ID: "c", Kind: "openai", BaseURL: "https://other.example.com/v1", Model: "gpt", Enabled: false},
	}
}

func TestLegacyRowCanOnlyBeDisabled(t *testing.T) {
	if err := CheckExisting(rows()[0], true, false); !errors.Is(err, endpoint.ErrInvalid) {
		t.Fatalf("enabling a legacy row = %v, want ErrInvalid", err)
	}
	if err := CheckExisting(rows()[0], false, false); err != nil {
		t.Fatalf("disabling a legacy row: %v", err)
	}
	if err := CheckExisting(rows()[0], false, true); !errors.Is(err, endpoint.ErrInvalid) {
		t.Fatalf("rekeying a legacy row = %v, want ErrInvalid", err)
	}
	if err := CheckExisting(rows()[1], true, true); err != nil {
		t.Fatalf("a legal row was treated as legacy: %v", err)
	}
}

func TestMatchUsesExactThenCanonical(t *testing.T) {
	if i, ok := Match(rows(), "openai", "https://api.example.com", "gpt"); !ok || i != 0 {
		t.Fatalf("legacy exact match = %d, %v", i, ok)
	}
	if i, ok := Match(rows(), "openai", "https://api.example.com/v1", "gpt"); !ok || i != 1 {
		t.Fatalf("canonical trailing-slash match = %d, %v", i, ok)
	}
	if i, ok := Match(rows(), "openai", "https://api.example.com/v1/", "gpt"); !ok || i != 1 {
		t.Fatalf("trailing-slash input should find row b, got %d, %v", i, ok)
	}
	if _, ok := Match(rows(), "openai", "https://api.example.com/v1beta", "gpt"); ok {
		t.Fatal("a different endpoint matched an old row")
	}
	if _, ok := Match(rows(), "ollama", "https://api.example.com/v1", "gpt"); ok {
		t.Fatal("a different kind matched")
	}
}

func TestValidMatchesEndpoint(t *testing.T) {
	cases := []string{
		"https://api.example.com/v1",
		"https://api.example.com/v1/",
		"https://api.example.com",
		"https://api.example.com/v1beta",
	}
	for _, raw := range cases {
		_, err := endpoint.NormalizeBaseURL(raw)
		if got := Valid(raw); got != (err == nil) {
			t.Fatalf("Valid(%q) = %v, endpoint error = %v", raw, got, err)
		}
	}
}
