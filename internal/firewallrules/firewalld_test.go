package firewallrules

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func nativeHost() *fakeHost {
	host := newFakeHost()
	host.binaries["firewall-cmd"] = true
	host.binaries["nft"] = true
	host.files["/etc/nftables.conf"] = "include \"/etc/nftables.d/*.conf\"\n"
	return host
}

func codedErrorCode(err error) string {
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code()
	}
	return ""
}

func TestFirewalldAddInboundBothFamiliesAndDelete(t *testing.T) {
	host := nativeHost()
	mgr, _ := newOpsManager(t, host)
	res, err := mgr.AddRule(context.Background(), AddRuleRequest{
		Backend: "firewalld", Family: "both", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80", Note: "web",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Count != 2 || res.Native != "s"+res.ID {
		t.Fatalf("result = %+v", res)
	}
	if !res.Persist.Saved || res.Persist.Tool != "firewall-cmd" {
		t.Fatalf("persist = %+v", res.Persist)
	}
	policy := host.firewalld.policies[res.Native]
	if policy == nil {
		t.Fatalf("policy missing: %+v", host.firewalld.policies)
	}
	if policy.target != "CONTINUE" || policy.priority != "-1" ||
		strings.Join(policy.ingress, ",") != "ANY" ||
		strings.Join(policy.egress, ",") != "HOST" {
		t.Fatalf("policy = %+v", policy)
	}
	if len(policy.rich) != 2 || !strings.Contains(policy.rich[0], `family="ipv4"`) ||
		!strings.Contains(policy.rich[1], `family="ipv6"`) ||
		!strings.Contains(policy.rich[0], `port="80"`) {
		t.Fatalf("rich = %#v", policy.rich)
	}
	if !strings.Contains(policy.description, "saopanel:"+res.ID) {
		t.Fatalf("description = %q", policy.description)
	}
	del, err := mgr.DeleteRule(context.Background(), res.ID)
	if err != nil {
		t.Fatal(err)
	}
	if del.Deleted != 2 || !containsString(del.Backends, "firewalld") {
		t.Fatalf("delete = %+v", del)
	}
	if host.firewalld.policies[res.Native] != nil {
		t.Fatal("policy survived delete")
	}
	if _, err := mgr.DeleteRule(context.Background(), res.ID); codedErrorCode(err) != CodeNotFound {
		t.Fatalf("second delete err = %v", err)
	}
}

func TestFirewalldOutboundUsesDestinationAndDuplicateMarker(t *testing.T) {
	host := nativeHost()
	mgr, _ := newOpsManager(t, host)
	e, err := normalizeAddRule(AddRuleRequest{
		Backend: "firewalld", Family: "ipv4", Direction: "out", Action: "deny",
		Protocol: "tcp", Ports: "443", Sources: []string{"10.0.0.0/8"},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := "0123456789abcdef"
	if _, _, err := mgr.addRuleLocked(context.Background(), e, id); err != nil {
		t.Fatal(err)
	}
	policy := host.firewalld.policies[firewalldPolicyName(id)]
	if policy == nil {
		t.Fatal("policy missing")
	}
	if strings.Join(policy.ingress, ",") != "HOST" || strings.Join(policy.egress, ",") != "ANY" {
		t.Fatalf("zones = %+v", policy)
	}
	if len(policy.rich) != 1 || !strings.Contains(policy.rich[0], `destination address="10.0.0.0/8"`) ||
		!strings.HasSuffix(policy.rich[0], " drop") {
		t.Fatalf("rich = %#v", policy.rich)
	}
	if _, _, err := mgr.addRuleLocked(context.Background(), e, id); codedErrorCode(err) != CodeExists {
		t.Fatalf("duplicate err = %v", err)
	}
}

func TestFirewalldVersionAndStateFailClosed(t *testing.T) {
	host := nativeHost()
	host.firewalld.version = "0.8.7"
	mgr, _ := newOpsManager(t, host)
	_, err := mgr.AddRule(context.Background(), AddRuleRequest{
		Backend: "firewalld", Family: "ipv4", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80",
	})
	if codedErrorCode(err) != CodeUnsupported || !strings.Contains(err.Error(), "0.9") {
		t.Fatalf("old version err = %v", err)
	}
	if len(host.firewalld.policies) != 0 {
		t.Fatal("old version wrote a policy")
	}
	host.firewalld.version = "0.9.11"
	host.firewalld.running = false
	_, err = mgr.AddRule(context.Background(), AddRuleRequest{
		Backend: "firewalld", Family: "ipv4", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80",
	})
	if codedErrorCode(err) != CodeUnsupported {
		t.Fatalf("stopped daemon err = %v", err)
	}
}

func TestFirewalldReloadFailureRollsBackPolicy(t *testing.T) {
	host := nativeHost()
	host.firewalld.failReload = true
	mgr, _ := newOpsManager(t, host)
	_, err := mgr.AddRule(context.Background(), AddRuleRequest{
		Backend: "firewalld", Family: "ipv4", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80",
	})
	if codedErrorCode(err) != CodeApplyFailed {
		t.Fatalf("err = %v", err)
	}
	if len(host.firewalld.policies) != 0 {
		t.Fatalf("rollback left policies: %+v", host.firewalld.policies)
	}
}

func TestFirewalldRefusesPolicyWithUnknownRichRule(t *testing.T) {
	host := nativeHost()
	mgr, _ := newOpsManager(t, host)
	id := "0123456789abcdef"
	name := firewalldPolicyName(id)
	host.firewalld.policies[name] = &fakePolicy{rich: []string{
		`rule family="ipv4" source address="192.0.2.1" log prefix="x" accept`,
	}}
	_, err := mgr.DeleteRule(context.Background(), id)
	if codedErrorCode(err) != CodeApplyFailed {
		t.Fatalf("err = %v", err)
	}
	if host.firewalld.policies[name] == nil {
		t.Fatal("unknown policy was deleted")
	}
}

func TestFirewalldForwardUnsupported(t *testing.T) {
	host := nativeHost()
	mgr, _ := newOpsManager(t, host)
	_, err := mgr.AddForward(context.Background(), AddForwardRequest{
		Backend: "firewalld", Protocol: "tcp", PublicPort: 8080,
		DestinationIP: "10.0.0.5", DestinationPort: 80,
	})
	if codedErrorCode(err) != CodeUnsupported {
		t.Fatalf("err = %v", err)
	}
}
