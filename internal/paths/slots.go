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
	// Mode is the permission bits the installer sets.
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
		{Name: "etc/agent", Path: l.AgentDir(), Mode: 0o700},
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
		if got := fi.Mode().Perm(); got != s.Mode.Perm() {
			out = append(out, Drift{Path: s.Path, Problem: "mode " + modeString(got) + ", want " + modeString(s.Mode)})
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

func modeString(m os.FileMode) string {
	const digits = "01234567"
	return string([]byte{
		digits[(m>>6)&7], digits[(m>>3)&7], digits[m&7],
	})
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
