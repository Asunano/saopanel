package firewallinventory

import "testing"

const firewalldFixture = `public (active)
  target: default
  icmp-block-inversion: no
  interfaces: eth0
  sources:
  services: ssh dhcpv6-client
  ports: 8080/tcp 8443/udp
  protocols:
  masquerade: no
  forward-ports:
	port=80:proto=tcp:toport=8080:toaddr=10.0.0.2
  source-ports:
  icmp-blocks:
  rich rules:
	rule family="ipv4" source address="203.0.113.0/24" port port="443" protocol="tcp" accept
	rule family="ipv4" service name="http" accept
trusted (active)
  target: ACCEPT
  interfaces:
  sources: 10.0.0.0/8
  services:
  ports:
  protocols:
  masquerade: no
  forward-ports:
  source-ports:
  icmp-blocks:
  rich rules:
`

func TestInspectFirewalld(t *testing.T) {
	host := newFakeHost(t)
	host.install("firewall-cmd", "systemctl")
	host.set([]string{"firewall-cmd", "--version"}, "1.2.0\n")
	host.set([]string{"firewall-cmd", "--state"}, "running\n")
	host.set([]string{"firewall-cmd", "--get-default-zone"}, "public\n")
	host.set([]string{"firewall-cmd", "--list-all-zones"}, firewalldFixture)
	host.set([]string{"systemctl", "is-active", "firewalld"}, "active\n")
	host.set([]string{"systemctl", "is-enabled", "firewalld"}, "enabled\n")

	inv := inspectFixture(t, host)
	if inv.Selected != "firewalld" || inv.Mode != ModeAuto || inv.Conflict {
		t.Fatalf("inventory = %+v", inv)
	}
	backend, ok := findBackend(inv, "firewalld")
	if !ok || !backend.Active || !backend.ServiceActive || !backend.ServiceEnabled {
		t.Fatalf("firewalld backend = %+v", backend)
	}
	public, ok := findDefault(inv, "public")
	if !ok || public.Policy != "default" || !public.Default {
		t.Fatalf("public default = %+v", public)
	}
	trusted, ok := findDefault(inv, "trusted")
	if !ok || trusted.Policy != "ACCEPT" || trusted.Default {
		t.Fatalf("trusted default = %+v", trusted)
	}
	var portRule, richRule, serviceRule bool
	for _, rule := range inv.Rules {
		switch {
		case rule.Ref == "firewalld:public:port:1" && rule.Ports == "8080" && rule.Protocol == "tcp":
			portRule = true
		case rule.Ref == "firewalld:public:service:3" && rule.Ports == "ssh":
			serviceRule = true
		case rule.Ref == "firewalld:public:rich:5" && rule.Ports == "443" &&
			rule.Source == "203.0.113.0/24" && rule.Action == "allow":
			richRule = true
		}
	}
	if !portRule || !richRule || !serviceRule {
		t.Fatalf("firewalld rules = %+v", inv.Rules)
	}
	if len(inv.Forwards) != 1 || inv.Forwards[0].DestinationIP != "10.0.0.2" ||
		inv.Forwards[0].DestinationPort != "8080" {
		t.Fatalf("firewalld forwards = %+v", inv.Forwards)
	}
}

