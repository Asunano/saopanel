package database

import (
	"context"
	"testing"
)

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
		{ProbeInput{Engine: "mysql", Host: "::1", User: "ro", Password: "p@ss", Database: "a/b"},
			"mysql://ro:p%40ss@[::1]:3306/a%2Fb"},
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

// TestProbeAuditsFailure: a probe is an authenticated request to connect
// somewhere; a refusal is exactly the event the trail needs.
func TestProbeAuditsFailure(t *testing.T) {
	h := newHarness(t)
	sink := captureAudit(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := h.module.Probe(ctx, ProbeInput{
		Engine: "mysql", DSN: "mysql://ro:p@192.0.2.1:3306/shop",
	})
	if res.OK {
		t.Fatal("a canceled probe reported success")
	}
	if !sink.has("database.probe") {
		t.Fatal("the failed probe was not audited")
	}
}

// TestProbeRejectsUnsupportedInputs keeps the cheap refusals off the network.
func TestProbeRejectsUnsupportedInputs(t *testing.T) {
	m := &Module{}
	if res := m.Probe(context.Background(), ProbeInput{Engine: "sqlite", DSN: "x"}); res.Code != CodeEngine {
		t.Fatalf("sqlite probe code = %q", res.Code)
	}
	if res := m.Probe(context.Background(), ProbeInput{Engine: "mysql"}); res.Code != CodeDSNInvalid {
		t.Fatalf("empty probe code = %q", res.Code)
	}
}
