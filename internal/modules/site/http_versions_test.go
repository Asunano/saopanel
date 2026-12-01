package site

// The new HTTP surface: envelopes, status codes, and the confirm gate on the
// existing delete.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	sitemodel "saopanel/internal/site"
)

func doSiteRequest(m *Module, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	return rec
}

func responseCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body: %v (%s)", err, rec.Body.String())
	}
	return body.Error.Code
}

func TestVersionsListsTheHistory(t *testing.T) {
	m, _, _, _, _, _ := newChangeModule(t)
	seedVersionedSite(t, m)

	rec := doSiteRequest(m, http.MethodGet, "/sites/blog/versions", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Versions []sitemodel.VersionMeta `json:"versions"`
		Current  int                     `json:"current"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Versions) != 1 || body.Versions[0].Version != 1 {
		t.Fatalf("versions = %+v", body.Versions)
	}
	if body.Current != 1 {
		t.Fatalf("current = %d, want 1", body.Current)
	}
}

func TestOneVersionIsReadable(t *testing.T) {
	m, _, _, _, _, _ := newChangeModule(t)
	seedVersionedSite(t, m)

	rec := doSiteRequest(m, http.MethodGet, "/sites/blog/versions/1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Version VersionDetail `json:"version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Version.Version != 1 || body.Version.Conf == "" || body.Version.SHA256 == "" {
		t.Fatalf("version = %+v", body.Version)
	}
}

