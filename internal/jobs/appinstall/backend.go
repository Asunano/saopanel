package appinstall

// How an app's process is registered and started.
//
// A host has systemd, and the unit is the right answer there: boot start,
// restart with backoff, journald, capabilities. A container has neither systemd
// nor the privileges to borrow it, so the agent supervises the child itself.
// Both backends read the same manifest — executable, args, test_args,
// reload_signal, user — which is why the app packages did not change.

import (
	"context"
	"fmt"
	"os"
	"strings"

	"saopanel/internal/appstore/manifest"
)

// Backend names, as accepted by Options.ServiceBackend and --service-backend.
const (
	BackendAuto    = "auto"
	BackendSystemd = "systemd"
	BackendDirect  = "direct"
)

type serviceBackend interface {
	Kind() string
	// Register prepares the host for this app: a unit file, or nothing at all.
	Register(ctx context.Context, app manifest.Manifest) error
	// Unregister removes what Register wrote. It never deletes app data, and it
	// is only for an abandoned install: a real uninstall removes the paths the
	// manifest lists and then calls Settle.
	Unregister(ctx context.Context, app manifest.Manifest) error
	// Settle is the hook after an uninstall removed the plan's paths: systemd
	// needs a reload, the direct backend has nothing to do.
	Settle(ctx context.Context, app manifest.Manifest) error
	Start(ctx context.Context, app manifest.Manifest) error
	Stop(ctx context.Context, app manifest.Manifest) error
	Reload(ctx context.Context, app manifest.Manifest) error
	Running(ctx context.Context, app manifest.Manifest) (bool, error)
}

// systemdPresent is a variable so a test can answer without the host's /run.
var systemdPresent = func() bool {
	_, err := os.Stat("/run/systemd/system")
	return err == nil
}

// DefaultBackendKind reports what "auto" resolves to on this machine. The agent
// logs it at startup: an operator looking at a container should be able to see
// that its apps are run directly, not by a service manager that is not there.
func DefaultBackendKind() string {
	if systemdPresent() {
		return BackendSystemd
	}
	return BackendDirect
}

// resolveBackend picks the service backend. "auto" is the deployment's own
// answer: systemd when the machine runs it, the direct supervisor when it does
// not (a container, a non-systemd distribution).
func resolveBackend(kind string, i *Installer) (serviceBackend, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", BackendAuto:
		if systemdPresent() {
			return systemdBackend{i: i}, nil
		}
		return directBackend{i: i}, nil
	case BackendSystemd:
		return systemdBackend{i: i}, nil
	case BackendDirect:
		return directBackend{i: i}, nil
	default:
		return nil, fmt.Errorf("service backend %q: want auto, systemd or direct", kind)
	}
}

// systemdBackend is the historical path: a unit per app, systemctl for the
// lifecycle.
type systemdBackend struct{ i *Installer }

func (s systemdBackend) Kind() string { return BackendSystemd }

func (s systemdBackend) Register(ctx context.Context, app manifest.Manifest) error {
	return s.i.writeUnit(app)
}

func (s systemdBackend) Unregister(ctx context.Context, app manifest.Manifest) error {
	unit := unitName(app)
	if err := os.Remove(s.i.UnitPath(unit)); err != nil && !os.IsNotExist(err) {
		return err
	}
	_, _ = s.i.env.Systemctl(ctx, "reset-failed", unit)
	_, _ = s.i.env.Systemctl(ctx, "daemon-reload")
	return nil
}

func (s systemdBackend) Settle(ctx context.Context, app manifest.Manifest) error {
	unit := unitName(app)
	_, _ = s.i.env.Systemctl(ctx, "reset-failed", unit)
	_, _ = s.i.env.Systemctl(ctx, "daemon-reload")
	return nil
}

func (s systemdBackend) Start(ctx context.Context, app manifest.Manifest) error {
	return s.i.startUnit(ctx, unitName(app))
}

func (s systemdBackend) Stop(ctx context.Context, app manifest.Manifest) error {
	_, err := s.i.env.Systemctl(ctx, "stop", unitName(app))
	return err
}

func (s systemdBackend) Reload(ctx context.Context, app manifest.Manifest) error {
	_, err := s.i.env.Systemctl(ctx, "reload", unitName(app))
	return err
}

func (s systemdBackend) Running(ctx context.Context, app manifest.Manifest) (bool, error) {
	out, err := s.i.env.Systemctl(ctx, "is-active", unitName(app))
	state := strings.TrimSpace(out)
	if err != nil && state == "" {
		return false, err
	}
	return state == "active", nil
}
