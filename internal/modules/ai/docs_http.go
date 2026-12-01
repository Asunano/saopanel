package ai

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	aidocs "saopanel/internal/ai/docs"
	"saopanel/internal/core/approval"
)

type docWire struct {
	ID       string       `json:"id,omitempty"`
	NodeID   string       `json:"node_id,omitempty"`
	SiteID   string       `json:"site_id,omitempty"`
	Title    string       `json:"title,omitempty"`
	Goal     string       `json:"goal,omitempty"`
	Status   string       `json:"status,omitempty"`
	Blockers string       `json:"blockers,omitempty"`
	ConvID   string       `json:"conv_id,omitempty"`
	Step     *aidocs.Step `json:"step,omitempty"`
}

func (m *Module) handleDocsList(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(w, r) || !m.docsReady(w) {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := m.docs.List(r.Context(), aidocs.Filter{
		NodeID: queryAny(r, "node", "node_id"),
		SiteID: queryAny(r, "site", "site_id"),
		Status: aidocs.Status(r.URL.Query().Get("status")),
		Limit:  limit,
	})
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "docs_invalid", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"documents": list})
}

func (m *Module) handleDocsCreate(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(w, r) || !m.docsReady(w) {
		return
	}
	var in docWire
	if !decodeJSON(w, r, &in) {
		return
	}
	d, err := m.docs.Create(r.Context(), aidocs.CreateInput{
		NodeID: in.NodeID, SiteID: in.SiteID, Title: in.Title, Goal: in.Goal,
		Status: aidocs.Status(in.Status), Blockers: in.Blockers, ConvID: in.ConvID,
		Step: in.Step,
	})
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "docs_invalid", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"document": d})
}

func (m *Module) handleDocsGet(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(w, r) || !m.docsReady(w) {
		return
	}
	d, err := m.docs.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, aidocs.ErrNotFound) {
		writeJSONError(w, http.StatusNotFound, "docs_not_found", "项目文档不存在")
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "docs_read_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": d})
}

func (m *Module) handleDocsPatch(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(w, r) || !m.docsReady(w) {
		return
	}
	var in struct {
		NodeID   *string      `json:"node_id"`
		SiteID   *string      `json:"site_id"`
		Title    *string      `json:"title"`
		Goal     *string      `json:"goal"`
		Status   *string      `json:"status"`
		Blockers *string      `json:"blockers"`
		ConvID   *string      `json:"conv_id"`
		Step     *aidocs.Step `json:"step"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	p, err := docsPatch(in.Title, in.Goal, in.Status, in.Blockers)
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "docs_invalid", err.Error())
		return
	}
	p.NodeID, p.SiteID, p.ConvID, p.Step = in.NodeID, in.SiteID, in.ConvID, in.Step
	d, err := m.docs.Update(r.Context(), r.PathValue("id"), p)
	if errors.Is(err, aidocs.ErrNotFound) {
		writeJSONError(w, http.StatusNotFound, "docs_not_found", "项目文档不存在")
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "docs_invalid", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": d})
}

func (m *Module) handleDocsDelete(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(w, r) || !m.docsReady(w) {
		return
	}
	if err := m.docs.Delete(r.Context(), r.PathValue("id")); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "docs_delete_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *Module) docsReady(w http.ResponseWriter) bool {
	if m.docs == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "docs_unavailable",
			"项目文档存储尚未接线")
		return false
	}
	return true
}

func (m *Module) adminOnly(w http.ResponseWriter, r *http.Request) bool {
	role := approval.RoleFrom(r.Context())
	if role == "" || role == "admin" {
		return true
	}
	writeJSONError(w, http.StatusForbidden, "admin_required", "administrator role required")
	return false
}

func docsPatch(title, goal, status, blockers *string) (aidocs.Patch, error) {
	p := aidocs.Patch{Title: title, Goal: goal, Blockers: blockers}
	if status != nil {
		s := aidocs.Status(strings.TrimSpace(*status))
		switch s {
		case aidocs.Active, aidocs.Blocked, aidocs.Done:
			p.Status = &s
		default:
			return aidocs.Patch{}, errors.New("status must be active, blocked or done")
		}
	}
	return p, nil
}

func queryAny(r *http.Request, keys ...string) string {
	for _, key := range keys {
		if v := strings.TrimSpace(r.URL.Query().Get(key)); v != "" {
			return v
		}
	}
	return ""
}
