package firewallrules

// A fake host for takeover tests. It embeds the rule-engine fake and adds the
// two service switches, firewalld's permanent-zone read, the nft ruleset read
// and the narrow file removers. No test starts a process.

import (
	"context"
	"strings"
	"time"

	"saopanel/internal/firewallinventory"
	"saopanel/internal/firewallstate"
)

type takeoverHost struct {
	*fakeHost
	systemd       map[string]bool
	defaultZone   string
	permanentZone string
	nftRuleset    string
	removed       map[string]bool
	snapshots     map[string]string
	failPrefix    []string
}

func newTakeoverHost() *takeoverHost {
	base := newFakeHost()
	base.binaries["systemctl"] = true
	base.binaries["firewall-cmd"] = true
	base.binaries["nft"] = true
	base.binaries["netfilter-persistent"] = true
	base.binaries["iptables-save"] = true
	base.binaries["ip6tables-save"] = true
	base.firewalld.running = false
	return &takeoverHost{
		fakeHost:    base,
		systemd:     map[string]bool{"firewalld": false, "nftables": false},
		defaultZone: "public",
		permanentZone: "public (active)\n  target: default\n  services: ssh dhcpv6-client\n" +
			"  ports: \n  rich rules:\n",
		nftRuleset: "table inet filter {\n\tchain input {\n\t\ttype filter hook input priority 0; policy accept;\n\t}\n}\n",
		removed:    map[string]bool{},
		snapshots:  map[string]string{},
	}
}

func (h *takeoverHost) fail(argv string) bool {
	for _, prefix := range h.failPrefix {
		if strings.HasPrefix(argv, prefix) {
			return true
		}
	}
	return false
}

func (h *takeoverHost) Run(ctx context.Context, argv []string) (ExecResult, error) {
	line := strings.Join(argv, " ")
	if h.fail(line) {
		return ExecResult{ExitCode: 1, Stderr: "injected failure"}, nil
	}
	if argv[0] == "ufw" && len(argv) == 3 && argv[1] == "show" && argv[2] == "added" {
		return ExecResult{Stdout: h.renderUFWAddedComments()}, nil
	}
	switch argv[0] {
	case "systemctl":
		return h.runSystemctl(argv)
	case "firewall-cmd":
		if out, handled := h.runFirewalldRead(argv); handled {
			return out, nil
		}
	case "nft":
		if len(argv) == 3 && argv[1] == "list" && argv[2] == "ruleset" {
			return ExecResult{Stdout: h.nftRuleset}, nil
		}
		if len(argv) == 4 && argv[1] == "-j" && argv[2] == "list" && argv[3] == "ruleset" {
			return ExecResult{Stdout: `{"nftables":[]}`}, nil
		}
	}
	return h.fakeHost.Run(ctx, argv)
}

func (h *takeoverHost) runSystemctl(argv []string) (ExecResult, error) {
	if len(argv) == 3 && argv[1] == "is-active" {
		if h.systemd[argv[2]] {
			return ExecResult{Stdout: "active\n"}, nil
		}
		return ExecResult{ExitCode: 3, Stdout: "inactive\n"}, nil
	}
	if len(argv) == 4 && (argv[1] == "enable" || argv[1] == "disable") && argv[2] == "--now" {
		active := argv[1] == "enable"
		h.systemd[argv[3]] = active
		if argv[3] == "firewalld" {
			h.firewalld.running = active
		}
		return ExecResult{}, nil
	}
	return ExecResult{ExitCode: 1, Stderr: "unexpected systemctl argv"}, nil
}

func (h *takeoverHost) runFirewalldRead(argv []string) (ExecResult, bool) {
	if len(argv) == 2 && argv[1] == "--get-default-zone" {
		return ExecResult{Stdout: h.defaultZone + "\n"}, true
	}
	if len(argv) == 3 && argv[1] == "--permanent" && argv[2] == "--get-default-zone" {
		return ExecResult{Stdout: h.defaultZone + "\n"}, true
	}
	if len(argv) == 3 && argv[1] == "--permanent" && argv[2] == "--list-all-zones" {
		return ExecResult{Stdout: h.permanentZone}, true
	}
	return ExecResult{}, false
}

func (h *takeoverHost) renderUFWAddedComments() string {
	var b strings.Builder
	b.WriteString("Added user rules (see 'ufw status' for running firewall):\n")
	for _, rule := range h.ufw {
		args := []string{"ufw", rule.action}
		if rule.proto != "" {
			args = append(args, "proto", rule.proto)
		}
		if rule.source != "" {
			args = append(args, "from", rule.source, "to", "any")
		}
		if rule.port != "" {
			args = append(args, "port", rule.port)
		}
		if rule.comment != "" {
			args = append(args, "comment", "'"+rule.comment+"'")
		}
		b.WriteString(strings.Join(args, " ") + "\n")
	}
	return b.String()
}

