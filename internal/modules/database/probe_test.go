package database

import "testing"

// TestProbeInputComposesTheURLForm: the structured form has to produce a string
// the server accepts. `user:pass@host:port/db` looks right and is rejected by the
// Go driver, which wants tcp(...) around the address — so the form composes the
// URL form the panel documents and lets parseRemoteDSN do the conversion.
func TestProbeInputComposesTheURLForm(t *testing.T) {
	cases := []struct {
		in   ProbeInput
		want string
	}{
		{ProbeInput{Engine: "mysql", Host: "127.0.0.1", Port: "3306", User: "ro", Password: "p", Database: "shop"},
			"mysql://ro:p@127.0.0.1:3306/shop"},
		{ProbeInput{Engine: "mysql", Host: "127.0.0.1", User: "ro", Database: "shop"},
			"mysql://ro:@127.0.0.1:3306/shop"},
		{ProbeInput{Engine: "postgres", Host: "db", User: "pg", Password: "p", Database: "app"},
			"postgres://pg:p@db:5432/app"},
		{ProbeInput{Engine: "mysql", Host: "db", Database: "app"},
			"mysql://db:3306/app"},
		{ProbeInput{Engine: "mysql", DSN: "mysql://x:y@h/db", Host: "ignored"},
			"mysql://x:y@h/db"},
	}
	for _, c := range cases {
		if got := c.in.DSNString(); got != c.want {
			t.Fatalf("DSNString() = %q, want %q", got, c.want)
		}
	}
	// Every composed string must be one the parser accepts.
	for _, c := range cases {
		if _, err := parseRemoteDSN(c.in.Engine, c.in.DSNString()); err != nil {
			t.Fatalf("%q was refused: %v", c.in.DSNString(), err)
		}
	}
	if got := (ProbeInput{Engine: "mysql", Host: "h"}).DSNString(); got != "" {
		t.Fatalf("a dsn without a database = %q, want empty", got)
	}
}
