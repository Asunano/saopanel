package firewallrules

import (
	"context"
	"strings"
	"testing"
	"time"

	"saopanel/internal/firewallstate"
)

type opsState struct {
	mode  string
	last  *firewallstate.SaveRecord
	snaps map[string]string
}

func newOpsManager(t *testing.T, host *fakeHost) (*Manager, *opsState) {
	t.Helper()
	state := &opsState{mode: firewallstate.ModeAuto, snaps: map[string]string{}}
	now := func() time.Time { return time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC) }
	mgr := New(Options{
		Host: host, Now: now,
		Mode: func() string { return state.mode },
		SetMode: func(mode string) (string, error) {
			previous := state.mode
			state.mode = mode
			return previous, nil
		},
		RecordPersist: func(record firewallstate.SaveRecord) error {
			state.last = &record
			return nil
		},
		SaveSnapshot: func(kind string, data []byte) (string, error) {
			state.snaps[kind] = string(data)
			return "/snap/" + kind, nil
		},
		LastSave: func() *firewallstate.SaveRecord { return state.last },
	})
	return mgr, state
}

func allowPort22(host *fakeHost) {
	host.ufw = append(host.ufw, fakeUFWRule{
		action: "allow", proto: "tcp", source: "0.0.0.0/0", port: "22",
	})
}

func TestEnableUFWGuardFailsClosed(t *testing.T) {
	host := newFakeHost()
	host.ufwOff = true
	mgr, _ := newOpsManager(t, host)
	_, err := mgr.Enable(context.Background(), ToggleRequest{
		Backend: "ufw", GuardPorts: []int{22},
	})
	if codeOf(err) != CodeGuardFailed {
		t.Fatalf("code = %v, err = %v", codeOf(err), err)
	}
	for _, run := range host.runs {
		if strings.Contains(run, "ufw --force enable") {
			t.Fatalf("guard failure still enabled ufw: %v", host.runs)
		}
	}
	if !host.ufwOff {
		t.Fatal("ufw must stay inactive after a guard failure")
	}
}

func TestEnableUFWSuccessSnapshotAndVerify(t *testing.T) {
	host := newFakeHost()
	host.ufwOff = true
	allowPort22(host)
	mgr, state := newOpsManager(t, host)
	res, err := mgr.Enable(context.Background(), ToggleRequest{
		Backend: "ufw", GuardPorts: []int{22},
	})
	if err != nil {
		t.Fatalf("Enable: %v", err)
	}
	if !res.Enabled || !res.Changed || res.WasEnabled || res.SnapshotPath == "" {
		t.Fatalf("result = %+v", res)
	}
	if host.ufwOff {
		t.Fatal("ufw is still inactive")
	}
	if strings.TrimSpace(state.snaps["ufw-enable"]) == "" {
		t.Fatalf("snapshot = %q", state.snaps["ufw-enable"])
	}
	joined := strings.Join(host.runs, "\n")
	if !strings.Contains(joined, "ufw show added") ||
		!strings.Contains(joined, "ufw --force enable") {
		t.Fatalf("runs = %v", host.runs)
	}
}

func TestEnableUFWRollsBackWhenVerifyFails(t *testing.T) {
	host := newFakeHost()
	host.ufwOff = true
	host.enableNoop = true
	allowPort22(host)
	mgr, _ := newOpsManager(t, host)
	_, err := mgr.Enable(context.Background(), ToggleRequest{
		Backend: "ufw", GuardPorts: []int{22},
	})
	if codeOf(err) != CodeApplyFailed {
		t.Fatalf("err = %v", err)
	}
	joined := strings.Join(host.runs, "\n")
	if !strings.Contains(joined, "ufw --force enable") ||
		!strings.Contains(joined, "ufw disable") {
		t.Fatalf("runs = %v", host.runs)
	}
	if !host.ufwOff {
		t.Fatal("rollback must leave ufw disabled")
	}
}

func TestDisableUFW(t *testing.T) {
	host := newFakeHost()
	allowPort22(host)
	mgr, state := newOpsManager(t, host)
	res, err := mgr.Disable(context.Background(), ToggleRequest{Backend: "ufw"})
	if err != nil {
		t.Fatalf("Disable: %v", err)
	}
	if res.Enabled || !res.Changed || !res.WasEnabled {
		t.Fatalf("result = %+v", res)
	}
	if !host.ufwOff {
		t.Fatal("ufw is still active")
	}
	if state.snaps["ufw-disable"] == "" {
		t.Fatal("disable must snapshot status numbered")
	}
}

func TestEnableIPTablesUnsupported(t *testing.T) {
	host := newFakeHost()
	mgr, _ := newOpsManager(t, host)
	for _, backend := range []string{"iptables", "ip6tables"} {
		_, err := mgr.Enable(context.Background(), ToggleRequest{Backend: backend})
		if codeOf(err) != CodeUnsupported {
			t.Fatalf("%s err = %v", backend, err)
		}
	}
	if len(host.runs) != 0 {
		t.Fatalf("unsupported enable ran commands: %v", host.runs)
	}
}

