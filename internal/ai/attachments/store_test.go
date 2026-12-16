package attachments

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "attachments.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	w, err := writer.Open(db.SQL(), writer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	w.Start(ctx)
	t.Cleanup(w.Close)
	now := time.Unix(1000, 0)
	return New(db.SQL(), w, func() time.Time { return now })
}

func row(id string) Attachment {
	return Attachment{
		ID: id, SessionID: "sess_0123456789abcdef", NodeID: "n1",
		Filename: "a.tar.gz", Mime: "application/gzip", Size: 10,
		ExpiresAt: 2000, CreatedBy: "panel:admin",
	}
}

func TestCreateBindCompleteAndDelete(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if err := s.Create(ctx, row("att_1")); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, "att_1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusUploading || got.Size != 10 || got.NodeID != "n1" {
		t.Fatalf("created row = %+v", got)
	}
	if err := s.Bind(ctx, "att_1", "/opt/saopanel/state/ai/attachments/sess_0123456789abcdef/att_1/original.bin", "u1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Complete(ctx, "att_1", 42, "ABCDEF"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get(ctx, "att_1")
	if got.Status != StatusReady || got.Size != 42 || got.SHA256 != "abcdef" || got.UploadID != "" {
		t.Fatalf("completed row = %+v", got)
	}
	if got.StoragePath == "" {
		t.Fatalf("storage path lost: %+v", got)
	}
	list, err := s.ListBySession(ctx, "sess_0123456789abcdef")
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %v, %v", list, err)
	}
	if err := s.Delete(ctx, "att_1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "att_1"); err != ErrNotFound {
		t.Fatalf("get after delete = %v", err)
	}
}

func TestExpiredReturnsOnlyDueRows(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	due := row("att_due")
	due.ExpiresAt = 999 // now is 1000000 ms
	live := row("att_live")
	live.ExpiresAt = 5000_0000_0000
	for _, a := range []Attachment{due, live} {
		if err := s.Create(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.Expired(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "att_due" {
		t.Fatalf("expired = %+v", list)
	}
}

func TestCreateRejectsUnsafeIds(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	for _, bad := range []Attachment{
		func() Attachment { a := row("../escape"); return a }(),
		func() Attachment { a := row("att_1"); a.SessionID = "sess/ok"; return a }(),
		func() Attachment { a := row("att_1"); a.NodeID = ""; return a }(),
	} {
		if err := s.Create(ctx, bad); err == nil {
			t.Fatalf("unsafe row accepted: %+v", bad)
		}
	}
}
