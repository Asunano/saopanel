package agentcore

// Capability checks for an appstore install or upgrade.
//
// A manifest has two capability sets: `requires` names what must already be
// provided on the node (a web server, a PHP runtime, a database), and
// `capabilities` names what this app provides. Both are enforced here before a
// job is queued:
//
//   - every required capability must be provided by an installed app;
//   - two installed apps may not provide the same capability. nginx and
//     OpenResty both provide web-server and both bind port 80/443; installing
//     the second would leave one unit in a restart loop while the other keeps
//     the port. The manifest cannot express "not together", so the store does.
//
// A missing manifest is not rejected here: the child reports the same
// condition with the installer's own error, and fixtures without manifests
// keep the queue contract they already had.

import (
	"fmt"
	"net/http"
	"strings"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/core/appstorerepo"
)

func (s *APIServer) appActionDependenciesOK(w http.ResponseWriter, r *http.Request,
	rid, id, action string) bool {
	if action != appActionInstall && action != appActionUpgrade {
		return true
	}
	candidate, ok := appstoreManifest(s.agent, id)
	if !ok {
		return true
	}
	rows, err := s.apps.List(r.Context())
	if err != nil {
		s.writeAppStoreError(w, rid, "list apps for dependency check", err)
		return false
	}
	if missing := appstoreMissingRequires(candidate, rows); len(missing) > 0 {
		writeAPIErrorDetails(w, http.StatusConflict, "app_requires_missing",
			fmt.Sprintf("app %s requires unavailable capabilities: %s",
				id, strings.Join(missing, ", ")), rid,
			map[string]any{"requires": candidate.Requires, "missing": missing})
		return false
	}
	holder, capability := appstoreCapabilityConflict(candidate, rows)
	if holder != "" {
		writeAPIErrorDetails(w, http.StatusConflict, "app_conflict",
			fmt.Sprintf("app %s conflicts with installed %s on capability %s",
				id, holder, capability), rid,
			map[string]any{"conflict": holder, "capability": capability})
		return false
	}
	return true
}

func appstoreMissingRequires(m manifest.Manifest, rows []appstorerepo.Record) []string {
	provided := map[string]bool{}
	for _, row := range rows {
		for _, capability := range row.Capabilities {
			provided[capability] = true
		}
	}
	missing := make([]string, 0, len(m.Requires))
	for _, need := range m.Requires {
		if !provided[need] {
			missing = append(missing, need)
		}
	}
	return missing
}

func appstoreCapabilityConflict(m manifest.Manifest, rows []appstorerepo.Record) (string, string) {
	for _, capability := range m.Capabilities {
		for _, row := range rows {
			if row.ID == m.ID {
				continue
			}
			for _, provided := range row.Capabilities {
				if provided == capability {
					return row.ID, capability
				}
			}
		}
	}
	return "", ""
}