func TestPingTogglePersists(t *testing.T) {
	host := newFakeHost()
	host.sysctl[pingIPv4Path] = "1"
	host.sysctl[pingIPv6Path] = "1"
	mgr, _ := newOpsManager(t, host)
	enabled := true
	res, err := mgr.Ping(context.Background(), PingRequest{Enabled: &enabled})
	if err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if !res.IPv4.Changed || res.IPv6 == nil || !res.IPv6.Changed {
		t.Fatalf("result = %+v", res)
	}
	if host.sysctl[pingIPv4Path] != "0" || host.sysctl[pingIPv6Path] != "0" {
		t.Fatalf("sysctl = %+v", host.sysctl)
	}
	if !strings.Contains(host.writes["sysctl"], "net.ipv4.icmp_echo_ignore_all=0") ||
		!strings.Contains(host.writes["sysctl"], "net.ipv6.icmp_echo_ignore_all=0") {
		t.Fatalf("sysctl file = %q", host.writes["sysctl"])
	}
}

func TestPingIPv6FailureRollsBackIPv4(t *testing.T) {
	host := newFakeHost()
	host.sysctl[pingIPv4Path] = "1"
	host.sysctl[pingIPv6Path] = "1"
	host.sysctlFail[pingIPv6Key] = true
	mgr, _ := newOpsManager(t, host)
	enabled := true
	_, err := mgr.Ping(context.Background(), PingRequest{Enabled: &enabled})
	if codeOf(err) != CodeApplyFailed {
		t.Fatalf("err = %v", err)
	}
	if host.sysctl[pingIPv4Path] != "1" {
		t.Fatalf("IPv4 was not rolled back: %+v", host.sysctl)
	}
	if host.writes["sysctl"] != "" {
		t.Fatalf("failed ping still wrote sysctl file: %q", host.writes["sysctl"])
	}
}

func TestPingSkipsMissingIPv6(t *testing.T) {
	host := newFakeHost()
	host.sysctl[pingIPv4Path] = "0"
	mgr, _ := newOpsManager(t, host)
	disabled := false
	res, err := mgr.Ping(context.Background(), PingRequest{Enabled: &disabled})
	if err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if res.IPv6 != nil || len(res.Warnings) == 0 {
		t.Fatalf("result = %+v", res)
	}
	if strings.Contains(host.writes["sysctl"], "net.ipv6.") {
		t.Fatalf("file mentions an unreadable IPv6 key: %q", host.writes["sysctl"])
	}
}

func TestSwitchBackendChangesOnlyState(t *testing.T) {
	host := newFakeHost()
	mgr, state := newOpsManager(t, host)
	res, err := mgr.SwitchBackend(context.Background(), BackendSwitchRequest{Mode: "ufw"})
	if err != nil {
		t.Fatalf("SwitchBackend: %v", err)
	}
	if res.Previous != "auto" || res.Mode != "ufw" || res.HostChanged {
		t.Fatalf("result = %+v", res)
	}
	if state.mode != "ufw" {
		t.Fatalf("state mode = %q", state.mode)
	}
	if len(host.runs) != 0 {
		t.Fatalf("switch ran host commands: %v", host.runs)
	}
}

func TestPersistStatusRecordsLastSave(t *testing.T) {
	host := newFakeHost()
	host.binaries["iptables-save"] = true
	mgr, _ := newOpsManager(t, host)
	res, err := mgr.Persist(context.Background(), PersistRequest{Backend: "iptables"})
	if err != nil || !res.Persist.Saved {
		t.Fatalf("Persist = %+v err=%v", res, err)
	}
	status, err := mgr.PersistStatus(context.Background())
	if err != nil {
		t.Fatalf("PersistStatus: %v", err)
	}
	if status.LastSave == nil || !status.LastSave.Saved ||
		status.LastSave.Tool != "iptables-save" {
		t.Fatalf("status = %+v", status.LastSave)
	}
	if len(status.Backends) == 0 {
		t.Fatal("backend persistence rows are empty")
	}
}

func importDoc(marker string, rows ...ImportRule) ImportRequest {
	return ImportRequest{Format: ImportFormat, Backend: "iptables", Rules: rows}
}

func importRowFor(marker, port, source string) ImportRule {
	return ImportRule{
		Marker: marker, Backend: "iptables", Family: "ipv4", Table: "filter",
		Chain: "INPUT", Direction: "in", Action: "allow", Protocol: "tcp",
		Ports: port, Source: source,
	}
}

