package security

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSSHAuditIncludesFirstValueWinsAndComments(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "sshd_config"), `# Port 22
Include sshd_config.d/*.conf
Port 2222
PermitRootLogin no
`)
	writeFixture(t, filepath.Join(root, "sshd_config.d", "10-hardening.conf"), `pOrT 2200
PasswordAuthentication no
PubkeyAuthentication yes
AllowUsers deploy
Match User backup
  PasswordAuthentication yes
`)

	got := auditSSH(Deps{SSHConfigDir: root})
	if !got.Available {
		t.Fatalf("audit unavailable: %+v", got)
	}
	if len(got.Files) != 2 {
		t.Fatalf("files = %v, want sshd_config + one drop-in", got.Files)
	}
	if len(got.Settings.Includes) != 1 || !strings.HasSuffix(got.Settings.Includes[0], "10-hardening.conf") {
		t.Fatalf("includes = %v", got.Settings.Includes)
	}
	if len(got.Settings.Ports) != 2 || got.Settings.Ports[0] != 2200 || got.Settings.Ports[1] != 2222 {
		t.Fatalf("ports = %v", got.Settings.Ports)
	}
	if got.Settings.PermitRootLogin != "no" {
		t.Fatalf("root login = %q", got.Settings.PermitRootLogin)
	}
	if got.Settings.PasswordAuthentication != "no" {
		t.Fatalf("password = %q", got.Settings.PasswordAuthentication)
	}
	if len(got.Settings.AllowUsers) != 1 || got.Settings.AllowUsers[0] != "deploy" {
		t.Fatalf("allow users = %v", got.Settings.AllowUsers)
	}
	if got.Settings.MatchBlocks != 1 {
		t.Fatalf("match blocks = %d", got.Settings.MatchBlocks)
	}
	if got.Overall != OverallOK {
		t.Fatalf("overall = %q, checks = %+v", got.Overall, got.Checks)
	}
}

func TestSSHAuditDefaultsAndRisks(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "sshd_config"), "Port 22\n")

	got := auditSSH(Deps{SSHConfigDir: root})
	if !got.Available {
		t.Fatalf("audit unavailable: %+v", got)
	}
	if got.Settings.PermitRootLogin != "prohibit-password" {
		t.Fatalf("root default = %q", got.Settings.PermitRootLogin)
	}
	if got.Settings.PasswordAuthentication != "yes" {
		t.Fatalf("password default = %q", got.Settings.PasswordAuthentication)
	}
	if got.Overall != OverallAttention {
		t.Fatalf("overall = %q, checks = %+v", got.Overall, got.Checks)
	}
	if checkStatus(got.Checks, "PasswordAuthentication") != "fail" {
		t.Fatalf("password check = %+v", got.Checks)
	}
}

func TestSSHAuditMissingConfigIsUnavailable(t *testing.T) {
	got := auditSSH(Deps{SSHConfigDir: t.TempDir()})
	if got.Available || got.Reason == "" {
		t.Fatalf("missing config = %+v", got)
	}
	if got.Files == nil || got.Checks == nil {
		t.Fatalf("empty arrays expected, got %+v", got)
	}
}

func TestSSHAuditDoesNotGrepComments(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "sshd_config"), `# PasswordAuthentication no
# PermitRootLogin no
PasswordAuthentication yes
`)
	got := auditSSH(Deps{SSHConfigDir: root})
	if got.Settings.PasswordAuthentication != "yes" {
		t.Fatalf("commented directive leaked: %+v", got.Settings)
	}
	if got.Settings.PermitRootLogin != "prohibit-password" {
		t.Fatalf("commented root directive leaked: %+v", got.Settings)
	}
}

func TestStripSSHCommentHonoursQuotes(t *testing.T) {
	if got := stripSSHComment(`AllowUsers "deploy # one" # trailing`); got != `AllowUsers "deploy # one" ` {
		t.Fatalf("strip = %q", got)
	}
}

func checkStatus(checks []SSHCheck, key string) string {
	for _, check := range checks {
		if check.Key == key {
			return check.Status
		}
	}
	return ""
}

func TestSSHQuotedValueIsUnquoted(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "sshd_config"), "AllowUsers \"deploy\"\n")
	got := auditSSH(Deps{SSHConfigDir: root})
	if len(got.Settings.AllowUsers) != 1 || got.Settings.AllowUsers[0] != "deploy" {
		t.Fatalf("allow users = %v", got.Settings.AllowUsers)
	}
}
