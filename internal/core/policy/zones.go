package policy

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"saopanel/internal/paths"
)

// Zone is one of the three ownership rings (01 §7.3). Anything that does not
// fall into a known zone is denied — the allowlist is positive.
type Zone string

const (
	ZoneSystem    Zone = "system"
	ZoneManaged   Zone = "managed"
	ZoneWorkspace Zone = "workspace"
	// ZoneRoot is the administrator file manager's full-root capability. A
	// policy built with Options.FullRoot allows every absolute path under "/",
	// so the zone exists to name the answer rather than to narrow it.
	ZoneRoot    Zone = "root"
	ZoneUnknown Zone = "unknown"
)

// Mode is the access a caller wants or a rule grants.
type Mode uint8

const (
	ModeNone Mode = iota
	ModeRead
	ModeWrite
)

func (m Mode) String() string {
	switch m {
	case ModeRead:
		return "ro"
	case ModeWrite:
		return "rw"
	default:
		return "none"
	}
}

// ParseMode maps "ro"/"rw" to a Mode.
func ParseMode(s string) (Mode, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "ro", "read", "r":
		return ModeRead, nil
	case "rw", "write", "w":
		return ModeWrite, nil
	default:
		return ModeNone, fmt.Errorf("policy: invalid mode %q (want ro|rw)", s)
	}
}

// Grant is one allowlist entry (01 §7.3 data model).
type Grant struct {
	Path    string
	Mode    string // "ro" | "rw"
	Zone    string // "system" | "managed" | "workspace"
	Source  string // builtin | auto-enroll | profile | user | grant
	Ref     string
	Expires int64 // unix seconds; 0 = permanent
}

// rule is the compiled form of a Grant.
type rule struct {
	root       string
	zone       Zone
	mode       Mode
	dotBlocked bool
	source     string
	ref        string
	expires    int64
}

// defaults returns the built-in allowlist derived from the layout rooted at
// root: the panel root, which is the data directory the options carry. Order
// does not matter: rules are sorted by depth so the most specific root wins.
func defaults(root string) []rule {
	l := paths.Under(root)
	managed := []string{
		l.WWW(),
		l.SiteConf(),
		l.Acme(),
		l.Certs(),
		l.Snapshots(),
		// site-trash, not trash: the agent's default (internal/agentcore/site.go)
		// is the directory that actually exists, and an allowlist entry for a
		// directory nobody creates is a grant that only looks harmless.
		l.SiteTrash(),
		l.Backups(),
		l.Apps(),
		l.Data(),
		l.Log(),
		// AI chat attachments live under state/ai/attachments; the rest of
		// state/ai (master.key) must stay outside every managed root.
		l.AIAttachments(),
	}
	workspace := []string{"/data", "/srv", "/mnt", "/opt/projects", "/home"}
	system := []string{"/etc", "/usr", "/bin", "/sbin", "/boot", "/proc", "/sys", "/dev", "/root"}

	var rules []rule
	for _, r := range managed {
		rules = append(rules, rule{root: cleanRoot(r), zone: ZoneManaged, mode: ModeWrite, dotBlocked: true, source: "builtin"})
	}
	for _, r := range workspace {
		rules = append(rules, rule{root: cleanRoot(r), zone: ZoneWorkspace, mode: ModeRead, dotBlocked: true, source: "builtin"})
	}
	for _, r := range system {
		rules = append(rules, rule{root: cleanRoot(r), zone: ZoneSystem, mode: ModeRead, source: "builtin"})
	}
	sortRules(rules)
	return rules
}

// nonGrantableFloor is the system invariant of 01 §7.3: entries that no user
// grant can ever open. It is not a denylist for decisions — it is a floor.
//
// The panel database and the node token live under the layout root, so they are
// derived from it instead of being written down: a policy built for
// "-root /tmp/p1" has to protect /tmp/p1/state/saopanel.db, not the production
// tree. There is deliberately no Options.Root for that: in this model the data
// directory *is* the root, and a second field would be two spellings of the
// same value. The derived part is therefore computed once per policy
// (floorExactFor) and carried on the Policy, next to the rules it guards.
var floorTrees = []string{"/root/.ssh"}

// floorExactFor returns the exact part of the floor for one layout.
func floorExactFor(l paths.Layout) []string {
	return []string{
		"/etc/shadow",
		"/etc/gshadow",
		l.DB(),
		l.NodeToken(),
		"/proc/kcore",
		"/dev/mem",
	}
}

// isNonGrantable reports whether p hits the non-grantable floor. exact is the
// policy's own list, derived from its layout root.
func isNonGrantable(p string, exact []string) bool {
	for _, f := range exact {
		if p == f {
			return true
		}
	}
	for _, f := range floorTrees {
		if containsPath(f, p) {
			return true
		}
	}
	if containsPath("/etc/ssh", p) && strings.HasPrefix(filepath.Base(p), "ssh_host_") {
		return true
	}
	return false
}

// matchReadOnlyGroup implements the system-zone read group: writes never, reads
// only for these explicitly listed files (01 §7.3).
func matchReadOnlyGroup(p string) bool {
	switch p {
	case "/etc/os-release", "/proc/stat", "/proc/meminfo", "/proc/loadavg":
		return true
	}
	if containsPath("/proc/net", p) {
		return true
	}
	if containsPath(paths.NginxConfDir(), p) && strings.HasSuffix(p, ".conf") {
		return true
	}
	if containsPath(paths.UnitDir(), p) && strings.HasSuffix(p, ".service") {
		return true
	}
	return false
}

// containsPath reports whether p equals root or lies below it, comparing whole
// path components. String prefixes must never be used here: with prefix
// matching, "/homepage" would match "/home" and "/data2" would match "/data".
func containsPath(root, p string) bool {
	rc := splitPath(root)
	pc := splitPath(p)
	if len(pc) < len(rc) {
		return false
	}
	for i := range rc {
		if pc[i] != rc[i] {
			return false
		}
	}
	return true
}

// hasDotComponent reports whether any component below root starts with a dot.
// A grant on /home/u never covers /home/u/.ssh (01 §7.3 rule 1).
func hasDotComponent(root, p string) bool {
	rc := splitPath(root)
	pc := splitPath(p)
	if len(pc) <= len(rc) {
		return false
	}
	for _, comp := range pc[len(rc):] {
		if strings.HasPrefix(comp, ".") {
			return true
		}
	}
	return false
}

func splitPath(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

func cleanRoot(p string) string {
	c := filepath.Clean(p)
	if c == "." || c == "" {
		return "/"
	}
	return c
}

func sortRules(rules []rule) {
	sort.SliceStable(rules, func(i, j int) bool {
		return len(splitPath(rules[i].root)) > len(splitPath(rules[j].root))
	})
}

// readMountPoints parses /proc/self/mountinfo and returns mount points with
// octal escapes decoded. Used to detect bind mounts nested inside a zone: a
// bind mount looks like an ordinary directory to EvalSymlinks, so the zone
// check alone cannot see it.
func readMountPoints(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		out = append(out, unescapeMount(fields[4]))
	}
	return out, nil
}

// unescapeMount decodes the \040 style escapes used in mountinfo.
func unescapeMount(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
