package firewallrules

// Fake firewalld and nftables models for the write tests. They speak only the
// argv this package builds and never run a process.

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

type fakeFirewalld struct {
	running     bool
	version     string
	policies    map[string]*fakePolicy
	failReload  bool
	failCheck   bool
	failAddRich bool
}

type fakePolicy struct {
	target      string
	priority    string
	ingress     []string
	egress      []string
	description string
	rich        []string
}

func newFakeFirewalld() *fakeFirewalld {
	return &fakeFirewalld{running: true, version: "2.1.0", policies: map[string]*fakePolicy{}}
}

func (h *fakeHost) runFirewalld(argv []string) (ExecResult, error) {
	f := h.firewalld
	args := argv[1:]
	if len(args) == 1 {
		switch args[0] {
		case "--version":
			return ExecResult{Stdout: f.version + "\n"}, nil
		case "--state":
			if f.running {
				return ExecResult{Stdout: "running\n"}, nil
			}
			return ExecResult{ExitCode: 252, Stdout: "not running\n"}, nil
		case "--reload":
			if f.failReload {
				return ExecResult{ExitCode: 1, Stderr: "reload failed"}, nil
			}
			return ExecResult{}, nil
		case "--check-config":
			if f.failCheck {
				return ExecResult{ExitCode: 1, Stderr: "check failed"}, nil
			}
			return ExecResult{}, nil
		}
		if strings.HasPrefix(args[0], "--info-policy=") {
			return f.infoPolicy(strings.TrimPrefix(args[0], "--info-policy="))
		}
	}
	if len(args) >= 2 && args[0] == "--permanent" {
		return f.permanent(args[1:])
	}
	return f.policyRead(args)
}

func (f *fakeFirewalld) policyRead(args []string) (ExecResult, error) {
	if len(args) == 2 && args[1] == "--list-rich-rules" {
		policy := f.policies[policyName(args[0])]
		if policy == nil {
			return ExecResult{ExitCode: 1, Stderr: "no policy"}, nil
		}
		return ExecResult{Stdout: strings.Join(policy.rich, "\n") + "\n"}, nil
	}
	return ExecResult{ExitCode: 1, Stderr: "unexpected firewall-cmd argv"}, nil
}

func (f *fakeFirewalld) permanent(args []string) (ExecResult, error) {
	switch {
	case len(args) == 1 && args[0] == "--list-all-policies":
		return ExecResult{Stdout: f.renderPolicies()}, nil
	case len(args) == 1 && strings.HasPrefix(args[0], "--new-policy="):
		name := strings.TrimPrefix(args[0], "--new-policy=")
		if f.policies[name] != nil {
			return ExecResult{ExitCode: 1, Stderr: "policy exists"}, nil
		}
		f.policies[name] = &fakePolicy{}
		return ExecResult{}, nil
	case len(args) == 1 && strings.HasPrefix(args[0], "--delete-policy="):
		name := strings.TrimPrefix(args[0], "--delete-policy=")
		if f.policies[name] == nil {
			return ExecResult{ExitCode: 1, Stderr: "no policy"}, nil
		}
		delete(f.policies, name)
		return ExecResult{}, nil
	}
	return f.policyOption(args)
}

func (f *fakeFirewalld) policyOption(args []string) (ExecResult, error) {
	if len(args) != 2 || !strings.HasPrefix(args[0], "--policy=") {
		return ExecResult{ExitCode: 1, Stderr: "unexpected firewall-cmd argv"}, nil
	}
	name := strings.TrimPrefix(args[0], "--policy=")
	policy := f.policies[name]
	if policy == nil {
		return ExecResult{ExitCode: 1, Stderr: "no policy"}, nil
	}
	return f.applyPolicyOption(policy, args[1])
}

