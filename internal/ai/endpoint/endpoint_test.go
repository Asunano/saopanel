package endpoint

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
)

type baseURLCase struct {
	Name      string `json:"name"`
	Input     string `json:"input"`
	Valid     bool   `json:"valid"`
	Canonical string `json:"canonical"`
}

func TestNormalizeBaseURL(t *testing.T) {
	// The same file feeds web/scripts/check-base-url.mjs: the browser form and
	// the server cannot silently grow two different URL rules.
	raw, err := os.ReadFile("testdata/baseurl_cases.json")
	if err != nil {
		t.Fatalf("read cases: %v", err)
	}
	var cases []baseURLCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatalf("decode cases: %v", err)
	}
	if len(cases) < 20 {
		t.Fatalf("only %d shared cases", len(cases))
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			got, err := NormalizeBaseURL(tc.Input)
			if !tc.Valid {
				if err == nil {
					t.Fatalf("NormalizeBaseURL(%q) accepted as %q", tc.Input, got)
				}
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("NormalizeBaseURL(%q) error = %v, want ErrInvalid", tc.Input, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeBaseURL(%q): %v", tc.Input, err)
			}
			if tc.Canonical != "" && got != tc.Canonical {
				t.Fatalf("NormalizeBaseURL(%q) = %q, want %q", tc.Input, got, tc.Canonical)
			}
		})
	}
}
