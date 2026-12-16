package selfbackup

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// TestPanelMarkersAreIndependent is the P8-6 liveness regression: two panels
// share one state directory, B stopping must not clear A's marker, and Running
// must stay true until both are gone.
func TestPanelMarkersAreIndependent(t *testing.T) {
	root := t.TempDir()
	stopA, err := MarkRunning(root, "panel-a")
	if err != nil {
		t.Fatal(err)
	}
	defer stopA()
	stopB, err := MarkRunning(root, "panel-b")
	if err != nil {
		t.Fatal(err)
	}
	defer stopB()

	for _, name := range []string{"panel-panel-a.pid", "panel-panel-a.heartbeat",
		"panel-panel-b.pid", "panel-panel-b.heartbeat"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatalf("marker %s: %v", name, err)
		}
	}

	stopB()
	if _, err := os.Stat(filepath.Join(root, "panel-panel-b.pid")); !os.IsNotExist(err) {
		t.Fatalf("B's pid marker survived B's stop: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "panel-panel-a.pid")); err != nil {
		t.Fatalf("B's stop removed A's pid marker: %v", err)
	}
	if !Running(root) {
		t.Fatal("Running = false while panel A is still live")
	}

	stopA()
	if _, err := os.Stat(filepath.Join(root, "panel-panel-a.pid")); !os.IsNotExist(err) {
		t.Fatalf("A's pid marker survived A's stop: %v", err)
	}
	if Running(root) {
		t.Fatal("Running = true after both panels stopped")
	}
}

// TestLegacyMarkersStillBlockRestore covers the upgrade path: a stale
// panel.pid/panel.heartbeat from a release before panel-aware markers must
// still be seen by Running.
func TestLegacyMarkersStillBlockRestore(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "panel.pid"),
		[]byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	if !Running(root) {
		t.Fatal("legacy panel.pid is not treated as running")
	}
	if err := os.Remove(filepath.Join(root, "panel.pid")); err != nil {
		t.Fatal(err)
	}
	hb := filepath.Join(root, "panel.heartbeat")
	if err := os.WriteFile(hb, []byte(time.Now().UTC().Format(time.RFC3339Nano)), 0o600); err != nil {
		t.Fatal(err)
	}
	if !Running(root) {
		t.Fatal("legacy panel.heartbeat is not treated as running")
	}
}

func TestStaleHeartbeatDoesNotReportRunning(t *testing.T) {
	root := t.TempDir()
	old := time.Now().UTC().Add(-3 * heartbeatTTL).Format(time.RFC3339Nano)
	if err := os.WriteFile(filepath.Join(root, "panel-panel-a.heartbeat"),
		[]byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if Running(root) {
		t.Fatal("a stale heartbeat is treated as a live panel")
	}
}

func TestMarkerBaseSanitizesPanelID(t *testing.T) {
	if got := markerBase("panel/../a"); got != "panel-panel-..-a" {
		t.Fatalf("markerBase = %q", got)
	}
	if got := markerBase("  "); got != "panel-default" {
		t.Fatalf("empty markerBase = %q", got)
	}
}
