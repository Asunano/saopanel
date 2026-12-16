package agentcore

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"sort"
	"strings"

	"saopanel/internal/paths"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// Data sources for GET /v1/inventory (plan 13 §P1-3). Every probe here is a
// local readdir or a /proc read: P1 has no systemctl, no Docker socket and no
// node database, so services/containers/databases/cron report 0 with a warning
// instead of guessing.

const (
	// inventoryCommonSiteConf is generated for every node, not for one site; it
	// must not be counted (§9.2).
	inventoryCommonSiteConf = "00-common.conf"
	inventorySiteConfSuffix = ".conf"
)

// inventoryHost converts a collector snapshot. OS/arch come from the build,
// like Hello does (link.go), because the snapshot only reads /proc.
func inventoryHost(snap protocol.Snapshot) agentapi.Host {
	return agentapi.Host{
		Hostname:  snap.Hostname,
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		UptimeSec: snap.UptimeSec,
		CPU: agentapi.HostCPU{
			Model:     snap.CPU.Model,
			Cores:     snap.CPU.Cores,
			UsagePct:  snap.CPU.UsagePct,
			WarmingUp: snap.CPU.WarmingUp,
			Estimated: snap.CPU.Estimated,
		},
		Mem: agentapi.HostMem{
			TotalKB: snap.Mem.TotalKB,
			UsedKB:  snap.Mem.UsedKB,
			UsedPct: snap.Mem.UsedPct,
		},
		Load: agentapi.HostLoad{
			One:     snap.Load.One,
			Five:    snap.Load.Five,
			Fifteen: snap.Load.Fifteen,
		},
		Disk: agentapi.HostDisk{
			TotalKB: snap.Disk.TotalKB,
			UsedKB:  snap.Disk.UsedKB,
			UsedPct: snap.Disk.UsedPct,
		},
	}
}

// siteSummaries lists rendered site configurations. Only the id is derived; the
// file body is not parsed, so no name/domain/runtime is invented.
//
// A missing directory is an empty node, not an error. Any other read failure is
// returned to the caller, which reports a warning and keeps the rest of the
// inventory: one unreadable section must not turn the response into a 500.
func siteSummaries(layout paths.Layout) ([]agentapi.SiteSummary, error) {
	entries, err := os.ReadDir(layout.SiteConf())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || name == inventoryCommonSiteConf || !strings.HasSuffix(name, inventorySiteConfSuffix) {
			continue
		}
		// ReadDir returns basenames, so the id cannot contain a separator.
		if id := strings.TrimSuffix(name, inventorySiteConfSuffix); id != "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	out := make([]agentapi.SiteSummary, 0, len(ids))
	for _, id := range ids {
		out = append(out, agentapi.SiteSummary{ID: id})
	}
	return out, nil
}

// appSummaries lists installed application directories. The app registry (unit,
// version, running state) is not part of P1, so only the directory name is
// reported; a file that is not a directory is not an app.
func appSummaries(layout paths.Layout) ([]agentapi.AppSummary, error) {
	entries, err := os.ReadDir(layout.Apps())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			ids = append(ids, e.Name())
		}
	}
	sort.Strings(ids)
	out := make([]agentapi.AppSummary, 0, len(ids))
	for _, id := range ids {
		out = append(out, agentapi.AppSummary{ID: id})
	}
	return out, nil
}

// inventoryWarnings deduplicates by code: §8.2 defines one stable code per
// degraded section, and repeating it would make the dashboard list the same
// problem twice.
type inventoryWarnings struct {
	seen map[string]struct{}
	list []agentapi.Warning
}

func newInventoryWarnings() *inventoryWarnings {
	return &inventoryWarnings{seen: make(map[string]struct{}), list: make([]agentapi.Warning, 0, 4)}
}

func (w *inventoryWarnings) add(code, message string) {
	if _, dup := w.seen[code]; dup {
		return
	}
	w.seen[code] = struct{}{}
	w.list = append(w.list, agentapi.Warning{Code: code, Message: message})
}

// listOrNil keeps `warnings` omitted when the node is fully known, matching the
// `omitempty` contract in pkg/agentapi.
func (w *inventoryWarnings) listOrNil() []agentapi.Warning {
	if len(w.list) == 0 {
		return nil
	}
	return w.list
}
