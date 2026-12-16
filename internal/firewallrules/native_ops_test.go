package firewallrules

import (
	"context"
	"strings"
	"testing"
)

func TestFirewalldPolicyParser(t *testing.T) {
	out := `allow-host-ipv6 (active)
  target: CONTINUE
  ingress-zones: ANY
  egress-zones: HOST
  rich rules:
	rule family="ipv6" icmp-type name="neighbour-advertisement" accept
s0123456789abcdef
  target: CONTINUE
  ingress-zones: HOST
  egress-zones: ANY
  description: saopanel:0123456789abcdef web
  rich rules:
	rule family="ipv4" destination address="10.0.0.0/8" port port="443" protocol="tcp" drop
`
	policies := parseFirewalldPolicies(out)
	if len(policies) != 2 {
		t.Fatalf("policies = %+v", policies)
	}
	policy, ok := findFirewalldPolicy(policies, "s0123456789abcdef")
	if !ok || len(policy.rich) != 1 || !strings.Contains(policy.rich[0], "destination") {
		t.Fatalf("policy = %+v", policy)
	}
	if !richRulesAllMine(policy.rich) {
		t.Fatal("own rich rule rejected")
	}
	other, _ := findFirewalldPolicy(policies, "allow-host-ipv6")
	if richRulesAllMine(other.rich) {
		t.Fatal("foreign icmp-type rule accepted as ours")
	}
}

func TestNFTAndFirewalldPersistStatus(t *testing.T) {
	host := nativeHost()
	host.nft.table = true
	mgr, _ := newOpsManager(t, host)
	status, err := mgr.PersistStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	tools := map[string]PersistBackend{}
	for _, backend := range status.Backends {
		tools[backend.Backend] = backend
	}
	if !tools["firewalld"].Available || tools["firewalld"].Tool != "firewall-cmd" {
		t.Fatalf("firewalld status = %+v", tools["firewalld"])
	}
	if !tools["nftables"].Available || tools["nftables"].Path != NFTPersistencePath {
		t.Fatalf("nftables status = %+v", tools["nftables"])
	}
	if _, err := mgr.Persist(context.Background(), PersistRequest{Backend: "nftables"}); err != nil {
		t.Fatal(err)
	}
	status, _ = mgr.PersistStatus(context.Background())
	if status.LastSave == nil || status.LastSave.Backend != "nftables" || !status.LastSave.Saved {
		t.Fatalf("last save = %+v", status.LastSave)
	}
}

func TestSwitchToNativeModeOnlyChangesState(t *testing.T) {
	host := nativeHost()
	mgr, state := newOpsManager(t, host)
	res, err := mgr.SwitchBackend(context.Background(), BackendSwitchRequest{Mode: "nftables"})
	if err != nil {
		t.Fatal(err)
	}
	if res.HostChanged || state.mode != "nftables" {
		t.Fatalf("result = %+v state=%s", res, state.mode)
	}
	if len(host.runs) != 0 {
		t.Fatalf("switch ran commands: %v", host.runs)
	}
	if _, err := mgr.SwitchBackend(context.Background(), BackendSwitchRequest{Mode: "pf"}); err == nil {
		t.Fatal("invalid mode accepted")
	}
}

func TestNativeMissingBinaryUnsupported(t *testing.T) {
	host := newFakeHost()
	mgr, _ := newOpsManager(t, host)
	_, err := mgr.AddRule(context.Background(), AddRuleRequest{
		Backend: "nftables", Family: "ipv4", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80",
	})
	if codedErrorCode(err) != CodeUnsupported {
		t.Fatalf("nft missing err = %v", err)
	}
	_, err = mgr.AddRule(context.Background(), AddRuleRequest{
		Backend: "firewalld", Family: "ipv4", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80",
	})
	if codedErrorCode(err) != CodeUnsupported {
		t.Fatalf("firewalld missing err = %v", err)
	}
	if len(host.runs) != 0 {
		t.Fatalf("missing binary ran commands: %v", host.runs)
	}
}

func TestNormalizeForwardNativeFamilies(t *testing.T) {
	base := AddForwardRequest{Backend: "nftables", Protocol: "tcp", PublicPort: 8080,
		DestinationIP: "10.0.0.5", DestinationPort: 80}
	norm, _, family, err := normalizeForward(base)
	if err != nil || family != "ipv4" || norm.Backend != "nftables" {
		t.Fatalf("norm = %+v family=%s err=%v", norm, family, err)
	}
	base.Family = "ipv6"
	base.DestinationIP = "2001:db8::1"
	if _, _, family, err := normalizeForward(base); err != nil || family != "ipv6" {
		t.Fatalf("v6 err = %v family=%s", err, family)
	}
	base.Family = "ipv4"
	if _, _, _, err := normalizeForward(base); err == nil {
		t.Fatal("mismatched family accepted")
	}
}
