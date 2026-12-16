package firewallrules

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// fakeHost is a tiny model of ufw and the iptables rule lists. It speaks only
// enough of each command for the manager and never runs a process.
type fakeHost struct {
	binaries     map[string]bool
	ufw          []fakeUFWRule
	tables       map[string][][]string
	files        map[string]string
	writes       map[string]string
	runs         []string
	saveFail     bool
	ipFwd        string
	ufwOff       bool
	enableNoop   bool
	sysctl       map[string]string
	sysctlFail   map[string]bool
	addFailAfter int
	ufwAdded     string
	firewalld    *fakeFirewalld
	nft          *fakeNft
}

type fakeUFWRule struct {
	action  string
	proto   string
	source  string
	port    string
	comment string
}

func newFakeHost() *fakeHost {
	return &fakeHost{
		binaries:   map[string]bool{"ufw": true, "iptables": true, "ip6tables": true},
		tables:     map[string][][]string{},
		files:      map[string]string{},
		writes:     map[string]string{},
		ipFwd:      "1",
		sysctl:     map[string]string{},
		sysctlFail: map[string]bool{},
		firewalld:  newFakeFirewalld(),
		nft:        newFakeNft(),
	}
}

func (h *fakeHost) LookPath(name string) (string, error) {
	if h.binaries[name] {
		return "/usr/sbin/" + name, nil
	}
	return "", fmt.Errorf("%s: not found", name)
}

func (h *fakeHost) ReadFile(path string) ([]byte, error) {
	if path == "/proc/sys/net/ipv4/ip_forward" ||
		path == "/proc/sys/net/ipv6/conf/all/forwarding" {
		return []byte(h.ipFwd + "\n"), nil
	}
	if value, ok := h.sysctl[path]; ok {
		return []byte(value + "\n"), nil
	}
	if value, ok := h.files[path]; ok {
		return []byte(value), nil
	}
	return nil, fmt.Errorf("no file %s", path)
}

func (h *fakeHost) WritePersistence(name string, data []byte) (string, error) {
	h.writes[name] = string(data)
	return "/etc/iptables/" + name, nil
}

func (h *fakeHost) WriteSysctlFile(data []byte) (string, error) {
	h.writes["sysctl"] = string(data)
	return "/etc/sysctl.d/99-saopanel.conf", nil
}

func (h *fakeHost) Run(_ context.Context, argv []string) (ExecResult, error) {
	h.runs = append(h.runs, strings.Join(argv, " "))
	switch argv[0] {
	case "ufw":
		return h.runUFW(argv)
	case "iptables", "ip6tables":
		return h.runIPTables(argv)
	case "iptables-save":
		if h.saveFail {
			return ExecResult{ExitCode: 1, Stderr: "save failed"}, nil
		}
		return ExecResult{Stdout: h.renderSave("ipv4")}, nil
	case "ip6tables-save":
		if h.saveFail {
			return ExecResult{ExitCode: 1, Stderr: "save failed"}, nil
		}
		return ExecResult{Stdout: h.renderSave("ipv6")}, nil
	case "netfilter-persistent":
		if h.saveFail {
			return ExecResult{ExitCode: 1, Stderr: "persist failed"}, nil
		}
		return ExecResult{}, nil
	case "firewall-cmd":
		return h.runFirewalld(argv)
	case "nft":
		return h.runNFT(argv)
	case "sysctl":
		if len(argv) == 3 && argv[1] == "-w" {
			key, value, ok := strings.Cut(argv[2], "=")
			if !ok {
				return ExecResult{ExitCode: 1, Stderr: "bad sysctl"}, nil
			}
			if h.sysctlFail[key] {
				return ExecResult{ExitCode: 1, Stderr: "sysctl failed"}, nil
			}
			path := "/proc/sys/" + strings.ReplaceAll(key, ".", "/")
			h.sysctl[path] = value
			return ExecResult{}, nil
		}
	}

	return ExecResult{ExitCode: 1, Stderr: "unexpected argv"}, nil
}

func (h *fakeHost) runUFW(argv []string) (ExecResult, error) {
	switch {
	case len(argv) == 2 && argv[1] == "--version":
		return ExecResult{Stdout: "ufw 0.36.2\n"}, nil
	case len(argv) == 2 && argv[1] == "status":
		if h.ufwOff {
			return ExecResult{Stdout: "Status: inactive\n"}, nil
		}
		return ExecResult{Stdout: "Status: active\n"}, nil
	case len(argv) == 3 && argv[1] == "status" && argv[2] == "numbered":
		return ExecResult{Stdout: h.renderUFW()}, nil
	case len(argv) == 2 && argv[1] == "disable":
		h.ufwOff = true
		return ExecResult{}, nil
	case len(argv) == 3 && argv[1] == "--force" && argv[2] == "enable":
		if !h.enableNoop {
			h.ufwOff = false
		}
		return ExecResult{}, nil
	case len(argv) == 3 && argv[1] == "show" && argv[2] == "added":
		if h.ufwAdded != "" {
			return ExecResult{Stdout: h.ufwAdded}, nil
		}
		return ExecResult{Stdout: h.renderUFWAdded()}, nil
	case len(argv) == 4 && argv[1] == "--force" && argv[2] == "delete":
		var number int
		fmt.Sscanf(argv[3], "%d", &number)
		if number < 1 || number > len(h.ufw) {
			return ExecResult{ExitCode: 1, Stderr: "bad rule number"}, nil
		}
		h.ufw = append(h.ufw[:number-1], h.ufw[number:]...)
		return ExecResult{}, nil
	}
	if len(argv) >= 2 && (argv[1] == "allow" || argv[1] == "deny") {
		return h.addUFW(argv[1], argv[2:])
	}
	return ExecResult{ExitCode: 1, Stderr: "unexpected ufw argv"}, nil
}

