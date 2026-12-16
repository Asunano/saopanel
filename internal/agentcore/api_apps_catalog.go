package agentcore

// P4b-5: the read-only installable-app catalogue (GET /v1/apps/catalog).
//
// The installed ledger (api_apps.go) answers what is on the node; this route
// answers what could be installed from the node's manifest directory. The
// panel needs both to render the store: without the catalogue an uninstalled
// app has no card, and without the ledger the card cannot say whether a
// catalogue entry is already installed or has an update.
//
// The route is a plain read of the packaged manifests. It has no approval
// gate, no job and no ETag: the catalogue is a directory listing, and a
// malformed manifest is skipped and logged instead of turning the whole store
// into a 500. "catalog" is matched before {id}, because it is a reserved
// segment and never the installation whose id happens to be "catalog".

import (
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"saopanel/internal/appstore/manifest"
	"saopanel/pkg/agentapi"
)

// apiPathAppsCatalog is matched before /v1/apps/{id}, like apiPathAppsIndex.
const apiPathAppsCatalog = apiPathApps + "/catalog"

// handleAppCatalog answers GET /v1/apps/catalog. A missing or empty directory
// is an empty array: a node that ships no app packages still serves a store
// page, it just has nothing to offer. Only an unreadable directory (a real
// filesystem failure) is a 500.
func (s *APIServer) handleAppCatalog(w http.ResponseWriter, r *http.Request, rid string) {
	manifests, err := loadCatalogManifests(s.agent.appPaths.ManifestDir, s.log)
	if err != nil {
		s.log.Error("agent api: read app catalog failed",
			"dir", s.agent.appPaths.ManifestDir, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot read the app catalog", rid)
		return
	}
	items := make([]agentapi.AppCatalogEntry, 0, len(manifests))
	for _, m := range manifests {
		items = append(items, apiAppCatalogEntry(m))
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK:        true,
		Data:      agentapi.AppCatalogList{Items: items},
		RequestID: rid,
	})
}

// loadCatalogManifests reads the manifest directory. manifest.LoadDir is the
// happy path, but it stops at the first broken file; a catalogue is display
// data, so a bad release must hide itself rather than every other app. On that
// error the directory is read again file by file and the unreadable manifests
// are logged and skipped.
func loadCatalogManifests(dir string, log *slog.Logger) ([]manifest.Manifest, error) {
	list, err := manifest.LoadDir(dir)
	if err == nil {
		return list, nil
	}
	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		if errors.Is(readErr, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, readErr
	}
	out := make([]manifest.Manifest, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		m, loadErr := manifest.Load(filepath.Join(dir, entry.Name()))
		if loadErr != nil {
			log.Warn("agent api: app manifest skipped",
				"dir", dir, "file", entry.Name(), "err", loadErr)
			continue
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// apiAppCatalogEntry maps one validated manifest to the wire DTO. Empty lists
// are normalised to [] so ports and requires are arrays on the wire even for a
// files app that declares neither. The path is reduced to its base name: a
// catalogue response must not disclose the node's absolute layout.
func apiAppCatalogEntry(m manifest.Manifest) agentapi.AppCatalogEntry {
	ports := m.Ports
	if ports == nil {
		ports = []int{}
	}
	requires := m.Requires
	if requires == nil {
		requires = []string{}
	}
	capabilities := m.Capabilities
	if capabilities == nil {
		capabilities = []string{}
	}
	return agentapi.AppCatalogEntry{
		ID:           m.ID,
		Name:         m.Name,
		Version:      m.Version,
		Summary:      m.Summary,
		Kind:         m.Kind,
		Runtime:      apiAppCatalogRuntime(m),
		Ports:        ports,
		Requires:     requires,
		Capabilities: capabilities,
		SHA256:       strings.ToLower(m.Install.SHA256),
		Manifest:     filepath.Base(m.Path),
	}
}

// apiAppCatalogRuntime normalises the manifest's process model. An empty
// runtime kind is the historical systemd service; a files app starts nothing,
// so it reports files even though its runtime block is empty.
func apiAppCatalogRuntime(m manifest.Manifest) string {
	if m.IsFiles() {
		return "files"
	}
	if m.IsDocker() {
		return "docker"
	}
	if m.Runtime.Kind != "" {
		return m.Runtime.Kind
	}
	return "systemd"
}
