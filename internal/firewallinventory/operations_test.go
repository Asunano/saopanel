package firewallinventory

import (
	"context"
	"strings"
	"testing"
)

func newExportFixture(t *testing.T) *fakeHost {
	t.Helper()
	host := newFakeHost(t)
	host.install("ufw", "systemctl")
	host.set([]string{"ufw", "--version"}, "ufw 0.36.2\n")
	host.set([]string{"ufw", "status", "verbose"}, ufwVerboseFixture)
	host.set([]string{"ufw", "status", "numbered"}, ufwNumberedFixture)
	host.set([]string{"systemctl", "is-active", "ufw"}, "active\n")
	host.set([]string{"systemctl", "is-enabled", "ufw"}, "enabled\n")
	return host
}

func TestExportManagedByDefaultAndIncludeAll(t *testing.T) {
	host := newExportFixture(t)
	host.setFile("/proc/sys/net/ipv4/icmp_echo_ignore_all", "0\n")
	host.setFile("/proc/sys/net/ipv6/icmp_echo_ignore_all", "1\n")
	mgr := New(Options{Host: host, Hostname: "test-host"})
	doc, err := mgr.Export(context.Background(), false)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if doc.Format != ExportFormat || doc.Backend != "ufw" || doc.ConfiguredMode != ModeAuto {
		t.Fatalf("doc = %+v", doc)
	}
	if len(doc.Rules) != 1 || !doc.Rules[0].Managed ||
		doc.Rules[0].Marker != "saopanel:0123456789abcdef" {
		t.Fatalf("rules = %+v", doc.Rules)
	}
	if doc.Settings.Ping == nil || !*doc.Settings.Ping {
		t.Fatalf("ping = %+v", doc.Settings)
	}
	if doc.Settings.PingIPv6 == nil || *doc.Settings.PingIPv6 {
		t.Fatalf("ping6 = %+v", doc.Settings)
	}
	all, err := mgr.Export(context.Background(), true)
	if err != nil {
		t.Fatalf("Export all: %v", err)
	}
	if len(all.Rules) != 3 {
		t.Fatalf("include_all rules = %d, want 3", len(all.Rules))
	}
}

func TestExportOutboundPeerIsDestination(t *testing.T) {
	host := newFakeHost(t)
	host.install("iptables")
	host.set([]string{"iptables", "--version"}, "iptables v1.8.7 (nf_tables)\n")
	host.set([]string{"iptables", "-S"}, `-P INPUT ACCEPT
-A OUTPUT -p tcp -m tcp --dport 443 -d 10.0.0.0/8 -m comment --comment "saopanel:0123456789abcdef" -j ACCEPT
`)
	host.set([]string{"iptables-save"}, "")
	mgr := New(Options{Host: host, Hostname: "test-host"})
	doc, err := mgr.Export(context.Background(), false)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if len(doc.Rules) != 1 || doc.Rules[0].Direction != "out" ||
		doc.Rules[0].Source != "10.0.0.0/8" {
		t.Fatalf("outbound export = %+v", doc.Rules)
	}
}

func TestScanMatchesManagedRulePorts(t *testing.T) {
	host := newExportFixture(t)
	host.install("ss")
	host.set([]string{"ss", "-lntup"}, `Netid State  Recv-Q Send-Q Local Address:Port Peer Address:Port Process
tcp   LISTEN 0      128    0.0.0.0:22          0.0.0.0:*         users:(("sshd",pid=1,fd=3))
tcp   LISTEN 0      128    0.0.0.0:443         0.0.0.0:*         users:(("nginx",pid=2,fd=3))
udp   UNCONN 0      0      127.0.0.53:53       0.0.0.0:*
`)
	mgr := New(Options{Host: host, Hostname: "test-host"})
	scan, err := mgr.Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if scan.Tool != "ss" || len(scan.Listeners) != 3 {
		t.Fatalf("scan = %+v", scan)
	}
	v4 := listenerAt(scan, "ipv4", 443)
	if v4 == nil || v4.Process != "nginx" || len(v4.Rules) != 1 ||
		v4.Rules[0].Marker != "0123456789abcdef" {
		t.Fatalf("443 listener = %+v", v4)
	}
	if got := listenerAt(scan, "ipv4", 22); got == nil || got.Process != "sshd" {
		t.Fatalf("v4 listener = %+v", got)
	}
}

func listenerAt(scan PortScan, family string, port int) *PortListener {
	for i := range scan.Listeners {
		if scan.Listeners[i].Family == family && scan.Listeners[i].Port == port {
			return &scan.Listeners[i]
		}
	}
	return nil
}

