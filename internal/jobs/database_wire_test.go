package jobs

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"saopanel/pkg/protocol"
)

func TestWireRunCarriesDatabasePayload(t *testing.T) {
	d := protocol.DatabaseRun{
		SourceID: "app", Engine: "sqlite", Operation: "backup",
		SQLite: "/tmp/app.db", Archive: "/tmp/backup.db",
	}
	raw, _ := json.Marshal(d)
	run := wireRun(Job{ID: "j1", Kind: KindDatabaseDump, SpecJSON: string(raw)})
	if run.Database == nil || run.Database.Archive != d.Archive || run.Database.Operation != "backup" {
		t.Fatalf("database payload = %+v", run.Database)
	}
	if run.Backup != nil {
		t.Fatalf("database job carried a backup payload: %+v", run.Backup)
	}
}

func TestDatabaseKindsAreAgentRouted(t *testing.T) {
	for _, kind := range []Kind{KindDatabaseDump, KindDatabaseImport} {
		if !privileged(kind) {
			t.Fatalf("%s is not routed to the agent", kind)
		}
	}
}

func TestSubmitPersistsDatabasePayload(t *testing.T) {
	svc, _ := newTestService(t, script(t, "exit 0"))
	d := &protocol.DatabaseRun{
		SourceID: "app", Engine: "sqlite", Operation: "backup",
		SQLite: filepath.Join(t.TempDir(), "app.db"), Archive: filepath.Join(t.TempDir(), "backup.db"),
	}
	job, _, err := svc.Submit(context.Background(), Spec{
		Kind: KindDatabaseDump, Target: "app", Priority: PriorityManual, Database: d,
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	var got protocol.DatabaseRun
	if err := json.Unmarshal([]byte(job.SpecJSON), &got); err != nil {
		t.Fatalf("spec json: %v", err)
	}
	if got.Archive != d.Archive || got.Operation != "backup" {
		t.Fatalf("persisted database = %+v", got)
	}
}
