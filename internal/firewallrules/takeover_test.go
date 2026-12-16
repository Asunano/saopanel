package firewallrules

// Takeover behaviour with the fake host. Every test asserts on recorded argv and
// the fake backend state; none starts a process or touches a real firewall.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"saopanel/internal/firewallinventory"
)

func takeoverErrorCode(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	var coded *Error
	if !errors.As(err, &coded) {
		t.Fatalf("error %T is not coded: %v", err, err)
	}
	return coded.Code()
}

func TestTakeoverPreviewManagedRules(t *testing.T) {
	f := newTakeoverFixture()
	f.installUFWActive(markerRule("ufw", "saopanel:0123456789abcdef", "ipv4", "22", "allow"))
	res, err := f.manager.PreviewTakeover(context.Background(), TakeoverRequest{
		Target: "iptables", GuardPorts: []int{22}})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if !res.Supported || !res.Valid || res.Target != "iptables" || res.TargetActive {
		t.Fatalf("preview = %+v", res)
	}
	if res.SnapshotTotalBytes == 0 || len(res.Snapshots) < 2 {
		t.Fatalf("snapshots = %+v", res.Snapshots)
	}
	if len(res.Groups) != 1 || res.Groups[0].Outcome != "migrate" ||
		res.Groups[0].Count != 1 || res.Groups[0].Marker != "saopanel:0123456789abcdef" {
		t.Fatalf("groups = %+v", res.Groups)
	}
	if !res.Guard.OK || res.Summary.Migrate != 1 || res.Summary.Rules != 1 {
		t.Fatalf("guard/summary = %+v %+v", res.Guard, res.Summary)
	}
}

func TestTakeoverApplyMigratesAndDisablesUFW(t *testing.T) {
	f := newTakeoverFixture()
	f.installUFWActive(markerRule("ufw", "saopanel:0123456789abcdef", "ipv4", "22", "allow"))
	res, err := f.manager.Takeover(context.Background(), TakeoverRequest{
		Target: "iptables", Confirm: "TAKE OVER iptables", GuardPorts: []int{22}})
	if err != nil {
		t.Fatalf("takeover: %v", err)
	}
	if res.Mode != "iptables" || res.PreviousMode != "auto" || !res.Changed {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Created) != 1 || !f.iptablesMarked("saopanel:0123456789abcdef") {
		t.Fatalf("created = %+v rules=%v", res.Created, f.host.tables)
	}
	if f.mode != "iptables" {
		t.Fatalf("mode = %q", f.mode)
	}
	if !f.host.ufwOff || !f.host.run("ufw disable") {
		t.Fatalf("ufw was not disabled: runs=%v", f.host.runs)
	}
	if res.Persist.Saved != true {
		t.Fatalf("persist = %+v", res.Persist)
	}
	if res.Snapshots[0].Path == "" {
		t.Fatalf("snapshot path missing: %+v", res.Snapshots)
	}
	if res.Rollback.Attempted {
		t.Fatalf("rollback = %+v", res.Rollback)
	}
}

func TestTakeoverGuardRefusesWithoutAllowRule(t *testing.T) {
	f := newTakeoverFixture()
	f.installUFWActive(markerRule("ufw", "saopanel:0123456789abcdef", "ipv4", "22", "deny"))
	_, err := f.manager.Takeover(context.Background(), TakeoverRequest{
		Target: "iptables", Confirm: "TAKE OVER iptables", GuardPorts: []int{22}})
	if code := takeoverErrorCode(t, err); code != CodeGuardFailed {
		t.Fatalf("code = %q err=%v", code, err)
	}
	if f.host.run("ufw disable") || f.host.run("iptables -I INPUT 1 -p tcp --dport 22") {
		t.Fatalf("host changed before guard: %v", f.host.runs)
	}
	if f.mode != "auto" {
		t.Fatalf("mode = %q", f.mode)
	}
}

func TestTakeoverRollbackRemovesCreatedMarkers(t *testing.T) {
	f := newTakeoverFixture()
	f.installUFWActive(
		markerRule("ufw", "saopanel:1111111111111111", "ipv4", "22", "allow"),
		markerRule("ufw", "saopanel:2222222222222222", "ipv4", "99", "deny"))
	f.host.addFailAfter = 2
	_, err := f.manager.Takeover(context.Background(), TakeoverRequest{
		Target: "iptables", Confirm: "TAKE OVER iptables", GuardPorts: []int{22}})
	if code := takeoverErrorCode(t, err); code != CodeTakeoverFailed {
		t.Fatalf("code = %q err=%v", code, err)
	}
	if f.iptablesMarked("saopanel:1111111111111111") {
		t.Fatalf("created marker survived rollback: %v", f.host.tables)
	}
	if f.host.ufwOff {
		t.Fatalf("ufw was disabled despite failure")
	}
	if f.mode != "auto" {
		t.Fatalf("mode = %q", f.mode)
	}
}