func TestImportPreviewAndApplyIdempotent(t *testing.T) {
	host := newFakeHost()
	host.binaries["iptables-save"] = true
	mgr, _ := newOpsManager(t, host)
	marker := "saopanel:0123456789abcdef"
	doc := importDoc(marker, importRowFor(marker, "80", "0.0.0.0/0"),
		importRowFor(marker, "443", "0.0.0.0/0"))
	preview, err := mgr.PreviewImport(context.Background(), doc)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if !preview.Valid || preview.Summary.Create != 1 || preview.Groups[0].Count != 2 {
		t.Fatalf("preview = %+v", preview)
	}
	res, err := mgr.ApplyImport(context.Background(), doc)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if res.Summary.Created != 1 || res.Summary.Groups != 1 {
		t.Fatalf("result = %+v", res.Summary)
	}
	if got := countMarker(host, marker); got != 2 {
		t.Fatalf("host markers = %d, want 2", got)
	}
	preview, _ = mgr.PreviewImport(context.Background(), doc)
	if preview.Summary.SkipExists != 1 || preview.Summary.Create != 0 {
		t.Fatalf("second preview = %+v", preview.Summary)
	}
	again, err := mgr.ApplyImport(context.Background(), doc)
	if err != nil || again.Summary.Skipped != 1 || again.Summary.Created != 0 {
		t.Fatalf("second apply = %+v err=%v", again.Summary, err)
	}
}

func countMarker(host *fakeHost, marker string) int {
	count := 0
	for _, lines := range host.tables {
		for _, line := range lines {
			if tokenPresent(line, marker) {
				count++
			}
		}
	}
	return count
}

func tokenPresent(tokens []string, want string) bool {
	for _, token := range tokens {
		if token == want {
			return true
		}
	}
	return false
}

func TestImportSkipsUnmanagedAndUnsupported(t *testing.T) {
	host := newFakeHost()
	mgr, _ := newOpsManager(t, host)
	preview, err := mgr.PreviewImport(context.Background(), ImportRequest{
		Format: ImportFormat, Backend: "iptables", IncludeUnmanaged: true,
		Rules: []ImportRule{{Backend: "iptables", Family: "ipv4", Direction: "in",
			Action: "allow", Protocol: "tcp", Ports: "80", Source: "0.0.0.0/0"}},
	})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if preview.Valid || preview.Summary.Unmanaged != 1 || len(preview.Skipped) != 1 {
		t.Fatalf("preview = %+v", preview)
	}
	natPreview, err := mgr.PreviewImport(context.Background(), importDoc("saopanel:0123456789abcdef",
		ImportRule{Marker: "saopanel:0123456789abcdef", Backend: "iptables",
			Family: "ipv4", Table: "nat", Chain: "PREROUTING", Direction: "in",
			Action: "allow", Protocol: "tcp", Ports: "80"}))
	if err != nil || natPreview.Valid || natPreview.Summary.Invalid != 1 {
		t.Fatalf("nat table preview = %+v err=%v", natPreview, err)
	}
}

func TestImportOutboundUsesDestination(t *testing.T) {
	host := newFakeHost()
	host.binaries["iptables-save"] = true
	mgr, _ := newOpsManager(t, host)
	marker := "saopanel:fedcba9876543210"
	res, err := mgr.ApplyImport(context.Background(), importDoc(marker,
		ImportRule{Marker: marker, Backend: "iptables", Family: "ipv4",
			Table: "filter", Chain: "OUTPUT", Direction: "out", Action: "allow",
			Protocol: "tcp", Ports: "443", Source: "any",
			Destination: "10.0.0.0/8"}))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if res.Summary.Created != 1 {
		t.Fatalf("result = %+v", res.Summary)
	}
	lines := host.renderChain("iptables|filter", "OUTPUT")
	if !strings.Contains(lines, "-d 10.0.0.0/8") {
		t.Fatalf("OUTPUT = %q", lines)
	}
}

func TestImportRollsBackCreatedGroups(t *testing.T) {
	host := newFakeHost()
	host.binaries["iptables-save"] = true
	host.addFailAfter = 2
	mgr, _ := newOpsManager(t, host)
	first := "saopanel:0000000000000001"
	second := "saopanel:0000000000000002"
	doc := ImportRequest{Format: ImportFormat, Backend: "iptables", Rules: []ImportRule{
		importRowFor(first, "80", "0.0.0.0/0"),
		importRowFor(second, "81", "0.0.0.0/0"),
	}}
	_, err := mgr.ApplyImport(context.Background(), doc)
	if codeOf(err) != CodeApplyFailed {
		t.Fatalf("err = %v", err)
	}
	if got := countMarker(host, first); got != 0 {
		t.Fatalf("first group survived rollback: %d", got)
	}
	if got := countMarker(host, second); got != 0 {
		t.Fatalf("second group is present: %d", got)
	}
}

func TestImportRejectsUnknownFormat(t *testing.T) {
	host := newFakeHost()
	mgr, _ := newOpsManager(t, host)
	_, err := mgr.PreviewImport(context.Background(), ImportRequest{Format: "ufw/v1"})
	if codeOf(err) != CodeImportInvalid {
		t.Fatalf("err = %v", err)
	}
}

func codeOf(err error) string {
	if err == nil {
		return ""
	}
	if coded, ok := err.(interface{ Code() string }); ok {
		return coded.Code()
	}
	return ""
}