func (h *takeoverHost) WriteNFTPersistence(data []byte) (string, error) {
	h.files[NFTPersistencePath] = string(data)
	return NFTPersistencePath, nil
}

func (h *takeoverHost) RemoveNFTPersistence() error {
	h.removed["nft"] = true
	delete(h.files, NFTPersistencePath)
	return nil
}

func (h *takeoverHost) RemovePersistence(name string) error {
	h.removed[name] = true
	return nil
}

func markerChain(backend string) string {
	switch backend {
	case "ufw":
		return "IN"
	case "nftables":
		return "input"
	case "firewalld":
		return "public"
	}
	return "INPUT"
}

func (h *takeoverHost) run(argv string) bool {
	for _, line := range h.runs {
		if line == argv {
			return true
		}
	}
	return false
}

// takeoverFixture is the manager plus the mutable pieces a test asserts on.
type takeoverFixture struct {
	host    *takeoverHost
	manager *Manager
	mode    string
	inv     firewallinventory.Inventory
	now     time.Time
}

func newTakeoverFixture() *takeoverFixture {
	f := &takeoverFixture{host: newTakeoverHost(), mode: firewallstate.ModeAuto,
		now: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)}
	f.inv = takeoverInventory()
	f.manager = New(Options{
		Host: f.host, Now: func() time.Time { return f.now },
		Mode: func() string { return f.mode },
		SetMode: func(mode string) (string, error) {
			previous := f.mode
			f.mode = mode
			return previous, nil
		},
		RecordPersist: func(firewallstate.SaveRecord) error { return nil },
		SaveSnapshot: func(kind string, data []byte) (string, error) {
			f.host.snapshots[kind] = string(data)
			return "/state/firewall/snapshots/" + kind + ".txt", nil
		},
		Inspect: func(context.Context) (firewallinventory.Inventory, error) {
			return f.inv, nil
		},
	})
	return f
}

func takeoverInventory() firewallinventory.Inventory {
	inv := firewallinventory.NewInventory(time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC), "test")
	inv.Available = true
	inv.Mode = firewallinventory.ModeNone
	inv.ConfiguredMode = firewallstate.ModeAuto
	return inv
}

func setActiveBackend(inv *firewallinventory.Inventory, name string, active bool) {
	for i := range inv.Backends {
		if inv.Backends[i].Name == name {
			inv.Backends[i].Active = active
			return
		}
	}
	inv.Backends = append(inv.Backends, firewallinventory.Backend{
		Name: name, Family: "both", Installed: true, Active: active,
	})
}

func addInventoryRule(inv *firewallinventory.Inventory, rule firewallinventory.Rule) {
	rule.Managed = rule.Marker != ""
	inv.Rules = append(inv.Rules, rule)
}

func markerRule(backend, marker, family, port, action string) firewallinventory.Rule {
	return firewallinventory.Rule{
		Ref: "ref-" + marker, Backend: backend, Family: family, Table: "filter",
		Chain: markerChain(backend), Direction: "in", Action: action,
		Protocol: "tcp", Ports: port, Source: "any", Marker: marker,
		Comment: marker + " web",
	}
}

func (f *takeoverFixture) installUFWActive(rules ...firewallinventory.Rule) {
	setActiveBackend(&f.inv, "ufw", true)
	f.inv.Mode = firewallinventory.ModeAuto
	f.inv.Suggested = "ufw"
	f.inv.Selected = "ufw"
	f.host.ufwOff = false
	for _, rule := range rules {
		f.host.ufw = append(f.host.ufw, fakeUFWRule{
			action: rule.Action, proto: rule.Protocol, source: rule.Source,
			port: rule.Ports, comment: rule.Comment,
		})
		addInventoryRule(&f.inv, rule)
	}
}

func (f *takeoverFixture) installIPTablesActive(rules ...firewallinventory.Rule) {
	setActiveBackend(&f.inv, "iptables", true)
	f.inv.Mode = firewallinventory.ModeAuto
	f.inv.Suggested = "iptables"
	f.inv.Selected = "iptables"
	setActiveBackend(&f.inv, "ip6tables", false)
	for _, rule := range rules {
		f.host.tables["iptables|filter"] = append(f.host.tables["iptables|filter"],
			[]string{"-A", "INPUT", "-p", rule.Protocol, "--dport", rule.Ports,
				"-m", "comment", "--comment", rule.Comment, "-j", "ACCEPT"})
		addInventoryRule(&f.inv, rule)
	}
}

func (f *takeoverFixture) iptablesMarked(marker string) bool {
	for _, line := range f.host.tables["iptables|filter"] {
		if strings.Contains(strings.Join(line, " "), marker) {
			return true
		}
	}
	return false
}