func TestTakeoverSnapshotFailureMakesNoChange(t *testing.T) {
	f := newTakeoverFixture()
	f.installUFWActive(markerRule("ufw", "saopanel:0123456789abcdef", "ipv4", "22", "allow"))
	f.host.saveFail = true
	_, err := f.manager.Takeover(context.Background(), TakeoverRequest{
		Target: "iptables", Confirm: "TAKE OVER iptables", GuardPorts: []int{22}})
	if code := takeoverErrorCode(t, err); code != CodeSnapshotFailed {
		t.Fatalf("code = %q err=%v", code, err)
	}
	if f.host.run("ufw disable") || f.iptablesMarked("saopanel:0123456789abcdef") {
		t.Fatalf("host changed after snapshot failure: %v", f.host.runs)
	}
}

func TestTakeoverIncludeAllAndSkipExistingMarker(t *testing.T) {
	f := newTakeoverFixture()
	managed := "saopanel:0123456789abcdef"
	f.installUFWActive(
		markerRule("ufw", managed, "ipv4", "22", "allow"),
		markerRule("ufw", "saopanel:fedcba9876543210", "ipv4", "443", "allow"))
	addInventoryRule(&f.inv, firewallinventory.Rule{
		Ref: "ufw:9", Backend: "ufw", Family: "ipv4", Table: "ufw", Chain: "IN",
		Direction: "in", Action: "allow", Protocol: "tcp", Ports: "80", Source: "any",
	})
	addInventoryRule(&f.inv, markerRule("iptables", "saopanel:fedcba9876543210", "ipv4", "443", "allow"))
	setActiveBackend(&f.inv, "iptables", false)
	res, err := f.manager.PreviewTakeover(context.Background(), TakeoverRequest{
		Target: "iptables", IncludeAll: true, GuardPorts: []int{22, 80}})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if res.Summary.Migrate != 2 || res.Summary.SkipExists != 1 || res.Summary.Unmanaged != 1 {
		t.Fatalf("summary = %+v groups=%+v", res.Summary, res.Groups)
	}
	for _, group := range res.Groups {
		if group.Marker == "saopanel:fedcba9876543210" && group.Outcome != "skip_exists" {
			t.Fatalf("existing marker = %+v", group)
		}
		if group.Outcome == "migrate" && group.Unmanaged && !ValidID(group.Marker[len(MarkerPrefix):]) {
			t.Fatalf("generated marker = %q", group.Marker)
		}
	}
	if !res.Guard.OK {
		t.Fatalf("guard = %+v", res.Guard)
	}
}

func TestTakeoverToUFWPreconfiguresThenEnables(t *testing.T) {
	f := newTakeoverFixture()
	f.installIPTablesActive(markerRule("iptables", "saopanel:0123456789abcdef", "ipv4", "22", "allow"))
	f.host.ufwOff = true
	res, err := f.manager.Takeover(context.Background(), TakeoverRequest{
		Target: "ufw", Confirm: "TAKE OVER ufw", GuardPorts: []int{22}})
	if err != nil {
		t.Fatalf("takeover: %v", err)
	}
	if res.Mode != "ufw" || f.mode != "ufw" || f.host.ufwOff {
		t.Fatalf("mode=%q hostOff=%v result=%+v", f.mode, f.host.ufwOff, res)
	}
	if len(f.host.ufw) == 0 || !strings.Contains(f.host.ufw[0].comment, "saopanel:") {
		t.Fatalf("ufw rules = %+v", f.host.ufw)
	}
	var sawRetain bool
	for _, step := range res.Steps {
		if step.Step == "retain_source" && step.Backend == "iptables" {
			sawRetain = true
		}
	}
	if !sawRetain {
		t.Fatalf("iptables source was not retained: %+v", res.Steps)
	}
}

func TestTakeoverPreviewConflictRequiresTarget(t *testing.T) {
	f := newTakeoverFixture()
	f.installUFWActive(markerRule("ufw", "saopanel:0123456789abcdef", "ipv4", "22", "allow"))
	setActiveBackend(&f.inv, "iptables", true)
	f.inv.Conflict = true
	f.inv.Mode = firewallinventory.ModeConfl
	res, err := f.manager.PreviewTakeover(context.Background(), TakeoverRequest{})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if res.Valid || res.Supported || !testContainsBlocker(res.Blockers, "target_required") {
		t.Fatalf("preview = %+v", res)
	}
	if _, err := f.manager.Takeover(context.Background(), TakeoverRequest{
		Confirm: "TAKE OVER "}); takeoverErrorCode(t, err) != CodeTargetRequired {
		t.Fatalf("apply without target = %v", err)
	}
}

func TestTakeoverAllowedArgvShapes(t *testing.T) {
	for _, argv := range [][]string{
		{"systemctl", "enable", "--now", "firewalld"},
		{"systemctl", "disable", "--now", "nftables"},
		{"systemctl", "is-active", "nftables"},
		{"firewall-cmd", "--get-default-zone"},
		{"firewall-cmd", "--permanent", "--list-all-zones"},
		{"nft", "list", "ruleset"},
		{"nft", "-j", "list", "ruleset"},
	} {
		if !AllowedArgv(argv) {
			t.Fatalf("allowed argv refused: %v", argv)
		}
	}
	for _, argv := range [][]string{
		{"systemctl", "enable", "--now", "ufw"},
		{"systemctl", "start", "firewalld"},
		{"nft", "flush", "ruleset"},
		{"iptables", "-P", "INPUT", "DROP"},
	} {
		if AllowedArgv(argv) {
			t.Fatalf("unsafe argv accepted: %v", argv)
		}
	}
}

