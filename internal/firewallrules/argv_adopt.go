package firewallrules

// The adoption allowlist. It is separate from AllowedArgv because taking over
// an unmarked rule needs one shape the normal writer never builds: a delete or
// re-insert of an exact -S spec with no marker comment. It is still closed.

import "strings"

// AdoptArgv is the second, narrower allowlist used only to take over a rule
// that is already on the host without a marker: delete it by the exact tokens
// -S returned, or re-insert it on rollback. It accepts only filter INPUT and
// OUTPUT, never nat, FORWARD, a comment (a marker is what adoption removes), a
// jump other than ACCEPT/DROP or any token the writer does not build.
func AdoptArgv(argv []string) bool {
	if len(argv) < 7 {
		return false
	}
	if argv[0] != "iptables" && argv[0] != "ip6tables" {
		return false
	}
	args := argv[1:]
	switch args[0] {
	case "-D":
		if len(args) < 4 || !adoptChain(args[1]) {
			return false
		}
		return adoptSpecOK(args[2:])
	case "-I":
		if len(args) < 5 || !adoptChain(args[1]) || args[2] != "1" {
			return false
		}
		return adoptSpecOK(args[3:])
	}
	return false
}

func adoptChain(chain string) bool { return chain == "INPUT" || chain == "OUTPUT" }

func adoptSpecOK(spec []string) bool {
	jumpSeen := false
	for i := 0; i < len(spec); {
		if i+1 >= len(spec) {
			return false
		}
		value := spec[i+1]
		switch spec[i] {
		case "-p", "-m":
			if !ufwProtocol(value) || value == "comment" {
				return false
			}
		case "-s", "-d":
			if !addressToken(value) {
				return false
			}
		case "--dport", "--sport":
			if !portToken(value) {
				return false
			}
		case "--icmp-type":
			if value == "" || strings.ContainsAny(value, `/\ `) {
				return false
			}
		case "-j":
			if value != "ACCEPT" && value != "DROP" {
				return false
			}
			jumpSeen = true
		default:
			return false
		}
		i += 2
	}
	return jumpSeen
}
