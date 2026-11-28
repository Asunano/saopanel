package database

// The recycle bin's HTTP surface.

import "net/http"

// handleTrash lists trashed sources. The list also sweeps expired entries, so a
// page refresh is enough to see an entry disappear at its thirty-day mark.
func (m *Module) handleTrash(w http.ResponseWriter, r *http.Request) {
	res, err := m.Trash(r.Context())
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleTrashRestore(w http.ResponseWriter, r *http.Request) {
	src, err := m.RestoreTrash(r.Context(), pathID(r))
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"source": src})
}

// handleTrashPurge requires ?confirm=<id>, the same typed confirmation the site
// delete uses. Permanent deletion removes the local DSN secret, so a path
// parameter alone is not enough.
func (m *Module) handleTrashPurge(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if err := m.PurgeTrash(r.Context(), id, r.URL.Query().Get("confirm")); err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"purged": id})
}
