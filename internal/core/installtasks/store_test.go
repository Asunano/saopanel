package installtasks

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestTaskLifecycleAndList(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	now := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	id1 := NewID("update", now)
	id2 := NewID("install", now.Add(time.Second))
	if !ValidID(id1) || !ValidID(id2) || ValidID("../x") || ValidID("a/b") {
		t.Fatalf("id validation: %q %q", id1, id2)
	}
	if err := s.Write(Task{ID: id1, Kind: KindPanelUpdate, Target: "0.7.5", NodeID: "panel", Status: StatusRunning, CreatedAt: now.Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(Task{ID: id2, Kind: KindPanelInstall, Target: "0.7.5", NodeID: "panel", Status: StatusSucceeded, Progress: 100, CreatedAt: now.Add(time.Second).Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	list, err := s.List(10)
	if err != nil || len(list) != 2 || list[0].ID != id2 || list[1].ID != id1 {
		t.Fatalf("list = %+v, err=%v", list, err)
	}
	got, err := s.Get(id1)
	if err != nil || got.Target != "0.7.5" {
		t.Fatalf("get = %+v, err=%v", got, err)
	}
	if _, err := s.Get("missing"); err != ErrNotFound {
		t.Fatalf("missing err = %v", err)
	}
}

func TestLogsTailAndParsing(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	id := NewID("update", time.Now())
	task := Task{ID: id, Kind: KindPanelUpdate, NodeID: "panel", Status: StatusSucceeded, CreatedAt: nowStamp()}
	if err := s.Write(task); err != nil {
		t.Fatal(err)
	}
	empty, err := s.Logs(id, 100)
	if err != nil || len(empty.Items) != 0 {
		t.Fatalf("empty logs = %+v, err=%v", empty, err)
	}
	var b strings.Builder
	for i := 0; i < 5; i++ {
		b.WriteString("2026-12-17T08:00:0" + string(rune('0'+i)) + "Z info step " + string(rune('0'+i)) + "\n")
	}
	if err := os.WriteFile(s.Dir()+"/"+id+".log", []byte(b.String()), 0o640); err != nil {
		t.Fatal(err)
	}
	logs, err := s.Logs(id, 2)
	if err != nil || len(logs.Items) != 2 || !logs.Truncated || logs.Items[1].Line != "step 4" || logs.Items[1].Level != "info" {
		t.Fatalf("logs = %+v, err=%v", logs, err)
	}
	if err := s.AppendLog(id, "warn", "extra"); err != nil {
		t.Fatal(err)
	}
	all, _ := s.Logs(id, 100)
	if len(all.Items) != 6 || all.Items[5].Level != "warn" || all.Items[5].Line != "extra" {
		t.Fatalf("append = %+v", all.Items)
	}
}
