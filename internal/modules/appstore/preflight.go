package appstore

// Preflight: what an app needs before it can be installed.
//
// phpMyAdmin without a PHP runtime and a database is a page that cannot log in.
// The store refuses that install and names what is missing, instead of unpacking
// bytes that nothing will serve. A requirement is satisfied by an installed app
// that provides the capability; takeover of a host service comes later, because
// it needs an agent probe this module does not have.

import (
	"context"
	"sort"
	"strings"

	"saopanel/internal/appstore/state"
	"saopanel/internal/jobs/appinstall"

	"saopanel/internal/appstore/manifest"
)

// CodeEnvironmentMissing is the refusal an unsatisfied requirement produces.
const CodeEnvironmentMissing = "environment_missing"

// requires checks the app's requirements against what is installed and returns
// the ones nothing provides, in the order the manifest lists them.
func (m *Module) missingRequires(ctx context.Context, mf manifest.Manifest) ([]string, error) {
	if len(mf.Requires) == 0 {
		return nil, nil
	}
	records, err := m.deps.State.List(ctx)
	if err != nil {
		return nil, err
	}
	var installed []string
	for _, r := range records {
		if r.State != state.Running && r.State != state.Stopped {
			continue
		}
		installed = append(installed, r.Capabilities...)
	}
	var host []string
	if m.deps.HostCapabilities != nil {
		host = m.deps.HostCapabilities()
	}
	have := mergeCapabilities(installed, host)
	var missing []string
	for _, want := range mf.Requires {
		if !have[want] {
			missing = append(missing, want)
		}
	}
	return missing, nil
}

// checkRequires is the preflight the install path calls before it queues a job.
func (m *Module) checkRequires(ctx context.Context, mf manifest.Manifest) error {
	missing, err := m.missingRequires(ctx, mf)
	if err != nil {
		return err
	}
	if len(missing) == 0 {
		return nil
	}
	sort.Strings(missing)
	return appinstall.Coded(CodeEnvironmentMissing,
		"需要先安装或接管："+strings.Join(missing, "、"), nil)
}
