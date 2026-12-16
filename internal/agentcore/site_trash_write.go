package agentcore

// P3b-6: DELETE /v1/sites/trash/{trash_id} — a trashed configuration is removed
// for good.
//
// The purge is the irreversible half of the trash: the row goes first
// (siterepo.Purge returns the snapshot it removed, in one transaction), then the
// configuration file on disk. The order matters because the row is the index:
// a file removed before its row would leave an entry whose payload is gone,
// while a row removed first can be retried from the file's path.
//
// The web root is never part of a purge. It belongs to the operator, and the
// trash exists precisely so that deleting a site does not delete content.
//
// The route shares sites.delete with the item delete (api_approval.go): one
// destructive tool, one confirm rule, and the target is derived from the path
// (site id or trash id) rather than from the caller's claim.

import (
	"errors"
	"net/http"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

// handleSiteTrashPurge answers DELETE /v1/sites/trash/{trash_id}. A missing
// entry is 404 trash_not_found: an absent record is the client's "already
// gone", never a silent success that hides a typo.
func (s *APIServer) handleSiteTrashPurge(w http.ResponseWriter, r *http.Request, trashID, rid string) {
	if _, ok := decodeSiteDeleteBody(w, r, rid); !ok {
		return
	}
	repo := siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
	entry, err := repo.Purge(r.Context(), trashID)
	if err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeAPIError(w, http.StatusNotFound, "trash_not_found",
				"no trash entry with that id exists on this node", rid)
			return
		}
		s.log.Error("agent api: purge trash row", "trash_id", trashID, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot purge the trash entry", rid)
		return
	}
	if res := s.agent.site.PurgeTrash(r.Context(), entry.SiteID); !res.OK {
		// The row is gone, so the entry can no longer be listed; the file is
		// the orphan. Report the failure instead of claiming a purge that left
		// bytes behind.
		s.log.Error("agent api: purge trashed configuration",
			"trash_id", trashID, "site_id", entry.SiteID, "code", res.Code, "err", res.Msg)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the trash entry is gone but its configuration file could not be removed", rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.SiteTrashPurgeResult{Purged: true, Removed: 1},
		RequestID: rid,
	})
}
