package security

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/store"
	"saopanel/pkg/protocol"
	"saopanel/pkg/tool"
)

func TestSecurityExtraToolRoleGate(t *testing.T) {
	m := New(Deps{})
	logins := findSecurityTool(t, m, "sec.logins")
	if _, err := logins.Call(approval.WithRole(context.Background(), "operator"), nil); codeOf(err) != CodeAdminRequired {
		t.Fatalf("operator error = %v", err)
	}
	// Empty role is the AI loop. It reaches the collector and fails for the
	// missing database, which proves the admin gate itself passed.
	if _, err := logins.Call(context.Background(), nil); codeOf(err) == CodeAdminRequired {
		t.Fatalf("empty role was rejected: %v", err)
	}
}

func TestFirewallAllowPlansAndSchedules(t *testing.T) {
	agent := &fakeFirewallAgent{}
	m := New(Deps{})
	m.SetAgent(agent)
	allow := findSecurityTool(t, m, "sec.firewall.allow")
	_, err := allow.Call(context.Background(), json.RawMessage(
		`{"proto":"tcp","port":8443,"source":"any","confirm":"test-host"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(agent.requests) < 2 {
		t.Fatalf("requests = %+v", agent.requests)
	}
	last := agent.requests[len(agent.requests)-1]
	if last.Op != protocol.FirewallOpSchedule {
		t.Fatalf("requests = %+v", agent.requests)
	}
	if last.Rule == nil || last.Rule.Action != "allow" {
		t.Fatalf("scheduled rule = %+v", last.Rule)
	}
}

func TestFirewallDeleteNeedsMatchingConfirm(t *testing.T) {
	m := New(Deps{})
	del := findSecurityTool(t, m, "sec.firewall.delete_rule")
	_, err := del.Call(context.Background(), json.RawMessage(
		`{"change_id":"0011223344556677","confirm":"other"}`))
	if codeOf(err) != protocol.CodeFirewallConfirmInvalid {
		t.Fatalf("mismatch = %v", err)
	}
}

func TestSSHHardenPlanRejectsInvalidPort(t *testing.T) {
	m := New(Deps{})
	plan := findSecurityTool(t, m, "sec.ssh.harden.plan")
	_, err := plan.Call(context.Background(), json.RawMessage(`{"port":0}`))
	if codeOf(err) != protocol.CodeSSHPortInvalid {
		t.Fatalf("port error = %v", err)
	}
}

func TestLoginsReadsSessionsWithoutTokenHash(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	res, err := db.SQL().Exec(`INSERT INTO users
		(username, password_hash, role, created_at, last_login_at)
		VALUES ('ops', 'x', 'admin', ?, ?)`, now.Unix(), now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	uid, _ := res.LastInsertId()
	_, err = db.SQL().Exec(`INSERT INTO sessions
		(token_hash, public_id, user_id, created_at, last_seen, expires_at, ip, user_agent, restricted)
		VALUES ('hash', 'pub-1', ?, ?, ?, ?, '203.0.113.9', 'test-agent', 0)`,
		uid, now.Unix(), now.Unix(), now.Add(time.Hour).Unix())
	if err != nil {
		t.Fatal(err)
	}
	m := New(Deps{DB: db.SQL()})
	got, err := m.LoginRecords(context.Background(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if got.Count != 1 || got.Entries[0].Username != "ops" ||
		got.Entries[0].IP != "203.0.113.9" || got.Entries[0].SessionID != "pub-1" {
		t.Fatalf("logins = %+v", got)
	}
}

func TestSecurityToolValidation(t *testing.T) {
	m := New(Deps{})
	logins := findSecurityTool(t, m, "sec.logins")
	if err := logins.Validate(json.RawMessage(`{"limit":10,"argv":["x"]}`)); err == nil {
		t.Fatal("unknown field must fail validation")
	}
	allow := findSecurityTool(t, m, "sec.firewall.allow")
	if err := allow.Validate(json.RawMessage(`{"proto":"tcp","port":443}`)); err == nil {
		t.Fatal("missing confirm must fail validation")
	}
	plan := findSecurityTool(t, m, "sec.firewall.plan")
	if err := plan.Validate(json.RawMessage(`{"action":"deny","proto":"udp","port":53}`)); err != nil {
		t.Fatalf("deny plan: %v", err)
	}
	if err := plan.Validate(json.RawMessage(`{"action":"drop","proto":"udp","port":53}`)); err == nil {
		t.Fatal("unknown action must fail validation")
	}
}

func findSecurityTool(t *testing.T, m *Module, name string) tool.Tool {
	t.Helper()
	tools := append(m.readTools(), m.extraTools()...)
	for _, item := range tools {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("tool %s not found", name)
	return tool.Tool{}
}
