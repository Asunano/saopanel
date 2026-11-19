package approval

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

type fixture struct {
	svc *Service
	now time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	w, err := writer.Open(db.SQL(), writer.Options{FlushEvery: 5 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.Start(ctx)
	f := &fixture{now: time.Unix(1_700_000_000, 0)}
	f.svc, err = New(Options{
		DB: db.SQL(), Writer: w, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time { return f.now },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); w.Close(); db.Close() })
	return f
}

func TestConsumeIsSingleUse(t *testing.T) {
	f := newFixture(t)
	a, err := f.svc.Create(context.Background(), Request{Tool: "file.write", ArgsHash: "h1", Actor: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Consume(context.Background(), a.Nonce, "file.write", "h1"); err == nil {
		t.Fatal("consume before approval must fail")
	}
	if _, err := f.svc.Approve(context.Background(), a.ID, "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Consume(context.Background(), a.Nonce, "file.write", "h1"); err != nil {
		t.Fatalf("first consume: %v", err)
	}
	_, err = f.svc.Consume(context.Background(), a.Nonce, "file.write", "h1")
	var coded interface{ Code() string }
	if !errors.As(err, &coded) || coded.Code() != CodeRequired {
		t.Fatalf("second consume err = %v, want approval_required", err)
	}
	if got, _ := f.svc.Get(context.Background(), a.ID); got.Status != Used {
		t.Fatalf("status = %s, want used", got.Status)
	}
}

func TestRejectedNonceStaysDead(t *testing.T) {
	f := newFixture(t)
	a, _ := f.svc.Create(context.Background(), Request{Tool: "file.write", ArgsHash: "h"})
	if _, err := f.svc.Reject(context.Background(), a.ID, "bob", "not today"); err != nil {
		t.Fatal(err)
	}
	_, err := f.svc.Consume(context.Background(), a.Nonce, "file.write", "h")
	if err == nil {
		t.Fatal("rejected approval must not be usable")
	}
	if _, err := f.svc.Approve(context.Background(), a.ID, "bob"); err == nil {
		t.Fatal("rejected approval must not become approvable")
	}
}

func TestExpiresAfterFiveMinutes(t *testing.T) {
	f := newFixture(t)
	a, _ := f.svc.Create(context.Background(), Request{Tool: "file.write", ArgsHash: "h"})
	f.now = f.now.Add(5*time.Minute + time.Second)
	t.Logf("created=%s expires=%s checked=%s", time.UnixMilli(a.CreatedAt).UTC(), time.UnixMilli(a.ExpiresAt).UTC(), f.now.UTC())
	_, err := f.svc.Consume(context.Background(), a.Nonce, "file.write", "h")
	var coded interface{ Code() string }
	if !errors.As(err, &coded) || coded.Code() != CodeExpired {
		t.Fatalf("err = %v, want approval_expired", err)
	}
	if got, _ := f.svc.Get(context.Background(), a.ID); got.Status != Expired {
		t.Fatalf("status = %s, want expired", got.Status)
	}
}

func TestApprovalIsBoundToToolAndArgs(t *testing.T) {
	f := newFixture(t)
	a, _ := f.svc.Create(context.Background(), Request{Tool: "file.write", ArgsHash: "aaa"})
	if _, err := f.svc.Approve(context.Background(), a.ID, "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Consume(context.Background(), a.Nonce, "file.write", "bbb"); err == nil {
		t.Fatal("a different payload must not consume the approval")
	}
	if _, err := f.svc.Consume(context.Background(), a.Nonce, "file.remove", "aaa"); err == nil {
		t.Fatal("a different tool must not consume the approval")
	}
	if _, err := f.svc.Consume(context.Background(), a.Nonce, "file.write", "aaa"); err != nil {
		t.Fatalf("the original call should still work: %v", err)
	}
}

func TestSweepExpiresPending(t *testing.T) {
	f := newFixture(t)
	a, _ := f.svc.Create(context.Background(), Request{Tool: "file.write"})
	f.now = f.now.Add(6 * time.Minute)
	n, err := f.svc.Sweep(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("sweep = %d err=%v, want 1", n, err)
	}
	if got, _ := f.svc.Get(context.Background(), a.ID); got.Status != Expired {
		t.Fatalf("status = %s, want expired", got.Status)
	}
}
