package appinstall

// The unit file this panel owns. One unit per app, named saopanel-<id>.service:
// a unit called nginx.service would collide with a distro install and leave the
// operator with two things fighting over port 80 (06 §5.7).

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/appstore/manifest"
)

// unitName is the panel-owned unit for an app.
func unitName(m manifest.Manifest) string {
	if len(m.Services) > 0 && m.Services[0].Unit != "" {
		return m.Services[0].Unit
	}
	return "saopanel-" + m.ID
}

// ports is the first service's port list.
func ports(m manifest.Manifest) []int {
	if len(m.Services) == 0 {
		return nil
	}
	return m.Services[0].Ports
}

// userFor is the account the app's unit and everything it starts run as.
//
// Most apps keep the panel's service account. An app that executes other
// people's code names its own account in the manifest, because a process that
// can read the panel's data directory can read its database, its AI master key
// and the node token. The installer never creates the account: an app may only
// name one that the deployment already provides.
func (i *Installer) userFor(app manifest.Manifest) string {
	if u := strings.TrimSpace(app.Runtime.User); u != "" {
		return u
	}
	return i.serviceUser
}

// groupFor is the group the app's unit runs as. A database server names a
// shared group (runtime.group) so the panel can reach its socket and data
// directory; every other app keeps its runtime user's own group.
func (i *Installer) groupFor(app manifest.Manifest) string {
	if g := strings.TrimSpace(app.Runtime.Group); g != "" {
		return g
	}
	return i.userFor(app)
}

// unitBody renders a minimal, hardened unit from the manifest's runtime block.
// ExecStart points at the current symlink, so an upgrade switches the binary
// without rewriting the unit.
//
// Type=simple and no PIDFile: the app has to run in the foreground. The old
// Type=forking + PIDFile pairing had two literals — one in this template, one
// in the config — that must agree; they did not, and the unit hung for 90s on
// "Can't open PID file" on a real machine.
func (i *Installer) unitBody(m manifest.Manifest) (string, error) {
	if err := m.Runtime.ValidateForInstall(); err != nil {
		return "", err
	}
	prefix := i.Current(m.ID)
	if !filepath.IsAbs(prefix) {
		return "", fmt.Errorf("app prefix %q is not absolute", prefix)
	}
	executable := filepath.Join(prefix, m.Runtime.Executable)
	start := commandLine(executable, m.Runtime.Args, prefix)
	pre := commandLine(executable, m.Runtime.TestArgs, prefix)
	caps := m.Runtime.SystemdCapabilities()
	var b strings.Builder
	b.WriteString("[Unit]\n")
	b.WriteString("Description=saopanel managed " + m.Name + " " + m.Version + "-" + m.Build + "\n")
	b.WriteString("Documentation=https://github.com/saopanel\n")
	b.WriteString("After=network-online.target\n")
	b.WriteString("Wants=network-online.target\n\n")
	b.WriteString("[Service]\n")
	b.WriteString("Type=simple\n")
	b.WriteString("User=" + i.userFor(m) + "\n")
	b.WriteString("Group=" + i.groupFor(m) + "\n")
	if len(caps) > 0 {
		b.WriteString("AmbientCapabilities=" + strings.Join(caps, " ") + "\n")
		b.WriteString("CapabilityBoundingSet=" + strings.Join(caps, " ") + "\n")
	}
	if m.Runtime.RuntimeDirectory != "" {
		b.WriteString("RuntimeDirectory=" + m.Runtime.RuntimeDirectory + "\n")
		if m.Runtime.Group != "" {
			// The panel is a member of the group, not the owner: 0770 on the
			// directory is what lets it dial the socket without running as the
			// database account.
			b.WriteString("RuntimeDirectoryMode=0770\n")
		}
	}
	b.WriteString("WorkingDirectory=" + prefix + "\n")
	if len(m.Runtime.TestArgs) > 0 {
		b.WriteString("ExecStartPre=" + pre + "\n")
	}
	b.WriteString("ExecStart=" + start + "\n")
	if m.Runtime.ReloadSignal != "" {
		b.WriteString("ExecReload=/bin/kill -" + m.Runtime.ReloadSignal + " $MAINPID\n")
	}
	b.WriteString("Restart=on-failure\nRestartSec=2\n")
	b.WriteString("LimitNOFILE=8192\n")
	b.WriteString("PrivateTmp=true\n")
	b.WriteString("NoNewPrivileges=true\n\n")
	b.WriteString("[Install]\nWantedBy=multi-user.target\n")
	return b.String(), nil
}

