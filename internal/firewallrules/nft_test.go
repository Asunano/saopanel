package firewallrules

import (
	"context"
	"strings"
	"testing"
)

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func TestNFTAddInboundBothFamiliesAndDeleteByHandle(t *testing.T) {
	host := nativeHost()
	mgr, _ := newOpsManager(t, host)
	res, err := mgr.AddRule(context.Background(), AddRuleRequest{
		Backend: "nftables", Family: "both", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80", Note: "web",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Count != 2 || res.Native != "inet saopanel" || !res.Persist.Saved {
		t.Fatalf("result = %+v", res)
	}
	if !host.nft.table || !host.nft.chains[nftChainInput] || !host.nft.chains[nftChainOutput] {
		t.Fatalf("table/chains = %+v %+v", host.nft.table, host.nft.chains)
	}
	if len(host.nft.rules) != 2 {
		t.Fatalf("rules = %+v", host.nft.rules)
	}
	for _, rule := range host.nft.rules {
		if rule.comment != "saopanel:"+res.ID+" web" || rule.handle == 0 {
			t.Fatalf("rule = %+v", rule)
		}
	}
	if !strings.Contains(host.writes["nft"], "table inet saopanel") {
		t.Fatalf("fragment = %q", host.writes["nft"])
	}
	del, err := mgr.DeleteRule(context.Background(), res.ID)
	if err != nil {
		t.Fatal(err)
	}
	if del.Deleted != 2 || !containsString(del.Backends, "nftables") || len(host.nft.rules) != 0 {
		t.Fatalf("delete = %+v rules=%+v", del, host.nft.rules)
	}
	if _, err := mgr.DeleteRule(context.Background(), res.ID); codedErrorCode(err) != CodeNotFound {
		t.Fatalf("second delete err = %v", err)
	}
}

func TestNFTDuplicateMarkerAndNoFlush(t *testing.T) {
	host := nativeHost()
	mgr, _ := newOpsManager(t, host)
	e, err := normalizeAddRule(AddRuleRequest{
		Backend: "nftables", Family: "ipv4", Direction: "out", Action: "deny",
		Protocol: "udp", Ports: "53",
	})
	if err != nil {
		t.Fatal(err)
	}
	id := "0123456789abcdef"
	if _, _, err := mgr.addRuleLocked(context.Background(), e, id); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mgr.addRuleLocked(context.Background(), e, id); codedErrorCode(err) != CodeExists {
		t.Fatalf("duplicate err = %v", err)
	}
	host.nft.failAddAfter = 2
	e2, _ := normalizeAddRule(AddRuleRequest{
		Backend: "nftables", Family: "ipv4", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "81,82",
	})
	if _, _, err := mgr.addRuleLocked(context.Background(), e2, "0000000000000001"); err == nil {
		t.Fatal("injected add failure did not fail")
	}
	for _, run := range host.runs {
		lower := strings.ToLower(run)
		for _, forbidden := range []string{"flush", "delete table", "delete chain"} {
			if strings.Contains(lower, forbidden) {
				t.Fatalf("forbidden nft command: %s", run)
			}
		}
	}
	if !strings.Contains(strings.Join(host.runs, "\n"), "delete rule inet saopanel input handle") {
		t.Fatalf("cleanup did not delete by handle: %v", host.runs)
	}
}

func TestNFTPersistenceFailureIsNotSuccess(t *testing.T) {
	host := nativeHost()
	host.nft.persistFail = true
	mgr, _ := newOpsManager(t, host)
	res, err := mgr.AddRule(context.Background(), AddRuleRequest{
		Backend: "nftables", Family: "ipv4", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Persist.Saved || !res.Persist.Attempted {
		t.Fatalf("persist = %+v", res.Persist)
	}
	if !containsWarning(res.Warnings, "持久化") {
		t.Fatalf("warnings = %v", res.Warnings)
	}
}

func TestNFTMissingIncludeIsReportedUnsaved(t *testing.T) {
	host := nativeHost()
	host.files["/etc/nftables.conf"] = "flush ruleset\n"
	mgr, _ := newOpsManager(t, host)
	res, err := mgr.AddRule(context.Background(), AddRuleRequest{
		Backend: "nftables", Family: "ipv4", Direction: "in", Action: "allow",
		Protocol: "tcp", Ports: "80",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Persist.Saved || !strings.Contains(res.Persist.Detail+nftPersistDetail, "include") {
		t.Fatalf("persist = %+v", res.Persist)
	}
	if _, ok := host.writes["nft"]; !ok {
		t.Fatal("fragment was not written")
	}
}

func TestNFTForwardAddAndDelete(t *testing.T) {
	host := nativeHost()
	mgr, _ := newOpsManager(t, host)
	res, err := mgr.AddForward(context.Background(), AddForwardRequest{
		Backend: "nftables", Family: "ipv4", Protocol: "tcp", PublicPort: 8080,
		DestinationIP: "10.0.0.5", DestinationPort: 80, ForwardRule: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Count != 2 || res.Native != "inet saopanel" || !res.IPForward {
		t.Fatalf("result = %+v", res)
	}
	if !host.nft.chains[nftChainPrerouting] || !host.nft.chains[nftChainForward] {
		t.Fatalf("nat/forward chain missing: %+v", host.nft.chains)
	}
	if len(host.nft.rules) != 2 {
		t.Fatalf("rules = %+v", host.nft.rules)
	}
	if !strings.Contains(strings.Join(host.runs, "\n"), "dnat ip to 10.0.0.5:80") {
		t.Fatalf("dnat argv missing: %v", host.runs)
	}
	del, err := mgr.DeleteForward(context.Background(), res.ID)
	if err != nil {
		t.Fatal(err)
	}
	if del.Deleted != 2 || len(host.nft.rules) != 0 {
		t.Fatalf("delete = %+v rules=%+v", del, host.nft.rules)
	}
}

func containsWarning(warnings []string, part string) bool {
	for _, warning := range warnings {
		if strings.Contains(warning, part) {
			return true
		}
	}
	return false
}
