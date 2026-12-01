package security

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

const tcpFixture = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 12345 1 0000000000000000 100 0 0 10 0
   1: 00000000:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 12346 1 0000000000000000 100 0 0 10 0
   2: 0100007F:1F90 0100007F:9C40 01 00000000:00000000 00:00000000 00000000     0        0 12347 1 0000000000000000 100 0 0 10 0
`

const tcp6Fixture = `  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000000000000000000001000000:1F90 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 22345 1 0000000000000000 100 0 0 10 0
   1: 00000000000000000000000000000000:0016 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 22346 1 0000000000000000 100 0 0 10 0
`

const udpFixture = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:0035 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 32345 1 0000000000000000 100 0 0 10 0
`

func TestParseProcNetTCP(t *testing.T) {
	got := parseProcNet([]byte(tcpFixture), procTables[0])
	if len(got) != 2 {
		t.Fatalf("listeners = %d, want 2: %+v", len(got), got)
	}
	if got[0].Address != "127.0.0.1" || got[0].Port != 8080 || got[0].State != "listen" {
		t.Fatalf("first listener = %+v", got[0])
	}
	if got[1].Address != "0.0.0.0" || got[1].Port != 22 {
		t.Fatalf("second listener = %+v", got[1])
	}
	if got[0].Inode != 12345 {
		t.Fatalf("inode = %d", got[0].Inode)
	}
}

func TestParseProcNetIPv6(t *testing.T) {
	got := parseProcNet([]byte(tcp6Fixture), procTables[1])
	if len(got) != 2 {
		t.Fatalf("listeners = %d, want 2", len(got))
	}
	if got[0].Address != "::1" || got[0].Port != 8080 {
		t.Fatalf("loopback v6 = %+v", got[0])
	}
	if got[1].Address != "::" || got[1].Port != 22 {
		t.Fatalf("wildcard v6 = %+v", got[1])
	}
}

func TestParseProcNetUDP(t *testing.T) {
	got := parseProcNet([]byte(udpFixture), procTables[2])
	if len(got) != 1 {
		t.Fatalf("listeners = %d, want 1", len(got))
	}
	if got[0].Protocol != "udp" || got[0].Port != 53 || got[0].State != "unconnected" {
		t.Fatalf("udp listener = %+v", got[0])
	}
}

func TestCollectPortsWithProcessLookup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink fd fixture is Unix-specific")
	}
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "net", "tcp"), tcpFixture)
	pidDir := filepath.Join(root, "4242")
	fdDir := filepath.Join(pidDir, "fd")
	if err := os.MkdirAll(fdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pidDir, "comm"), []byte("nginx\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:[12345]", filepath.Join(fdDir, "7")); err != nil {
		t.Fatal(err)
	}

	got := collectPorts(Deps{ProcRoot: root, Now: time.Now})
	if !got.Available || got.Count != 2 {
		t.Fatalf("collect = %+v", got)
	}
	owned := listenerByPort(got.Listeners, 8080)
	if owned == nil || owned.PID != 4242 || owned.Process != "nginx" || !owned.ProcessKnown {
		t.Fatalf("process lookup = %+v", owned)
	}
	unowned := listenerByPort(got.Listeners, 22)
	if unowned == nil || unowned.ProcessKnown {
		t.Fatalf("unowned socket claimed a process: %+v", unowned)
	}
}

func TestCollectPortsUnavailable(t *testing.T) {
	got := collectPorts(Deps{ProcRoot: t.TempDir(), Now: time.Now})
	if got.Available {
		t.Fatalf("empty proc root must be unavailable: %+v", got)
	}
	if got.Count != 0 || len(got.Listeners) != 0 || got.Reason == "" {
		t.Fatalf("degraded result = %+v", got)
	}
}

func TestPortsHandlerShape(t *testing.T) {
	m := New(Deps{ProcRoot: t.TempDir(), Now: time.Now})
	got := m.Ports(context.Background())
	if got.Listeners == nil {
		t.Fatal("listeners must be an empty array, not null")
	}
}

func writeFixture(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func listenerByPort(listeners []PortListener, port int) *PortListener {
	for i := range listeners {
		if listeners[i].Port == port {
			return &listeners[i]
		}
	}
	return nil
}