func TestScanProcFallback(t *testing.T) {
	host := newFakeHost(t)
	host.setFile("/proc/net/tcp", `  sl  local_address rem_address   st
   0: 0100007F:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000
`)
	host.setFile("/proc/net/tcp6", `  sl  local_address rem_address   st
   0: 00000000000000000000000001000000:0016 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000
`)
	host.setFile("/proc/net/udp", "")
	host.setFile("/proc/net/udp6", "")
	mgr := New(Options{Host: host, Hostname: "test-host"})
	scan, err := mgr.Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if scan.Tool != "/proc" || len(scan.Listeners) != 2 {
		t.Fatalf("scan = %+v", scan)
	}
	if got := listenerAt(scan, "ipv4", 22); got == nil || got.Address != "127.0.0.1" {
		t.Fatalf("v4 = %+v", got)
	}
	if got := listenerAt(scan, "ipv6", 22); got == nil || got.Address != "::1" {
		t.Fatalf("v6 = %+v", got)
	}
}

func TestSyncGroupsMarkersAndCollapsesFamilies(t *testing.T) {
	host := newFakeHost(t)
	host.install("iptables", "ip6tables")
	host.set([]string{"iptables", "--version"}, "iptables v1.8.7 (nf_tables)\n")
	host.set([]string{"ip6tables", "--version"}, "ip6tables v1.8.7 (nf_tables)\n")
	host.set([]string{"iptables", "-S"}, `-P INPUT ACCEPT
-A INPUT -p tcp -m tcp --dport 80 -m comment --comment "saopanel:0123456789abcdef" -j ACCEPT
-A INPUT -p tcp -m tcp --dport 81 -m comment --comment "saopanel:bad" -j ACCEPT
`)
	host.set([]string{"ip6tables", "-S"}, `-P INPUT ACCEPT
-A INPUT -p tcp -m tcp --dport 80 -m comment --comment "saopanel:0123456789abcdef" -j ACCEPT
`)
	host.set([]string{"iptables-save"}, "")
	host.set([]string{"ip6tables-save"}, "")
	mgr := New(Options{Host: host, Hostname: "test-host"})
	report, err := mgr.Sync(context.Background())
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(report.Markers) != 1 || report.Markers[0].Count != 2 {
		t.Fatalf("markers = %+v", report.Markers)
	}
	for _, issue := range report.Issues {
		if issue.Code == "marker_multi_backend" {
			t.Fatalf("v4/v6 rows were mistaken for a conflict: %+v", report.Issues)
		}
	}
	found := false
	for _, issue := range report.Issues {
		if issue.Code == "malformed_marker" {
			found = true
		}
	}
	if !found {
		t.Fatalf("malformed marker issue missing: %+v", report.Issues)
	}
}

func TestConfiguredModeIsExposedWithoutChangingDetection(t *testing.T) {
	host := newFakeHost(t)
	host.install("iptables")
	host.set([]string{"iptables", "--version"}, "iptables v1.8.7 (nf_tables)\n")
	host.set([]string{"iptables", "-S"}, `-P INPUT ACCEPT
-A INPUT -p tcp -m tcp --dport 22 -j ACCEPT
`)
	host.set([]string{"iptables-save"}, "")
	mgr := New(Options{Host: host, Hostname: "test-host",
		Mode: func() string { return ModeUFW }})
	inv, err := mgr.Inspect(context.Background())
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if inv.ConfiguredMode != ModeUFW || inv.Selected != ModeUFW ||
		inv.Suggested != "iptables" || inv.Mode != ModeAuto {
		t.Fatalf("inventory = %+v", inv)
	}
	if len(inv.Warnings) == 0 || !strings.Contains(strings.Join(inv.Warnings, " "), "ufw") {
		t.Fatalf("warnings = %v", inv.Warnings)
	}
}

func TestScanAllowlistIsFixed(t *testing.T) {
	if !IsAllowedBinary("ss") || !ReadOnlyArgv([]string{"ss", "-lntup"}) {
		t.Fatal("ss -lntup must be allowed")
	}
	for _, argv := range [][]string{
		{"ss", "-lntup", "-a"},
		{"ss", "-ln"},
		{"ss", "-lntup", ";", "rm"},
	} {
		if ReadOnlyArgv(argv) {
			t.Fatalf("ReadOnlyArgv(%q) allowed", argv)
		}
	}
	for _, path := range []string{
		"/proc/net/tcp", "/proc/net/tcp6", "/proc/net/udp", "/proc/net/udp6",
		"/proc/sys/net/ipv4/icmp_echo_ignore_all",
		"/proc/sys/net/ipv6/icmp_echo_ignore_all",
	} {
		if !ReadableFile(path) {
			t.Fatalf("ReadableFile(%q) = false", path)
		}
	}
}
