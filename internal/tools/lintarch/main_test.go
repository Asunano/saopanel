package main

import "testing"

func TestNormalizeRelUsesSlash(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "windows", in: `internal\jobs\database.go`, want: "internal/jobs/database.go"},
		{name: "mixed", in: `internal/jobs\database.go`, want: "internal/jobs/database.go"},
		{name: "slash", in: "internal/jobs/database.go", want: "internal/jobs/database.go"},
		{name: "nested", in: `internal\core\safety\pipeline\files.go`, want: "internal/core/safety/pipeline/files.go"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizeRel(tt.in); got != tt.want {
				t.Fatalf("normalizeRel(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