func (f *fakeFirewalld) applyPolicyOption(policy *fakePolicy, option string) (ExecResult, error) {
	switch {
	case option == "--list-rich-rules":
		return ExecResult{Stdout: strings.Join(policy.rich, "\n") + "\n"}, nil
	case option == "--set-target=CONTINUE":
		policy.target = "CONTINUE"
	case option == "--set-priority=-1":
		policy.priority = "-1"
	case strings.HasPrefix(option, "--add-ingress-zone="):
		policy.ingress = append(policy.ingress, strings.TrimPrefix(option, "--add-ingress-zone="))
	case strings.HasPrefix(option, "--add-egress-zone="):
		policy.egress = append(policy.egress, strings.TrimPrefix(option, "--add-egress-zone="))
	case strings.HasPrefix(option, "--set-description="):
		policy.description = strings.TrimPrefix(option, "--set-description=")
	case strings.HasPrefix(option, "--add-rich-rule="):
		if f.failAddRich {
			return ExecResult{ExitCode: 1, Stderr: "rich rule rejected"}, nil
		}
		policy.rich = append(policy.rich, strings.TrimPrefix(option, "--add-rich-rule="))
	case strings.HasPrefix(option, "--remove-rich-rule="):
		rule := strings.TrimPrefix(option, "--remove-rich-rule=")
		if !removeString(&policy.rich, rule) {
			return ExecResult{ExitCode: 1, Stderr: "rule not found"}, nil
		}
	default:
		return ExecResult{ExitCode: 1, Stderr: "unexpected firewall-cmd option"}, nil
	}
	return ExecResult{}, nil
}

func (f *fakeFirewalld) infoPolicy(name string) (ExecResult, error) {
	policy := f.policies[name]
	if policy == nil {
		return ExecResult{ExitCode: 1, Stderr: "no policy"}, nil
	}
	return ExecResult{Stdout: name + " (active)\n  target: " + policy.target +
		"\n  priority: " + policy.priority + "\n  rich rules:\n" +
		strings.Join(policy.rich, "\n") + "\n"}, nil
}

