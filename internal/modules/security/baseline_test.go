package security

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/store"
)

func TestBaselineAggregatesSourcesAndRisks(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	notAfter := now.Add(10 * 24 * time.Hour).UnixMilli()
	_, err = db.SQL().Exec(`INSERT INTO sp_site_certificates
		(site_id, primary_domain, domains, status, not_after, updated_at)
		VALUES (?,?,?,?,?,?)`,
		"site-1", "example.com", `["example.com"]`, "valid", notAfter, now.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}

	procRoot := t.TempDir()
	writeFixture(t, filepath.Join(procRoot, "net", "tcp"), tcpFixture)
	m := New(Deps{
		DB: db.SQL(), DataDir: t.TempDir(), PanelListen: "0.0.0.0:8080",
		ProcRoot: procRoot, SSHConfigDir: t.TempDir(), FirewallRoot: t.TempDir(),
		Now: func() time.Time { return now },
	})
	got := m.Baseline(context.Background())
	if got.Overall != OverallRisk {
		t.Fatalf("overall = %q, findings = %+v", got.Overall, got.Findings)
	}
	if !got.Certificates.Available || len(got.Certificates.Items) != 1 {
		t.Fatalf("certificates = %+v", got.Certificates)
	}
	if got.Certificates.Expiring != 1 || got.Certificates.Items[0].DaysLeft != 10 {
		t.Fatalf("expiry grading = %+v", got.Certificates)
	}
	if got.TwoFactor.State != "disabled" {
		t.Fatalf("two factor = %+v", got.TwoFactor)
	}
	for _, code := range []string{"panel.public_bind", "tls.expiring", "firewall.inactive"} {
		if !hasFinding(got.Findings, code) {
			t.Fatalf("missing %s in %+v", code, got.Findings)
		}
	}
}

func TestBaselineDegradesWithoutSources(t *testing.T) {
	m := New(Deps{
		ProcRoot: t.TempDir(), SSHConfigDir: t.TempDir(),
		FirewallRoot: t.TempDir(), DataDir: t.TempDir(),
		Now: func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) },
	})
	got := m.Baseline(context.Background())
	if got.SSH.Available || got.Ports.Available || got.Certificates.Available {
		t.Fatalf("missing sources claimed available: %+v", got)
	}
	if got.TwoFactor.State != "unknown" {
		t.Fatalf("two factor = %+v", got.TwoFactor)
	}
	if got.Overall != OverallUnknown {
		t.Fatalf("overall = %q, findings = %+v", got.Overall, got.Findings)
	}
	if got.SSH.Files == nil || got.Ports.Listeners == nil {
		t.Fatalf("arrays must be present for the page: %+v", got)
	}
}

func TestPanelExposure(t *testing.T) {
	cases := map[string]string{
		"0.0.0.0:8080":   "public",
		":8080":          "public",
		"[::]:8080":      "public",
		"127.0.0.1:8080": "loopback",
		"[::1]:8080":     "loopback",
		"10.0.0.5:8080":  "specific",
		"":               "unknown",
	}
	for listen, want := range cases {
		if got := panelStatus(listen); got.Exposure != want {
			t.Fatalf("panelStatus(%q) = %+v, want %q", listen, got, want)
		}
	}
}

func hasFinding(findings []Finding, code string) bool {
	for _, finding := range findings {
		if finding.Code == code {
			return true
		}
	}
	return false
}