func (h *fakeHost) addUFW(action string, args []string) (ExecResult, error) {
	rule := fakeUFWRule{action: action}
	for i := 0; i < len(args); i += 2 {
		if i+1 >= len(args) {
			return ExecResult{ExitCode: 1, Stderr: "bad ufw argv"}, nil
		}
		switch args[i] {
		case "proto":
			rule.proto = args[i+1]
		case "from":
			rule.source = args[i+1]
		case "to":
			// "to any" continues with "port N"
		case "port":
			rule.port = args[i+1]
		case "comment":
			rule.comment = args[i+1]
		default:
			return ExecResult{ExitCode: 1, Stderr: "bad ufw token " + args[i]}, nil
		}
	}
	h.ufw = append(h.ufw, rule)
	return ExecResult{}, nil
}

func (h *fakeHost) renderUFWAdded() string {
	var b strings.Builder
	b.WriteString("Added user rules (see 'ufw status' for running firewall):\n")
	for _, rule := range h.ufw {
		proto := rule.proto
		port := rule.port
		source := rule.source
		switch {
		case source != "" && port != "":
			fmt.Fprintf(&b, "ufw %s proto %s from %s to any port %s\n", rule.action, proto, source, port)
		case source != "":
			fmt.Fprintf(&b, "ufw %s proto %s from %s\n", rule.action, proto, source)
		case port != "":
			fmt.Fprintf(&b, "ufw %s %s/%s\n", rule.action, port, proto)
		}
	}
	return b.String()
}

func (h *fakeHost) renderUFW() string {
	var b strings.Builder
	for i, rule := range h.ufw {
		proto := rule.proto
		if proto == "" {
			proto = "any"
		}
		port := rule.port
		if port == "" {
			port = "Anywhere"
		}
		source := rule.source
		if source == "" {
			source = "Anywhere"
		}
		fmt.Fprintf(&b, "[%2d] %s/%s %-6s IN %s # %s\n",
			i+1, port, proto, strings.ToUpper(rule.action), source, rule.comment)
	}
	return b.String()
}

func (h *fakeHost) runIPTables(argv []string) (ExecResult, error) {
	binary := argv[0]
	args := argv[1:]
	table := "filter"
	if len(args) >= 2 && args[0] == "-t" {
		table = args[1]
		args = args[2:]
	}
	if len(args) == 0 {
		return ExecResult{ExitCode: 1, Stderr: "bad argv"}, nil
	}
	key := binary + "|" + table
	switch args[0] {
	case "-S":
		chain := ""
		if len(args) > 1 {
			chain = args[1]
		}
		return ExecResult{Stdout: h.renderChain(key, chain)}, nil
	case "-I":
		if len(args) < 3 {
			return ExecResult{ExitCode: 1, Stderr: "bad -I"}, nil
		}
		if h.addFailAfter > 0 {
			h.addFailAfter--
			if h.addFailAfter == 0 {
				return ExecResult{ExitCode: 1, Stderr: "injected add failure"}, nil
			}
		}
		line := append([]string{"-A", args[1]}, args[3:]...)
		h.tables[key] = append([][]string{line}, h.tables[key]...)
		return ExecResult{}, nil
	case "-D":
		if len(args) < 2 {
			return ExecResult{ExitCode: 1, Stderr: "bad -D"}, nil
		}
		line := append([]string{"-A", args[1]}, args[2:]...)
		list := h.tables[key]
		for i, cur := range list {
			if sameTokens(cur, line) {
				h.tables[key] = append(list[:i], list[i+1:]...)
				return ExecResult{}, nil
			}
		}
		return ExecResult{ExitCode: 1, Stderr: "no matching rule"}, nil
	}
	return ExecResult{ExitCode: 1, Stderr: "unexpected argv"}, nil
}

func (h *fakeHost) renderChain(key, chain string) string {
	var out []string
	for _, line := range h.tables[key] {
		if chain == "" || (len(line) > 1 && line[1] == chain) {
			out = append(out, renderTokens(line))
		}
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n") + "\n"
}

func (h *fakeHost) renderSave(family string) string {
	var b strings.Builder
	b.WriteString("*filter\n")
	keys := make([]string, 0, len(h.tables))
	for key := range h.tables {
		if strings.HasPrefix(key, family) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		for _, line := range h.tables[key] {
			b.WriteString(renderTokens(line) + "\n")
		}
	}
	b.WriteString("COMMIT\n")
	return b.String()
}

func renderTokens(tokens []string) string {
	parts := make([]string, 0, len(tokens))
	for _, token := range tokens {
		if strings.ContainsAny(token, " \t") {
			parts = append(parts, `"`+token+`"`)
			continue
		}
		parts = append(parts, token)
	}
	return strings.Join(parts, " ")
}

func sameTokens(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