const nftFixture = `{"nftables":[
 {"metainfo":{"version":"1.0.9"}},
 {"table":{"family":"inet","name":"filter","handle":1}},
 {"chain":{"family":"inet","table":"filter","name":"input","type":"filter","hook":"input","prio":0,"policy":"drop","handle":1}},
 {"chain":{"family":"inet","table":"filter","name":"output","type":"filter","hook":"output","prio":0,"policy":"accept","handle":2}},
 {"rule":{"family":"inet","table":"filter","chain":"input","handle":10,"comment":"saopanel:fedcba9876543210","expr":[
   {"match":{"op":"==","left":{"payload":{"protocol":"tcp","field":"dport"}},"right":22}},
   {"accept":null}]}},
 {"rule":{"family":"inet","table":"filter","chain":"input","handle":11,"expr":[
   {"match":{"op":"==","left":{"payload":{"protocol":"ip","field":"saddr"}},"right":{"prefix":{"addr":"10.0.0.0","len":8}}}},
   {"drop":null}]}},
 {"table":{"family":"ip","name":"nat","handle":5}},
 {"chain":{"family":"ip","table":"nat","name":"prerouting","type":"nat","hook":"prerouting","prio":-100,"policy":"accept","handle":3}},
 {"rule":{"family":"ip","table":"nat","chain":"prerouting","handle":20,"expr":[
   {"match":{"op":"==","left":{"payload":{"protocol":"tcp","field":"dport"}},"right":80}},
   {"dnat":{"addr":"10.0.0.2","port":8080}}]}}
]}`

func TestInspectNFTables(t *testing.T) {
	host := newFakeHost(t)
	host.install("nft", "systemctl")
	host.set([]string{"nft", "--version"}, "nftables v1.0.9 (Old Doc Yak)\n")
	host.set([]string{"nft", "-j", "list", "ruleset"}, nftFixture)
	host.set([]string{"systemctl", "is-active", "nftables"}, "inactive\n")
	host.set([]string{"systemctl", "is-enabled", "nftables"}, "disabled\n")

	inv := inspectFixture(t, host)
	if inv.Selected != "nftables" || inv.Conflict {
		t.Fatalf("inventory selected/mode = %q / %+v", inv.Selected, inv.Conflicts)
	}
	backend, ok := findBackend(inv, "nftables")
	if !ok || !backend.Active || !backend.RuntimeRules {
		t.Fatalf("nftables backend = %+v", backend)
	}
	if got, ok := findDefault(inv, "input"); !ok || got.Policy != "drop" || got.Family != "inet" {
		t.Fatalf("input policy = %+v", got)
	}
	rule, ok := findRule(inv, "nft:inet:filter:input:10")
	if !ok || !rule.Managed || rule.Ports != "22" || rule.Action != "allow" ||
		rule.Direction != "in" {
		t.Fatalf("nft rule = %+v", rule)
	}
	drop, ok := findRule(inv, "nft:inet:filter:input:11")
	if !ok || drop.Source != "10.0.0.0/8" || drop.Action != "deny" {
		t.Fatalf("nft drop rule = %+v", drop)
	}
	if len(inv.Forwards) != 1 || inv.Forwards[0].Ref != "nft:ip:nat:prerouting:20" ||
		inv.Forwards[0].DestinationIP != "10.0.0.2" {
		t.Fatalf("nft forwards = %+v", inv.Forwards)
	}
}

func TestInspectIPv6AndNoBackends(t *testing.T) {
	host := newFakeHost(t)
	host.install("ip6tables", "ip6tables-save")
	host.set([]string{"ip6tables", "--version"}, "ip6tables v1.8.7 (nf_tables)\n")
	host.set([]string{"ip6tables", "-S"}, "-P INPUT DROP\n-A INPUT -p tcp -m tcp --dport 22 -j ACCEPT\n")
	host.set([]string{"ip6tables-save"}, ":INPUT DROP [0:0]\n-A INPUT -p tcp -m tcp --dport 22 -j ACCEPT\n")

	inv := inspectFixture(t, host)
	backend, ok := findBackend(inv, "ip6tables")
	if !ok || !backend.Active || backend.Family != "ipv6" {
		t.Fatalf("ip6tables backend = %+v", backend)
	}
	if got, ok := findDefault(inv, "INPUT"); !ok || got.Policy != "DROP" {
		t.Fatalf("ip6 default = %+v", got)
	}

	empty := inspectFixture(t, newFakeHost(t))
	if !empty.Available || empty.Mode != ModeNone || empty.Conflict {
		t.Fatalf("empty inventory = available:%v mode:%q conflict:%v",
			empty.Available, empty.Mode, empty.Conflict)
	}
	if empty.Rules == nil || empty.Defaults == nil || empty.DockerPorts == nil {
		t.Fatal("empty collections must be non-nil on the wire")
	}
}

