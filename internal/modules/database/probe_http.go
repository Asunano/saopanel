package database

// The test button on the registration form. A probe that fails answers 200 with
// ok:false: "the server said no" is the answer the operator asked for, not a
// transport error the page has to distinguish from a 500.

import (
	"encoding/json"
	"io"
	"net/http"
)

func (m *Module) handleProbe(w http.ResponseWriter, r *http.Request) {
	var in ProbeInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": m.Probe(r.Context(), in)})
}
