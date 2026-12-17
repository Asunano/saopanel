package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"saopanel/internal/core/installtasks"
)

func TestInstallTasksAPI(t *testing.T) {
	dir := t.TempDir()
	store := installtasks.New(dir)
	now := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	id := installtasks.NewID("update", now)
	task := installtasks.Task{
		ID: id, Kind: installtasks.KindPanelUpdate, Target: "0.7.5", NodeID: "panel",
		Status: installtasks.StatusRunning, Progress: 40, Message: "3/12 package",
		CreatedAt: now.Format(time.RFC3339), StartedAt: now.Format(time.RFC3339),
	}
	if err := store.Write(task); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendLog(id, "info", "started"); err != nil {
		t.Fatal(err)
	}
	h := New(Options{DevMode: true, DataDir: dir, Logger: discardLogger()})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/install-tasks?limit=10", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", rec.Code, rec.Body.String())
	}
	var list installTaskListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Items) != 1 || list.Items[0].ID != id {
		t.Fatalf("list = %+v err=%v body=%s", list, err, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/install-tasks/"+id, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d: %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/install-tasks/"+id+"/logs?limit=10", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("logs status = %d: %s", rec.Code, rec.Body.String())
	}
	var logs installtasks.Logs
	if err := json.Unmarshal(rec.Body.Bytes(), &logs); err != nil || len(logs.Items) != 1 || logs.Items[0].Line != "started" {
		t.Fatalf("logs = %+v err=%v body=%s", logs, err, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/install-tasks/missing/logs", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestInstallTasksUnavailableWithoutDataDir(t *testing.T) {
	h := New(Options{DevMode: true, Logger: discardLogger()})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/install-tasks", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}