func TestReadOnlyAllowlist(t *testing.T) {
	allowed := [][]string{
		{"ufw", "status", "verbose"},
		{"ufw", "status", "numbered"},
		{"ufw", "--version"},
		{"iptables", "-S"},
		{"iptables-save"},
		{"ip6tables", "-S"},
		{"nft", "-j", "list", "ruleset"},
		{"firewall-cmd", "--state"},
		{"firewall-cmd", "--list-all-zones"},
		{"systemctl", "is-active", "firewalld"},
		{"systemctl", "is-enabled", "nftables"},
		{"docker", "ps", "--no-trunc", "--format", "{{json .}}"},
	}
	for _, argv := range allowed {
		if !ReadOnlyArgv(argv) {
			t.Errorf("expected allowed: %v", argv)
		}
	}
	denied := [][]string{
		{"ufw", "allow", "22"},
		{"ufw", "enable"},
		{"iptables", "-A", "INPUT", "-j", "ACCEPT"},
		{"iptables", "-F"},
		{"iptables", "-P", "INPUT", "DROP"},
		{"nft", "flush", "ruleset"},
		{"firewall-cmd", "--add-port=80/tcp"},
		{"systemctl", "restart", "firewalld"},
		{"systemctl", "is-active", "sshd"},
		{"docker", "run", "alpine"},
		{"sh", "-c", "ufw status"},
	}
	for _, argv := range denied {
		if ReadOnlyArgv(argv) {
			t.Errorf("expected denied: %v", argv)
		}
	}
}

const nftTextFixture = `table inet filter {
	chain input {
		type filter hook input priority filter; policy drop;
		tcp dport 22 accept # handle 10
		ip saddr 10.0.0.0/8 drop # handle 11
	}
	chain output {
		type filter hook output priority filter; policy accept;
	}
}`

func TestInspectNFTTextFallback(t *testing.T) {
	host := newFakeHost(t)
	host.install("nft", "systemctl")
	host.set([]string{"nft", "--version"}, "nftables v1.0.9\n")
	host.setResult([]string{"nft", "-j", "list", "ruleset"}, ExecResult{Stderr: "json unsupported", ExitCode: 1})
	host.set([]string{"nft", "list", "ruleset", "-a"}, nftTextFixture)
	host.set([]string{"systemctl", "is-active", "nftables"}, "inactive\n")
	host.set([]string{"systemctl", "is-enabled", "nftables"}, "disabled\n")

	inv := inspectFixture(t, host)
	backend, ok := findBackend(inv, "nftables")
	if !ok || !backend.Active || backend.RuleCount != 2 {
		t.Fatalf("nft text backend = %+v", backend)
	}
	if got, ok := findDefault(inv, "input"); !ok || got.Policy != "drop" {
		t.Fatalf("nft text input policy = %+v", got)
	}
	if rule, ok := findRule(inv, "nft:inet:filter:input:10"); !ok || rule.Ports != "22" || rule.Action != "allow" {
		t.Fatalf("nft text rule = %+v", rule)
	}
}

func TestParseDockerPSPorts(t *testing.T) {
	ports := parseDockerPS(`{"Names":"web","Ports":"0.0.0.0:8080->80/tcp, [::]:8443->443/tcp, 9000/tcp"}`)
	if len(ports) != 3 {
		t.Fatalf("ports = %+v", ports)
	}
	if ports[0].HostPort != "8080" || ports[0].ContainerPort != "80" || !ports[0].Published {
		t.Fatalf("v4 mapping = %+v", ports[0])
	}
	if ports[1].HostIP != "::" || ports[1].HostPort != "8443" || ports[1].Protocol != "tcp" {
		t.Fatalf("v6 mapping = %+v", ports[1])
	}
	if ports[2].Published || ports[2].ContainerPort != "9000" {
		t.Fatalf("exposed port = %+v", ports[2])
	}
}
