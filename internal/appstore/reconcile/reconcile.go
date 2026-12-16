// Package reconcile rebuilds the installed-app ledger from what is actually on
// disk. It exists for one failure mode: an app installed before the agent wrote
// sp_appstore_installed rows (or after a row was lost) is running and serving,
// but GET /v1/apps answers an empty list, so the panel shows the app store as
// "not installed".
//
// What is scanned is deliberately narrow:
//
//   - The manifests in the packaged directory. A directory without a manifest
//     is not an app this node offers, so it cannot become a row.
//   - <apps>/<id>/current, whatever it is: an installer points it at
//     <version>-<build>, but a hand-migrated tree may have a real directory.
//     A missing link or one whose target is gone is not an installed app and is
//     left alone (the installer's current_dangling is the repair path for it).
//
// A row is only created when there is no row at all. An existing row in any
// non-not_installed state is the authority and is never overwritten: this pass
// repairs a missing ledger, it does not reinterpret an install in progress or
// override a state the lifecycle writer last observed. not_installed is the one
// state that is healed, because the row and the files contradict each other and
// the files are what can be executed. The heal is a Put, so a heal at the same
// application version keeps resource_version (a boot-time read is not a new
// version a client must observe); a different version is a real change and
// moves it exactly as any other Put does.
//
// The unit runner is an interface so a test never needs systemd, and so the
// production hook is the only place that knows the word "systemctl".
package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/core/appstorerepo"
)

// DefaultMessage is what a reconciled row says. It tells an operator the row
// was found on disk, not written by an install job.
const DefaultMessage = "reconciled from installed directory"

// installedDirRe splits "<version>-<build>" back into the two manifest fields.
// The build is the only part with a hyphen, so the last hyphen is the split.
var installedDirRe = regexp.MustCompile(`^([0-9]+\.[0-9]+(?:\.[0-9]+){0,2})-(sao-r[0-9]+)$`)

// Ledger is the write side of sp_appstore_installed this pass needs. Both
// methods are implemented by *appstorerepo.Repo; a test can wrap it to count
// writes without a second storage implementation.
type Ledger interface {
	List(ctx context.Context) ([]appstorerepo.Record, error)
	Put(ctx context.Context, rec appstorerepo.Record) (appstorerepo.Record, error)
}

// UnitRunner reports whether a systemd unit is active. The production value is
// systemctl is-active; tests use a fake so the pass runs on a machine without
// systemd.
type UnitRunner interface {
	UnitActive(ctx context.Context, unit string) (bool, error)
}

// Options wires one pass. ManifestDir and AppsRoot are the two directories the
// agent already uses for installs; Ledger and Units are required.
type Options struct {
	ManifestDir string
	AppsRoot    string
	Ledger      Ledger
	Units       UnitRunner
	// Logger gets one line per skipped/failed app. Nil means slog.Default().
	Logger *slog.Logger
	// Message overrides DefaultMessage; empty keeps it.
	Message string
}

// Result is what one pass did, for the startup log. Counts are per app.
type Result struct {
	// Scanned is the number of manifests read.
	Scanned int
	// Added is rows created from directories.
	Added int
	// Healed is not_installed rows rewritten to running/stopped.
	Healed int
	// Untouched is existing rows left exactly as they were.
	Untouched int
	// NoCurrent is manifests skipped for no usable current link and no row.
	NoCurrent int
	// Failed is apps the pass could not reconcile (a unit answer or write).
	Failed int
}

// Run reconciles every manifest that has an installed current directory. It
// returns a Result even when one app failed, plus a non-nil error naming the
// failure count. A caller must treat a partial pass as non-fatal: the rows it
// did write are valid, and the next start retries the rest.
func Run(ctx context.Context, o Options) (Result, error) {
	var res Result
	if o.Ledger == nil {
		return res, errors.New("reconcile: ledger is required")
	}
	if strings.TrimSpace(o.ManifestDir) == "" || strings.TrimSpace(o.AppsRoot) == "" {
		return res, errors.New("reconcile: manifest dir and apps root are required")
	}
	log := o.Logger
	if log == nil {
		log = slog.Default()
	}
	message := strings.TrimSpace(o.Message)
	if message == "" {
		message = DefaultMessage
	}
	manifests, err := manifest.LoadDir(o.ManifestDir)
	if err != nil {
		return res, fmt.Errorf("reconcile: read manifests: %w", err)
	}
	res.Scanned = len(manifests)
	rows, err := readRows(ctx, o.Ledger)
	if err != nil {
		return res, err
	}
	var firstErr error
	for _, m := range manifests {
		added, healed, err := reconcileApp(ctx, o, m, rows, log, message)
		switch {
		case err != nil:
			res.Failed++
			if firstErr == nil {
				firstErr = err
			}
			log.Warn("appstore reconcile: app skipped", "app", m.ID, "err", err)
			continue
		case healed:
			res.Healed++
		case added:
			res.Added++
		case rowsHas(rows, m.ID):
			res.Untouched++
		default:
			res.NoCurrent++
		}
	}
	if firstErr != nil {
		return res, fmt.Errorf("reconcile: %d app(s) failed; first: %w", res.Failed, firstErr)
	}
	return res, nil
}

