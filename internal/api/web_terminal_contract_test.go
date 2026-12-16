package api

// P9-4 browser contract: the terminal page must offer all three targets and
// the SSH manager must call the routes the Go handlers mount. It skips when the
// web source is not part of the checkout (a packaged agent build).

import (
	"os"
	"strings"
	"testing"
)

func readWeb(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile("../../" + path)
	if os.IsNotExist(err) {
		t.Skip("web source is not part of this checkout")
	}
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

func TestWebTerminalTargetContract(t *testing.T) {
	client := readWeb(t, "web/src/api/ssh.ts")
	for _, want := range []string{
		"'/api/v1/ssh-targets'",
		"/tickets",
		"/host-key",
		"/probe",
		"password?: string",
		"private_key?: string",
		"host_fingerprint",
		"proxy_jump",
	} {
		if !strings.Contains(client, want) {
			t.Errorf("web/src/api/ssh.ts is missing %q", want)
		}
	}

	view := readWeb(t, "web/src/views/terminal/index.vue")
	for _, want := range []string{
		"本机 root shell",
		"Agent 节点",
		"外部 SSH",
		"openTargetTicket",
		"sshTerminalTicket",
		"/api/nodes/",
		"SshTargetManager",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("terminal view is missing %q", want)
		}
	}

	manager := readWeb(t, "web/src/views/terminal/components/SshTargetManager.vue")
	for _, want := range []string{"probeSshTarget", "confirmSshHostKey", "deleteSshTarget", "主机密钥"} {
		if !strings.Contains(manager, want) {
			t.Errorf("SshTargetManager.vue is missing %q", want)
		}
	}
	form := readWeb(t, "web/src/views/terminal/components/SshTargetFormDialog.vue")
	for _, want := range []string{"UiInputPassword", "known_hosts", "proxy_jump", "auth_type"} {
		if !strings.Contains(form, want) {
			t.Errorf("SshTargetFormDialog.vue is missing %q", want)
		}
	}
}