func (f *fakeFirewalld) renderPolicies() string {
	names := make([]string, 0, len(f.policies))
	for name := range f.policies {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, name := range names {
		policy := f.policies[name]
		fmt.Fprintf(&b, "%s (active)\n", name)
		fmt.Fprintf(&b, "  target: %s\n", policy.target)
		fmt.Fprintf(&b, "  priority: %s\n", policy.priority)
		fmt.Fprintf(&b, "  ingress-zones: %s\n", strings.Join(policy.ingress, " "))
		fmt.Fprintf(&b, "  egress-zones: %s\n", strings.Join(policy.egress, " "))
		if policy.description != "" {
			fmt.Fprintf(&b, "  description: %s\n", policy.description)
		}
		b.WriteString("  rich rules:\n")
		for _, rule := range policy.rich {
			fmt.Fprintf(&b, "    %s\n", rule)
		}
	}
	return b.String()
}

func policyName(arg string) string { return strings.TrimPrefix(arg, "--policy=") }

type fakeNft struct {
	table        bool
	chains       map[string]bool
	rules        []fakeNftRule
	next         int
	failAddAfter int
	failDelete   bool
	persistFail  bool
}

type fakeNftRule struct {
	chain   string
	handle  int
	comment string
	tokens  []string
}

func newFakeNft() *fakeNft {
	return &fakeNft{chains: map[string]bool{}, next: 1}
}

func (h *fakeHost) runNFT(argv []string) (ExecResult, error) {
	n := h.nft
	args := argv[1:]
	switch {
	case len(args) == 1 && args[0] == "--version":
		return ExecResult{Stdout: "nftables v1.0.9\n"}, nil
	case len(args) == 5 && args[0] == "-j":
		if !n.table {
			return ExecResult{ExitCode: 1, Stderr: "No such file or directory"}, nil
		}
		out, _ := json.Marshal(n.json())
		return ExecResult{Stdout: string(out)}, nil
	case len(args) == 4 && args[0] == "list":
		if !n.table {
			return ExecResult{ExitCode: 1, Stderr: "No such file or directory"}, nil
		}
		return ExecResult{Stdout: n.text()}, nil
	case len(args) == 4 && args[0] == "add" && args[1] == "table":
		n.table = true
		return ExecResult{}, nil
	case len(args) == 6 && args[0] == "add" && args[1] == "chain":
		n.chains[args[4]] = true
		return ExecResult{}, nil
	case len(args) >= 8 && (args[0] == "add" || args[0] == "insert") && args[1] == "rule":
		return n.addRule(args[4], args[5:]), nil
	case len(args) == 7 && args[0] == "delete" && args[1] == "rule":
		return n.deleteRule(args[4], args[6])
	}
	return ExecResult{ExitCode: 1, Stderr: "unexpected nft argv"}, nil
}

func (n *fakeNft) addRule(chain string, tokens []string) ExecResult {
	if n.failAddAfter > 0 {
		n.failAddAfter--
		if n.failAddAfter == 0 {
			return ExecResult{ExitCode: 1, Stderr: "injected nft add failure"}
		}
	}
	comment, spec := "", tokens
	for i := 0; i+1 < len(tokens); i++ {
		if tokens[i] == "comment" {
			comment = strings.Trim(tokens[i+1], `"`)
			spec = append(append([]string{}, tokens[:i]...), tokens[i+2:]...)
			break
		}
	}
	n.rules = append(n.rules, fakeNftRule{chain: chain, handle: n.next,
		comment: comment, tokens: spec})
	n.next++
	return ExecResult{}
}

func (n *fakeNft) deleteRule(chain, rawHandle string) (ExecResult, error) {
	if n.failDelete {
		return ExecResult{ExitCode: 1, Stderr: "delete failed"}, nil
	}
	handle, err := strconv.Atoi(rawHandle)
	if err != nil {
		return ExecResult{ExitCode: 1, Stderr: "bad handle"}, nil
	}
	for i, rule := range n.rules {
		if rule.chain == chain && rule.handle == handle {
			n.rules = append(n.rules[:i], n.rules[i+1:]...)
			return ExecResult{}, nil
		}
	}
	return ExecResult{ExitCode: 1, Stderr: "no such rule"}, nil
}

func (n *fakeNft) json() map[string]any {
	entries := []any{}
	if n.table {
		entries = append(entries, map[string]any{"table": map[string]any{
			"family": "inet", "name": "saopanel", "handle": 1}})
	}
	chains := make([]string, 0, len(n.chains))
	for name := range n.chains {
		chains = append(chains, name)
	}
	sort.Strings(chains)
	for _, name := range chains {
		entries = append(entries, map[string]any{"chain": map[string]any{
			"family": "inet", "table": "saopanel", "name": name}})
	}
	for _, rule := range n.rules {
		entries = append(entries, map[string]any{"rule": map[string]any{
			"family": "inet", "table": "saopanel", "chain": rule.chain,
			"handle": rule.handle, "comment": rule.comment,
			"expr": []any{}}})
	}
	return map[string]any{"nftables": entries}
}

func (n *fakeNft) text() string {
	var b strings.Builder
	b.WriteString("table inet saopanel {\n")
	chains := make([]string, 0, len(n.chains))
	for name := range n.chains {
		chains = append(chains, name)
	}
	sort.Strings(chains)
	for _, name := range chains {
		fmt.Fprintf(&b, "\tchain %s {\n", name)
		for _, rule := range n.rules {
			if rule.chain == name {
				fmt.Fprintf(&b, "\t\t%s comment \"%s\"\n",
					strings.Join(rule.tokens, " "), rule.comment)
			}
		}
		b.WriteString("\t}\n")
	}
	b.WriteString("}\n")
	return b.String()
}

func (h *fakeHost) WriteNFTPersistence(data []byte) (string, error) {
	if h.nft.persistFail {
		return "", fmt.Errorf("nft persist failed")
	}
	h.writes["nft"] = string(data)
	return NFTPersistencePath, nil
}

func removeString(list *[]string, want string) bool {
	for i, item := range *list {
		if item == want {
			*list = append((*list)[:i], (*list)[i+1:]...)
			return true
		}
	}
	return false
}
