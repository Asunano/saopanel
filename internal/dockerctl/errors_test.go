package dockerctl

import (
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

// TestTimeoutBudgetsForSlowDaemonActions locks the budgets a daemon call can
// outlast. A compose removal kills a CLI run halfway at the 20s default, and a
// stop or restart times out while the daemon is still waiting out the
// container's own grace period.
func TestTimeoutBudgetsForSlowDaemonActions(t *testing.T) {
	for _, tc := range []struct {
		action string
		want   time.Duration
	}{
		{protocol.DockerActionComposeRemove, 2 * time.Minute},
		{protocol.DockerActionStart, 30 * time.Second},
		{protocol.DockerActionStop, 60 * time.Second},
		{protocol.DockerActionRestart, 90 * time.Second},
	} {
		if got := Timeout(tc.action); got != tc.want {
			t.Errorf("Timeout(%q) = %s, want %s", tc.action, got, tc.want)
		}
	}
	// The host service verbs keep their own budgets and must not be caught by the
	// new container cases.
	if got := Timeout(protocol.DockerActionHostService, "stop"); got != 60*time.Second {
		t.Errorf("host stop = %s, want 60s", got)
	}
}
