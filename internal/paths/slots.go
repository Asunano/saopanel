package paths

// The layout as a table, so the command line can print it and a check can walk
// it. This is the same list docs/design/path-model.md describes: if the two ever
// disagree, this file is the one that runs.

import (
	"os"
	"os/user"
	"strconv"
	"syscall"
)

// Slot is one directory of the layout with the owner and mode it must have.
type Slot struct {
	// Name is the slot as the document names it ("state", "etc/agent").
	Name string
	Path string
	// Mode is the permission bits the installer sets, including the setuid,
	// setgid and sticky bits (Go keeps those in FileMode, above Perm()).
	Mode os.FileMode
	// Owner is the account that must own it. Empty means root.
	Owner string
}

// Drift is one slot that does not match the table.
type Drift struct {
	Path    string
	Problem string
}

// Slots returns the directories the installer creates, in a stable order.
func (l Layout) Slots() []Slot {
	return []Slot{
		{Name: "bin", Path: l.Bin(), Mode: 0o755},
		{Name: "etc", Path: l.Etc(), Mode: 0o755},
		// 1770 root:saopanel: the panel enters it for api.token (0640) and to
		// publish panel_ed25519.pub, and the sticky bit says that is all it may
		// do — no rename or unlink of the root-owned agent.yaml and token.
		// An agent-only node keeps the same mode; its group is root, so nothing
		// outside root gains by it (path-model §4, §9).
		{Name: "etc/agent", Path: l.AgentDir(), Mode: 0o1770 | os.ModeSticky},
		{Name: "etc/nginx", Path: l.join("etc", "nginx"), Mode: 0o755},
		{Name: "share/manifests", Path: l.Manifests(), Mode: 0o755},
		{Name: "units", Path: l.Units(), Mode: 0o755},
		{Name: "apps", Path: l.Apps(), Mode: 0o755},
		{Name: "data", Path: l.Data(), Mode: 0o755},
		{Name: "state", Path: l.State(), Mode: 0o750, Owner: ServiceUser},
		{Name: "state/certs", Path: l.Certs(), Mode: 0o700, Owner: ServiceUser},
		{Name: "state/secrets", Path: l.Secrets(), Mode: 0o700, Owner: ServiceUser},
		{Name: "state/site-conf", Path: l.SiteConf(), Mode: 0o750, Owner: ServiceUser},
		{Name: "state/site-trash", Path: l.SiteTrash(), Mode: 0o750, Owner: ServiceUser},
		{Name: "state/acme", Path: l.Acme(), Mode: 0o750, Owner: ServiceUser},
		{Name: "state/backups", Path: l.Backups(), Mode: 0o750, Owner: ServiceUser},
		{Name: "state/snapshots", Path: l.Snapshots(), Mode: 0o750, Owner: ServiceUser},
		{Name: "state/work", Path: l.Work(), Mode: 0o750, Owner: ServiceUser},
		{Name: "www", Path: l.WWW(), Mode: 0o755},
		{Name: "log", Path: l.Log(), Mode: 0o750, Owner: ServiceUser},
		{Name: "log/sites", Path: l.SiteLogs(), Mode: 0o750, Owner: ServiceUser},
		{Name: "log/apps", Path: l.join("log", "apps"), Mode: 0o750, Owner: ServiceUser},
	}
}

// Drift reports slots that are missing, carry the wrong mode, or belong to
// another account. It is what `saopanel paths --check` prints: the layout is
// data, so it can be verified instead of remembered.
func (l Layout) Drift() []Drift {
	var out []Drift
	for _, s := range l.Slots() {
		fi, err := os.Stat(s.Path)
		if err != nil {
			out = append(out, Drift{Path: s.Path, Problem: "missing"})
			continue
		}
		if !fi.IsDir() {
			out = append(out, Drift{Path: s.Path, Problem: "not a directory"})
			continue
		}
		// The special bits are part of the mode: a 0770 etc/agent without the
		// sticky bit is a different (weaker) tree than the documented 1770, and
		// Perm() alone would call them equal.
		if got := fi.Mode() & modeBits; got != s.Mode&modeBits {
			out = append(out, Drift{Path: s.Path, Problem: "mode " + modeString(fi.Mode()) + ", want " + modeString(s.Mode)})
		}
		if s.Owner == "" {
			continue
		}
		if name, ok := ownerName(fi); ok && name != s.Owner {
			out = append(out, Drift{Path: s.Path, Problem: "owned by " + name + ", want " + s.Owner})
		}
	}
	return out
}

// modeBits is what a mode comparison has to look at: the permission bits plus
// the three special bits, which FileMode keeps outside Perm().
const modeBits = os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky

// modeString renders a mode the way chmod spells it ("1770", "750", "2770"),
// with the leading special digit only when one of those bits is set.
func modeString(m os.FileMode) string {
	const digits = "01234567"
	lead := 0
	if m&os.ModeSetuid != 0 {
		lead |= 4
	}
	if m&os.ModeSetgid != 0 {
		lead |= 2
	}
	if m&os.ModeSticky != 0 {
		lead |= 1
	}
	s := string([]byte{
		digits[(m.Perm()>>6)&7], digits[(m.Perm()>>3)&7], digits[m.Perm()&7],
	})
	if lead != 0 {
		s = string(digits[lead]) + s
	}
	return s
}

// ownerName resolves the file's uid back to a name. A missing account is not a
// drift this check can report: it says nothing about the file.
func ownerName(fi os.FileInfo) (string, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", false
	}
	u, err := user.LookupId(strconv.FormatUint(uint64(st.Uid), 10))
	if err != nil {
		return "", false
	}
	return u.Username, true
}

// ServiceUser is the account the panel and its nginx run as. It appears here
// because the slot table states ownership, and ownership is part of the layout.
const ServiceUser = "saopanel"

// WebUser is the account site code runs as (PHP-FPM's runtime.user).
const WebUser = "www-php"
