package file

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"saopanel/internal/core/trash"
)

func adminJSON(method, target string, body any) *http.Request {
	raw, _ := json.Marshal(body)
	return asRole(httptest.NewRequest(method, target, bytes.NewReader(raw)), "admin")
}

func TestChmodHTTPGates(t *testing.T) {
	m, dir := fixture(t)
	path := filepath.Join(dir, "perm.txt")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := map[string]string{"path": path, "mode": "600"}

	req := adminJSON(http.MethodPost, "/chmod", body)
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !bytes.Contains(rec.Body.Bytes(), []byte("approval_required")) {
		t.Fatalf("unapproved chmod status=%d body=%s", rec.Code, rec.Body.String())
	}

	viewer := asRole(adminJSON(http.MethodPost, "/chmod?approval=n1", body), "viewer")
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, viewer)
	if rec.Code != http.StatusForbidden || !bytes.Contains(rec.Body.Bytes(), []byte("file_admin_required")) {
		t.Fatalf("viewer chmod status=%d body=%s", rec.Code, rec.Body.String())
	}

	if runtime.GOOS == "windows" {
		return
	}
	req = adminJSON(http.MethodPost, "/chmod?approval=n1", body)
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("approved chmod status=%d body=%s", rec.Code, rec.Body.String())
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v err=%v", info.Mode(), err)
	}
}

func TestTrashHTTPEndpoints(t *testing.T) {
	m, dir := fixture(t)
	path := filepath.Join(dir, "trash.txt")
	if err := os.WriteFile(path, []byte("bye"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := m.deleteToTrash(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	id := out.(map[string]any)["trash_id"].(string)

	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, asRole(httptest.NewRequest(http.MethodGet, "/trash", nil), "admin"))
	if rec.Code != http.StatusOK {
		t.Fatalf("trash list status=%d body=%s", rec.Code, rec.Body.String())
	}
	var list struct {
		Data struct {
			Entries []trash.Entry `json:"entries"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Data.Entries) != 1 {
		t.Fatalf("trash list = %+v err=%v", list, err)
	}

	req := adminJSON(http.MethodPost, "/trash/restore?approval=n1", map[string]string{"id": id})
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "bye" {
		t.Fatalf("restored = %q err=%v", got, err)
	}

	if _, err := m.deleteToTrash(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	req = adminJSON(http.MethodPost, "/trash/purge?approval=n1", map[string]any{"all": true})
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("purge status=%d body=%s", rec.Code, rec.Body.String())
	}
}
