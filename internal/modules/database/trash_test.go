package database

// The recycle bin: the delete is reversible, the purge is not, and the
// thirty-day sweep runs on the paths the panel actually visits.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTrashSoftDeleteAndRestore(t *testing.T) {
	h := newHarness(t)
	sink := captureAudit(t)
	ctx := context.Background()
	h.register(t)

	if err := h.module.Unregister(ctx, "app"); err != nil {
		t.Fatalf("unregister: %v", err)
	}
	list, err := h.module.List(ctx)
	if err != nil || list.Count != 0 {
		t.Fatalf("list after soft delete = %+v, %v", list, err)
	}
	if _, err := h.module.Schema(ctx, "app"); codeOf(err) != CodeNotFound {
		t.Fatalf("schema of trashed source: code=%s err=%v", codeOf(err), err)
	}
	if _, err := h.module.SetQueryEnabled(ctx, "app", true); codeOf(err) != CodeNotFound {
		t.Fatalf("query enabled on trashed source: code=%s err=%v", codeOf(err), err)
	}

	trash, err := h.module.Trash(ctx)
	if err != nil || len(trash.Items) != 1 {
		t.Fatalf("trash = %+v, %v", trash, err)
	}
	entry := trash.Items[0]
	if entry.ID != "app" || entry.Engine != engineSQLite || entry.DisplayName != "App DB" {
		t.Fatalf("trash entry = %+v", entry)
	}
	if got := entry.PurgeAt.Sub(entry.DeletedAt); got != trashRetention {
		t.Fatalf("retention = %s, want %s", got, trashRetention)
	}

	src, err := h.module.RestoreTrash(ctx, "app")
	if err != nil || src.ID != "app" {
		t.Fatalf("restore = %+v, %v", src, err)
	}
	trash, err = h.module.Trash(ctx)
	if err != nil || len(trash.Items) != 0 {
		t.Fatalf("trash after restore = %+v, %v", trash, err)
	}
	list, err = h.module.List(ctx)
	if err != nil || list.Count != 1 {
		t.Fatalf("list after restore = %+v, %v", list, err)
	}
	if !sink.has("database.unregister") || !sink.has("database.trash.restore") {
		t.Fatalf("audit events = %+v", sink.events)
	}
}

func TestTrashPurgeRemovesSecrets(t *testing.T) {
	h := newHarness(t)
	sink := captureAudit(t)
	ctx := context.Background()
	_, err := h.module.st.Insert(ctx, Source{
		ID: "remote", Engine: engineMySQL, DisplayName: "Remote",
		DSNRedacted: "mysql://reader:***@host/db", HasSecret: true,
	})
	if err != nil {
		t.Fatalf("insert remote: %v", err)
	}
	paths, err := h.module.secretPath("remote")
	if err != nil {
		t.Fatalf("secret path: %v", err)
	}
	admin, err := h.module.adminSecretPath("remote")
	if err != nil {
		t.Fatalf("admin secret path: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(paths), 0o700); err != nil {
		t.Fatalf("mkdir secret dir: %v", err)
	}
	for _, path := range []string{paths, admin} {
		if err := os.WriteFile(path, []byte("dsn"), 0o600); err != nil {
			t.Fatalf("write secret %s: %v", path, err)
		}
	}

	if err := h.module.Unregister(ctx, "remote"); err != nil {
		t.Fatalf("unregister: %v", err)
	}
	for _, path := range []string{paths, admin} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("soft delete removed %s: %v", path, err)
		}
	}
	if err := h.module.PurgeTrash(ctx, "remote", "wrong"); codeOf(err) != CodeConfirmInvalid {
		t.Fatalf("purge without confirm: code=%s err=%v", codeOf(err), err)
	}
	if err := h.module.PurgeTrash(ctx, "remote", "remote"); err != nil {
		t.Fatalf("purge: %v", err)
	}
	for _, path := range []string{paths, admin} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("secret remains after purge: %s (%v)", path, err)
		}
	}
	if _, err := h.module.st.TrashEntry(ctx, "remote"); codeOf(err) != CodeTrashNotFound {
		t.Fatalf("purged row still in trash: code=%s err=%v", codeOf(err), err)
	}
	if !sink.has("database.trash.purge") {
		t.Fatalf("audit events = %+v", sink.events)
	}
}

func TestTrashExpirySweep(t *testing.T) {
	now := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	h := newHarnessAt(t, func() time.Time { return now })
	ctx := context.Background()
	h.register(t)
	if err := h.module.Unregister(ctx, "app"); err != nil {
		t.Fatalf("unregister: %v", err)
	}

	now = now.Add(trashRetention + time.Minute)
	if _, err := h.module.RestoreTrash(ctx, "app"); codeOf(err) != CodeTrashExpired {
		t.Fatalf("restore after expiry: code=%s err=%v", codeOf(err), err)
	}
	trash, err := h.module.Trash(ctx)
	if err != nil || len(trash.Items) != 0 {
		t.Fatalf("trash after sweep = %+v, %v", trash, err)
	}
	if _, err := h.module.st.TrashEntry(ctx, "app"); codeOf(err) != CodeTrashNotFound {
		t.Fatalf("expired row remains: code=%s err=%v", codeOf(err), err)
	}

	// The boot-time sweep is the other cleanup point: nobody needs to open the
	// trash page for an expired entry to go.
	h.register(t)
	if err := h.module.Unregister(ctx, "app"); err != nil {
		t.Fatalf("unregister again: %v", err)
	}
	now = now.Add(trashRetention + time.Minute)
	if err := h.module.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := h.module.st.TrashEntry(ctx, "app"); codeOf(err) != CodeTrashNotFound {
		t.Fatalf("start did not sweep: code=%s err=%v", codeOf(err), err)
	}
}

func TestTrashHTTP(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	srv := httptest.NewServer(h.module.HTTP())
	defer srv.Close()
	h.register(t)
	if err := h.module.Unregister(ctx, "app"); err != nil {
		t.Fatalf("unregister: %v", err)
	}

	resp, err := http.Get(srv.URL + "/trash")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("list trash: %v %v", resp, err)
	}
	var body TrashList
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode trash: %v", err)
	}
	resp.Body.Close()
	if len(body.Items) != 1 || body.Items[0].ID != "app" {
		t.Fatalf("trash body = %+v", body)
	}

	req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/trash/app", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("purge without confirm: %v %v", resp, err)
	}
	resp.Body.Close()
	resp, err = http.Post(srv.URL+"/trash/app/restore", "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("restore route: %v %v", resp, err)
	}
	resp.Body.Close()

	if err := h.module.Unregister(ctx, "app"); err != nil {
		t.Fatalf("unregister again: %v", err)
	}
	req, _ = http.NewRequest(http.MethodDelete, srv.URL+"/trash/app?confirm=app", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("purge with confirm: %v %v", resp, err)
	}
	resp.Body.Close()
	if _, err := h.module.st.TrashEntry(ctx, "app"); codeOf(err) != CodeTrashNotFound {
		t.Fatalf("row remains after purge: code=%s err=%v", codeOf(err), err)
	}
}