func testContainsBlocker(blockers []string, prefix string) bool {
	for _, blocker := range blockers {
		if blocker == prefix || strings.HasPrefix(blocker, prefix+":") {
			return true
		}
	}
	return false
}

func TestTakeoverToFirewalldStartsServiceAndWritesPolicy(t *testing.T) {
	f := newTakeoverFixture()
	f.installUFWActive(markerRule("ufw", "saopanel:0123456789abcdef", "ipv4", "22", "allow"))
	f.host.firewalld.running = false
	res, err := f.manager.Takeover(context.Background(), TakeoverRequest{
		Target: "firewalld", Confirm: "TAKE OVER firewalld", GuardPorts: []int{22}})
	if err != nil {
		t.Fatalf("takeover: %v", err)
	}
	if res.Mode != "firewalld" || f.mode != "firewalld" {
		t.Fatalf("result = %+v mode=%q", res, f.mode)
	}
	if !f.host.firewalld.running || !f.host.systemd["firewalld"] {
		t.Fatalf("firewalld was not started")
	}
	if len(f.host.firewalld.policies) != 1 {
		t.Fatalf("policies = %+v", f.host.firewalld.policies)
	}
	if !f.host.ufwOff {
		t.Fatalf("ufw was not disabled")
	}
}

func TestTakeoverToNFTablesWritesFragmentAndRequiresInclude(t *testing.T) {
	f := newTakeoverFixture()
	f.installUFWActive(markerRule("ufw", "saopanel:0123456789abcdef", "ipv4", "22", "allow"))
	f.host.files["/etc/nftables.conf"] = "include \"/etc/nftables.d/*.nft\"\n"
	res, err := f.manager.Takeover(context.Background(), TakeoverRequest{
		Target: "nftables", Confirm: "TAKE OVER nftables", GuardPorts: []int{22}})
	if err != nil {
		t.Fatalf("takeover: %v", err)
	}
	if res.Mode != "nftables" || f.mode != "nftables" {
		t.Fatalf("result = %+v mode=%q", res, f.mode)
	}
	if !strings.Contains(f.host.files[NFTPersistencePath], "table inet saopanel") {
		t.Fatalf("fragment = %q", f.host.files[NFTPersistencePath])
	}
	if !f.host.systemd["nftables"] {
		t.Fatalf("nftables service was not enabled: %v", f.host.runs)
	}
	if !f.host.ufwOff {
		t.Fatalf("ufw was not disabled")
	}
}

func TestTakeoverToNFTablesRefusesUnsavedFragment(t *testing.T) {
	f := newTakeoverFixture()
	f.installUFWActive(markerRule("ufw", "saopanel:0123456789abcdef", "ipv4", "22", "allow"))
	// No /etc/nftables.conf include: the fragment cannot survive a reboot.
	_, err := f.manager.Takeover(context.Background(), TakeoverRequest{
		Target: "nftables", Confirm: "TAKE OVER nftables", GuardPorts: []int{22}})
	if err == nil {
		t.Fatal("expected a persistence refusal")
	}
	if f.host.ufwOff {
		t.Fatalf("ufw was disabled despite unsaved target")
	}
	if f.mode != "auto" {
		t.Fatalf("mode = %q", f.mode)
	}
}

func TestTakeoverFromFirewalldMigratesPolicyRules(t *testing.T) {
	f := newTakeoverFixture()
	marker := "saopanel:0123456789abcdef"
	setActiveBackend(&f.inv, "firewalld", true)
	f.inv.Mode = firewallinventory.ModeAuto
	f.inv.Suggested = "firewalld"
	f.inv.Selected = "firewalld"
	f.host.firewalld.running = true
	f.host.systemd["firewalld"] = true
	addInventoryRule(&f.inv, firewallinventory.Rule{
		Ref: "firewalld:policy:s0123456789abcdef:rich:1", Backend: "firewalld",
		Family: "ipv4", Table: "policy", Chain: "s0123456789abcdef",
		Direction: "in", Action: "allow", Protocol: "tcp", Ports: "22",
		Source: "any", Marker: marker, Comment: marker + " web",
	})
	res, err := f.manager.Takeover(context.Background(), TakeoverRequest{
		Target: "iptables", Confirm: "TAKE OVER iptables", GuardPorts: []int{22}})
	if err != nil {
		t.Fatalf("takeover: %v", err)
	}
	if res.Mode != "iptables" || !f.iptablesMarked(marker) {
		t.Fatalf("result = %+v tables=%v", res, f.host.tables)
	}
	if f.host.firewalld.running || f.host.systemd["firewalld"] {
		t.Fatalf("firewalld was not disabled")
	}
}