func commandLine(executable string, args []string, prefix string) string {
	parts := []string{executable}
	for _, arg := range expandRuntimeArgs(args, prefix) {
		parts = append(parts, systemdArg(arg))
	}
	return strings.Join(parts, " ")
}

func expandRuntimeArgs(args []string, prefix string) []string {
	out := make([]string, 0, len(args))
	for _, arg := range args {
		out = append(out, strings.ReplaceAll(arg, "{prefix}", prefix))
	}
	return out
}

// systemdArg quotes one Exec argument. Manifest args are root-owned data, but
// systemd still parses spaces and quotes, so a path with a space must not split
// into two arguments. % is escaped because systemd would otherwise expand it as
// a specifier.
func systemdArg(arg string) string {
	arg = strings.ReplaceAll(arg, "%", "%%")
	if arg != "" && !strings.ContainsAny(arg, " \t\"'\\") {
		return arg
	}
	arg = strings.ReplaceAll(arg, "\\", "\\\\")
	arg = strings.ReplaceAll(arg, "\"", "\\\"")
	return "\"" + arg + "\""
}

// writeUnit writes the unit atomically and asks systemd to reload.
//
// The panel runs under ProtectSystem=strict, which makes /etc read-only even
// for root; that is why the shipped unit lists /etc/systemd/system in
// ReadWritePaths. Without that grant this write fails with EROFS on a real
// machine, no matter which user the panel runs as.
func (i *Installer) writeUnit(m manifest.Manifest) error {
	// The unit name comes from the manifest, and the manifest is root-owned — but
	// the prefix is enforced here as well, because this is the function that can
	// overwrite a unit: refusing anything but saopanel-* means a bad manifest can
	// never replace nginx.service, ssh.service or the panel's own unit.
	if err := validUnitName(unitName(m)); err != nil {
		return err
	}
	path := i.UnitPath(unitName(m))
	tmp := path + ".tmp"
	body, err := i.unitBody(m)
	if err != nil {
		return coded(CodeManifest, "unit: "+err.Error(), nil)
	}
	if err := os.WriteFile(tmp, []byte(body), 0o644); err != nil {
		return coded(CodeUnit, "write unit", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return coded(CodeUnit, "install unit", err)
	}
	if _, err := i.env.Systemctl(context.Background(), "daemon-reload"); err != nil {
		return coded(CodeUnit, "daemon-reload", err)
	}
	return nil
}

// startUnit enables and starts the unit, then reports why if it did not come up.
func (i *Installer) startUnit(ctx context.Context, unit string) error {
	// A failed attempt leaves the unit in "failed" state, and systemd refuses to
	// start it again until the state is cleared: without this a retry after a
	// bad config test would report "Unit is in failed state" forever.
	//
	// Not fatal on its own: systemd 259 answers "Unit ... not loaded" for a unit
	// that has never run, which is exactly the state of a first install. Turning
	// that into unit_failed would fail every first install on newer systemd.
	if out, err := i.env.Systemctl(ctx, "reset-failed", unit); err != nil {
		if !isNotLoaded(out) && !isNotLoaded(err.Error()) {
			return coded(CodeUnit, "systemctl reset-failed "+unit, err)
		}
		i.log.Debug("reset-failed on a unit that never ran", "unit", unit)
	}
	if _, err := i.env.Systemctl(ctx, "enable", "--now", unit); err != nil {
		return coded(CodeUnit, "systemctl enable --now "+unit, err)
	}
	out, err := i.env.Systemctl(ctx, "is-active", unit)
	if err != nil || strings.TrimSpace(out) != "active" {
		return coded(CodeUnit, fmt.Sprintf("unit %s is %q", unit, strings.TrimSpace(out)), err)
	}
	return nil
}

// validUnitName rejects anything the panel would not own. Only saopanel-* is
// allowed: a distro unit or the panel's own unit must never be reachable through
// an app manifest.
func validUnitName(unit string) error {
	if !strings.HasPrefix(unit, "saopanel-") {
		return coded(CodeUnit, "unit "+unit+" is not a saopanel unit", nil)
	}
	rest := strings.TrimPrefix(unit, "saopanel-")
	if rest == "" || strings.ContainsAny(rest, "/\\. ") {
		return coded(CodeUnit, "unit "+unit+" is not a plain saopanel unit name", nil)
	}
	return nil
}

// isNotLoaded matches the two spellings systemd uses for "there is no failed
// state to clear": the unit was never loaded, or it does not exist yet.
func isNotLoaded(s string) bool {
	return strings.Contains(s, "not loaded") || strings.Contains(s, "does not exist") ||
		strings.Contains(s, "No such file or directory")
}
