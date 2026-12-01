package automation

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	aidocs "saopanel/internal/ai/docs"
	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

type fakeSurvey struct{}

func (fakeSurvey) Survey(context.Context) (Report, error) {
	return Report{
		GeneratedAt: time.Unix(1_700_000_000, 0), Health: "attention",
		Nodes: NodeSummary{Online: 1}, Sites: 2, Databases: 1,
		Findings: []string{"管理员尚未启用两步验证"},
	}, nil
}

type fakeNotifier struct{ called int }

func (f *fakeNotifier) Notify(context.Context, Report, []string) (Delivery, error) {
	f.called++
	return Delivery{Configured: 1, Delivered: 1}, nil
}

func TestRunStoresReportAndMarksLastRun(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "auto.db"))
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
	now := time.Unix(1_700_000_000, 0)
	docs := aidocs.New(db.SQL(), w, func() time.Time { return now })
	cfg := New(db.SQL(), w, func() time.Time { return now })
	notifier := &fakeNotifier{}
	svc := &Service{
		Config: cfg, Docs: docs, Survey: fakeSurvey{}, Notifier: notifier,
		Now: func() time.Time { return now },
	}
	run, err := svc.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if run.DocID == "" || notifier.called != 1 || run.Delivery.Delivered != 1 {
		t.Fatalf("run = %+v notifier=%+v", run, notifier)
	}
	stored, err := docs.Get(ctx, run.DocID)
	if err != nil || stored.Status != aidocs.Done || len(stored.Steps) != 1 {
		t.Fatalf("stored = %+v err=%v", stored, err)
	}
	saved, err := cfg.Get(ctx)
	if err != nil || saved.LastDocID != run.DocID || saved.LastRunAt == 0 {
		t.Fatalf("config = %+v err=%v", saved, err)
	}
}

func TestDueRunsOnceAfterScheduledTime(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, loc)
	cfg := Config{Enabled: true, Hour: 8}
	if !Due(now, cfg) {
		t.Fatal("09:00 should be due when last run is zero")
	}
	cfg.LastRunAt = time.Date(2026, 12, 1, 8, 0, 0, 0, loc).UnixMilli()
	if Due(now, cfg) {
		t.Fatal("the 08:00 occurrence already ran")
	}
	cfg.Enabled = false
	cfg.LastRunAt = 0
	if Due(now, cfg) {
		t.Fatal("disabled automation ran")
	}
}