// readRows keeps the existing ledger in one map. The set is small (one row per
// installed app), and reading it once means the decision "is there a row?" and
// the write cannot see two different snapshots.
func readRows(ctx context.Context, ledger Ledger) (map[string]appstorerepo.Record, error) {
	list, err := ledger.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("reconcile: list installed apps: %w", err)
	}
	out := make(map[string]appstorerepo.Record, len(list))
	for _, rec := range list {
		out[rec.ID] = rec
	}
	return out, nil
}

// reconcileApp handles one manifest. The returned booleans say what happened;
// an error means no row was written.
func reconcileApp(ctx context.Context, o Options, m manifest.Manifest,
	rows map[string]appstorerepo.Record, log *slog.Logger, message string,
) (added, healed bool, err error) {
	current, ok := resolveCurrent(filepath.Join(o.AppsRoot, m.ID, "current"))
	if !ok {
		return false, false, nil
	}
	if rec, exists := rows[m.ID]; exists && rec.State != appstorerepo.NotInstalled {
		return false, false, nil
	}
	state, err := installedState(ctx, o.Units, firstUnit(m))
	if err != nil {
		return false, false, err
	}
	version, build := installedVersion(current, m)
	rec := appstorerepo.Record{
		ID:           m.ID,
		Version:      version,
		Build:        build,
		VersionDir:   current,
		State:        state,
		Unit:         firstUnit(m),
		Capabilities: append([]string(nil), m.Capabilities...),
		Message:      message,
	}
	if _, err := o.Ledger.Put(ctx, rec); err != nil {
		return false, false, err
	}
	// The row was not_installed before this write, or absent entirely.
	_, healed = rows[m.ID]
	log.Info("appstore reconcile: installed app recorded",
		"app", m.ID, "version", version, "build", build,
		"state", string(state), "healed", healed)
	return !healed, healed, nil
}

// resolveCurrent follows current and reports the absolute version tree. A
// missing path, a dangling symlink, a regular file or an unreadable target is
// not an installed app: the caller skips it without touching the ledger.
func resolveCurrent(link string) (string, bool) {
	info, err := os.Stat(link) // follows the symlink
	if err != nil || !info.IsDir() {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(link)
	if err != nil {
		return "", false
	}
	abs, err := filepath.Abs(resolved)
	if err != nil {
		return "", false
	}
	return abs, true
}

// installedVersion prefers the version directory's own name over the manifest.
// The manifest describes what could be installed now; current describes what
// is installed, and after an interrupted upgrade those are two different
// versions. A current that is a plain directory ("current") has no version in
// its name, so the manifest is the only answer left.
func installedVersion(dir string, m manifest.Manifest) (version, build string) {
	match := installedDirRe.FindStringSubmatch(filepath.Base(dir))
	if match == nil {
		return m.Version, m.Build
	}
	return match[1], match[2]
}

// firstUnit is the unit the installer would have written: the manifest's first
// service, its historical default for a service app, and empty for an app that
// has no process of its own (files and docker).
func firstUnit(m manifest.Manifest) string {
	if len(m.Services) > 0 && strings.TrimSpace(m.Services[0].Unit) != "" {
		return strings.TrimSpace(m.Services[0].Unit)
	}
	if m.IsFiles() || m.IsDocker() {
		return ""
	}
	return "saopanel-" + m.ID
}

// installedState asks the unit runner. An app with no unit (files/docker) is
// installed but not running as a service, which is what stopped means here. A
// runner error skips the app rather than recording a state the runner could not
// establish.
func installedState(ctx context.Context, units UnitRunner, unit string) (appstorerepo.State, error) {
	if unit == "" {
		return appstorerepo.Stopped, nil
	}
	if units == nil {
		return "", errors.New("reconcile: unit runner is required for a service app")
	}
	active, err := units.UnitActive(ctx, unit)
	if err != nil {
		return "", fmt.Errorf("unit %s: %w", unit, err)
	}
	if active {
		return appstorerepo.Running, nil
	}
	return appstorerepo.Stopped, nil
}

// rowsHas is the existence check used for the result counter. The value is not
// needed; map lookup with ok is.
func rowsHas(rows map[string]appstorerepo.Record, id string) bool {
	_, ok := rows[id]
	return ok
}