func TestAnUnknownVersionIs404(t *testing.T) {
	m, _, _, _, _, _ := newChangeModule(t)
	seedVersionedSite(t, m)

	rec := doSiteRequest(m, http.MethodGet, "/sites/blog/versions/99", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	if code := responseCode(t, rec); code != CodeVersionNotFound {
		t.Fatalf("code = %q, want %q", code, CodeVersionNotFound)
	}
}

func TestRestoreAVersionPutsItBack(t *testing.T) {
	m, _, _, _, _, _ := newChangeModule(t)
	ctx := context.Background()
	first := seedVersionedSite(t, m)
	second, err := m.Change(ctx, ChangeInput{
		Site:  sitemodel.Site{ID: "blog", Name: "博客二", Domains: []string{"example.com"}},
		Actor: "tester", Tool: "site.save",
	})
	if err != nil {
		t.Fatalf("second change: %v", err)
	}

	rec := doSiteRequest(m, http.MethodPost, "/sites/blog/restore",
		`{"version":`+strconv.Itoa(first.Version)+`}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Site     sitemodel.Site          `json:"site"`
		Versions []sitemodel.VersionMeta `json:"versions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Site.Version != second.Version+1 {
		t.Fatalf("site version = %d, want %d", body.Site.Version, second.Version+1)
	}
	found := false
	for _, v := range body.Versions {
		if v.Version == body.Site.Version {
			found = v.Status == sitemodel.StatusCurrent
		}
	}
	if !found {
		t.Fatalf("the new version is not current: %+v", body.Versions)
	}
}

func TestTrashListsTheEntries(t *testing.T) {
	m, _, _, _, _, _ := newChangeModule(t)
	seedVersionedSite(t, m)
	if err := m.Delete(context.Background(), "blog"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	rec := doSiteRequest(m, http.MethodGet, "/trash", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Trash []sitemodel.TrashMeta `json:"trash"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Trash) != 1 {
		t.Fatalf("trash = %+v", body.Trash)
	}
	if body.Trash[0].DeletedAt.IsZero() || body.Trash[0].ExpiresAt.IsZero() {
		t.Fatalf("the entry lost its timestamps: %+v", body.Trash[0])
	}
}

func TestRestoreFromTheTrash(t *testing.T) {
	m, _, _, trash, _, _ := newChangeModule(t)
	seedVersionedSite(t, m)
	if err := m.Delete(context.Background(), "blog"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	entry := onlyTrash(t, trash)

	rec := doSiteRequest(m, http.MethodPost, "/trash/"+entry.ID+"/restore", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Site             sitemodel.Site      `json:"site"`
		Trash            sitemodel.TrashMeta `json:"trash"`
		BindingsRestored int                 `json:"bindings_restored"`
		BindingWarnings  []string            `json:"binding_warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Site.ID != "blog" || body.Trash.RestoredAt == nil {
		t.Fatalf("restore response = %+v", body)
	}
	if body.BindingsRestored != 0 || len(body.BindingWarnings) != 0 {
		t.Fatalf("restore binding fields = %d/%v", body.BindingsRestored, body.BindingWarnings)
	}
}

func TestDeleteFromTheTrashIsFinal(t *testing.T) {
	m, _, _, trash, _, node := newChangeModule(t)
	seedVersionedSite(t, m)
	if err := m.Delete(context.Background(), "blog"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	entry := onlyTrash(t, trash)

	rec := doSiteRequest(m, http.MethodDelete, "/trash/"+entry.ID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if trash.count() != 0 {
		t.Fatalf("the entry survived: %+v", trash.rows)
	}
	if node.count("site.purgeTrash") != 1 {
		t.Fatalf("site.purgeTrash calls = %d, want 1", node.count("site.purgeTrash"))
	}
}

func TestAnUnknownTrashEntryIs404(t *testing.T) {
	m, _, _, _, _, _ := newChangeModule(t)

	rec := doSiteRequest(m, http.MethodPost, "/trash/missing/restore", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	if code := responseCode(t, rec); code != CodeTrashNotFound {
		t.Fatalf("code = %q, want %q", code, CodeTrashNotFound)
	}
}

func TestAnExpiredEntryIsGone(t *testing.T) {
	m, _, _, trash, _, _ := newChangeModule(t)
	ctx := context.Background()
	old := time.Now().UTC().AddDate(0, 0, -sitemodel.MaxTrashDays-1)
	if err := trash.InsertTrash(ctx, sitemodel.Trash{
		ID: "trash-old", SiteID: "ghost", Conf: "server { listen 80; }",
		DeletedAt: old,
	}); err != nil {
		t.Fatalf("insert trash: %v", err)
	}

	rec := doSiteRequest(m, http.MethodPost, "/trash/trash-old/restore", "")
	if rec.Code != http.StatusGone {
		t.Fatalf("status = %d, want 410: %s", rec.Code, rec.Body.String())
	}
	if code := responseCode(t, rec); code != CodeTrashExpired {
		t.Fatalf("code = %q, want %q", code, CodeTrashExpired)
	}
}

func TestDeleteWithoutConfirmIs422(t *testing.T) {
	m, st, _, _, _, node := newChangeModule(t)
	seedVersionedSite(t, m)

	rec := doSiteRequest(m, http.MethodDelete, "/sites/blog", "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422: %s", rec.Code, rec.Body.String())
	}
	if code := responseCode(t, rec); code != CodeConfirmRequired {
		t.Fatalf("code = %q, want %q", code, CodeConfirmRequired)
	}
	if _, err := st.Get(context.Background(), "blog"); err != nil {
		t.Fatalf("the site was deleted without confirmation: %v", err)
	}
	if node.count("site.archive") != 0 {
		t.Fatalf("the host was asked without confirmation: %v", node.calls)
	}
}

func TestDeleteWithTheWrongConfirmIs422(t *testing.T) {
	m, _, _, _, _, _ := newChangeModule(t)
	seedVersionedSite(t, m)

	rec := doSiteRequest(m, http.MethodDelete, "/sites/blog?confirm=other", "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422: %s", rec.Code, rec.Body.String())
	}
	if code := responseCode(t, rec); code != CodeConfirmRequired {
		t.Fatalf("code = %q, want %q", code, CodeConfirmRequired)
	}
}

func TestDeleteWithConfirmWorks(t *testing.T) {
	m, st, _, trash, _, node := newChangeModule(t)
	seedVersionedSite(t, m)

	rec := doSiteRequest(m, http.MethodDelete, "/sites/blog?confirm=blog", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if _, err := st.Get(context.Background(), "blog"); !isNotFound(err) {
		t.Fatalf("the site row survived: %v", err)
	}
	if trash.count() != 1 || node.count("site.archive") != 1 {
		t.Fatalf("trash=%d archive=%d, want 1/1", trash.count(), node.count("site.archive"))
	}
}
