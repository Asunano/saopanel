package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"saopanel/internal/core/store"
)

// openNodeAuditDB is the real path: store.OpenNode applies the node migrations,
// so the test would fail if migrations/node stopped creating audit_logs in the
// shape this sink writes.
func openNodeAuditDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.OpenNode(context.Background(), filepath.Join(t.TempDir(), "node.db"))
	if err != nil {
		t.Fatalf("open node db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db.SQL()
}

func newTestNodeSink(t *testing.T, db *sql.DB, now time.Time) *NodeSink {
	t.Helper()
	sink, err := NewNodeSink(NodeOptions{
		DB: db, NodeID: "node-1", ClientID: "local", Now: func() time.Time { return now },
		Logger: testSilentLogger(),
	})
	if err != nil {
		t.Fatalf("new node sink: %v", err)
	}
	return sink
}

// testSilentLogger keeps expected error paths (dropped queue, failed insert)
// from spraying the test output; assertions read the counters instead.
func testSilentLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

type nodeRow struct {
	id                                           int64
	ts, actor, clientID, nodeID, event           string
	target, approvalJTI, requestID, detail, prev string
	hash                                         string
}

func readNodeRows(t *testing.T, db *sql.DB) []nodeRow {
	t.Helper()
	rows, err := db.Query(`SELECT id, ts, actor, client_id, node_id, event, target,
		approval_jti, request_id, detail_json, prev_hash, hash FROM audit_logs ORDER BY id`)
	if err != nil {
		t.Fatalf("query audit_logs: %v", err)
	}
	defer rows.Close()
	var out []nodeRow
	for rows.Next() {
		var r nodeRow
		if err := rows.Scan(&r.id, &r.ts, &r.actor, &r.clientID, &r.nodeID, &r.event,
			&r.target, &r.approvalJTI, &r.requestID, &r.detail, &r.prev, &r.hash); err != nil {
			t.Fatalf("scan audit_logs: %v", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate audit_logs: %v", err)
	}
	return out
}

// assertNodeChain walks rows in id order and recomputes each hash. It assumes
// the row's target came from Path, which is true for the events used here.
func assertNodeChain(t *testing.T, rows []nodeRow, nodeID, clientID string) {
	t.Helper()
	prev := ""
	for _, r := range rows {
		if r.prev != prev {
			t.Fatalf("row %d prev_hash = %q, want %q", r.id, r.prev, prev)
		}
		ev := Event{TS: mustParse(r.ts), Actor: r.actor, Event: r.event, Path: r.target,
			ApprovalJTI: r.approvalJTI, RequestID: r.requestID}
		if got := nodeChainHash(prev, ev, clientID, nodeID, r.detail); got != r.hash {
			t.Fatalf("row %d hash = %q, want %q", r.id, r.hash, got)
		}
		prev = r.hash
	}
}

func TestNodeSinkWritesHashChainAndRedacts(t *testing.T) {
	db := openNodeAuditDB(t)
	ts := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)
	sink := newTestNodeSink(t, db, ts)
	ctx := context.Background()
	sink.Start(ctx)
	sink.Emit(ctx, Event{Actor: "local", Event: "files.write", Path: "/etc/hosts",
		Extra: map[string]any{"password": "hunter2", "bytes": 12}})
	sink.Emit(ctx, Event{Actor: "local", Event: "files.read", Path: "/etc/passwd"})
	sink.Close()

	rows := readNodeRows(t, db)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2: %+v", len(rows), rows)
	}
	first, second := rows[0], rows[1]
	if first.ts != ts.Format(tsLayout) {
		t.Fatalf("ts = %q, want %q", first.ts, ts.Format(tsLayout))
	}
	if first.actor != "local" || first.clientID != "local" || first.nodeID != "node-1" {
		t.Fatalf("identity = actor %q client %q node %q", first.actor, first.clientID, first.nodeID)
	}
	if first.target != "/etc/hosts" || first.event != "files.write" {
		t.Fatalf("row = %+v", first)
	}
	if second.prev != first.hash {
		t.Fatalf("second.prev = %q, want first.hash %q", second.prev, first.hash)
	}
	var detail map[string]any
	if err := json.Unmarshal([]byte(first.detail), &detail); err != nil {
		t.Fatalf("detail json: %v", err)
	}
	if detail["password"] != "***" {
		t.Fatalf("password not redacted: %v", detail)
	}
	if detail["bytes"] != float64(12) {
		t.Fatalf("bytes lost: %v", detail)
	}
	assertNodeChain(t, rows, "node-1", "local")
	if got := sink.Written(); got != 2 {
		t.Fatalf("written = %d, want 2", got)
	}
	if got := sink.Failed(); got != 0 {
		t.Fatalf("failed = %d, want 0", got)
	}
	if got := sink.Dropped(); got != 0 {
		t.Fatalf("dropped = %d, want 0", got)
	}
}

func TestNodeSinkFillsTSAndFallsBackToTool(t *testing.T) {
	db := openNodeAuditDB(t)
	ts := time.Date(2026, 5, 6, 7, 8, 9, 0, time.FixedZone("CST", 8*3600))
	sink := newTestNodeSink(t, db, ts)
	ctx := context.Background()
	sink.Start(ctx)
	sink.Emit(ctx, Event{Event: "service.restart", Tool: "service_restart"})
	sink.Close()

	rows := readNodeRows(t, db)
	if len(rows) != 1 {
		t.Fatalf("rows = %d", len(rows))
	}
	if rows[0].ts != ts.UTC().Format(tsLayout) {
		t.Fatalf("ts = %q, want UTC %q", rows[0].ts, ts.UTC().Format(tsLayout))
	}
	if rows[0].target != "service_restart" {
		t.Fatalf("target = %q, want the tool name", rows[0].target)
	}
	if want := nodeChainHash("", Event{TS: ts.UTC(), Event: "service.restart", Tool: "service_restart"},
		"local", "node-1", rows[0].detail); rows[0].hash != want {
		t.Fatalf("hash = %q, want %q", rows[0].hash, want)
	}
}

// TestNodeSinkWritesApprovalJTIAndRequestID pins the two columns 0003 adds: the
// jti of the token a write spent and the request id it came in on. Both are
// columns, so detail_json must not repeat them, and a row that recorded neither
// (a read, or a write that needed no approval) keeps them empty rather than
// inventing a link.
func TestNodeSinkWritesApprovalJTIAndRequestID(t *testing.T) {
	db := openNodeAuditDB(t)
	sink := newTestNodeSink(t, db, time.Unix(1, 0))
	ctx := context.Background()
	sink.Start(ctx)
	sink.Emit(ctx, Event{Actor: "local", Event: "api.write", Path: "/v1/files/content",
		ApprovalJTI: "jti_abc123", RequestID: "req_1",
		Extra: map[string]any{"method": "PUT", "status": 200}})
	sink.Emit(ctx, Event{Actor: "local", Event: "files.read", Path: "/etc/passwd"})
	sink.Close()

	rows := readNodeRows(t, db)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2: %+v", len(rows), rows)
	}
	write, read := rows[0], rows[1]
	if write.approvalJTI != "jti_abc123" || write.requestID != "req_1" {
		t.Fatalf("approved write columns = jti %q request %q, want jti_abc123/req_1",
			write.approvalJTI, write.requestID)
	}
	if read.approvalJTI != "" || read.requestID != "" {
		t.Fatalf("read row = jti %q request %q, want both empty",
			read.approvalJTI, read.requestID)
	}

	// One place per fact: the columns own these two fields, the detail blob does
	// not repeat them.
	var detail map[string]any
	if err := json.Unmarshal([]byte(write.detail), &detail); err != nil {
		t.Fatalf("detail json: %v", err)
	}
	for _, key := range []string{"approval_jti", "request_id"} {
		if _, ok := detail[key]; ok {
			t.Fatalf("%s duplicated in detail_json: %v", key, detail)
		}
	}
	if detail["status"] != float64(200) {
		t.Fatalf("detail lost the row's own extras: %v", detail)
	}
	assertNodeChain(t, rows, "node-1", "local")

	// The jti is covered by the hash: rewriting the column alone breaks the walk,
	// which is what makes the link to approval_consumed tamper-evident.
	forged := Event{TS: mustParse(write.ts), Actor: write.actor, Event: write.event,
		Path: write.target, ApprovalJTI: "jti_forged", RequestID: write.requestID}
	if nodeChainHash(read.hash, forged, "local", "node-1", write.detail) == write.hash {
		t.Fatal("the approval_jti column is outside the hash")
	}
}

func TestNodeSinkContinuesChainAfterRestart(t *testing.T) {
	db := openNodeAuditDB(t)
	ctx := context.Background()

	first := newTestNodeSink(t, db, time.Unix(1, 0))
	first.Start(ctx)
	first.Emit(ctx, Event{Actor: "local", Event: "agent.start", Path: "/"})
	first.Close()

	second := newTestNodeSink(t, db, time.Unix(2, 0))
	rows := readNodeRows(t, db)
	if len(rows) != 1 {
		t.Fatalf("rows after first sink = %d", len(rows))
	}
	if second.prev != rows[0].hash {
		t.Fatalf("restarted sink prev = %q, want %q", second.prev, rows[0].hash)
	}
	second.Start(ctx)
	second.Emit(ctx, Event{Actor: "local", Event: "agent.hello", Path: "/"})
	second.Close()

	rows = readNodeRows(t, db)
	if len(rows) != 2 {
		t.Fatalf("rows after restart = %d, want 2", len(rows))
	}
	if rows[1].prev != rows[0].hash {
		t.Fatalf("chain not continued: %q != %q", rows[1].prev, rows[0].hash)
	}
	assertNodeChain(t, rows, "node-1", "local")
}

func TestNodeSinkConcurrentEmitKeepsChain(t *testing.T) {
	db := openNodeAuditDB(t)
	ts := time.Unix(1700000000, 0).UTC()
	sink := newTestNodeSink(t, db, ts)
	ctx := context.Background()
	sink.Start(ctx)

	const n = 100
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sink.Emit(ctx, Event{Actor: "local", Event: "files.write", Path: fmt.Sprintf("/f/%d", i)})
		}(i)
	}
	wg.Wait()
	sink.Close()

	rows := readNodeRows(t, db)
	if len(rows) != n {
		t.Fatalf("rows = %d, want %d (dropped %d, failed %d)",
			len(rows), n, sink.Dropped(), sink.Failed())
	}
	if sink.Written() != n || sink.Failed() != 0 {
		t.Fatalf("written=%d failed=%d", sink.Written(), sink.Failed())
	}
	assertNodeChain(t, rows, "node-1", "local")
}

func TestNodeSinkDropsWhenQueueFull(t *testing.T) {
	db := openNodeAuditDB(t)
	sink, err := NewNodeSink(NodeOptions{
		DB: db, NodeID: "node-1", ClientID: "local",
		Logger: testSilentLogger(), Queue: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		sink.Emit(ctx, Event{Event: "files.write", Path: "/"})
	}
	if got := sink.Dropped(); got != 2 {
		t.Fatalf("dropped = %d, want 2", got)
	}
	// Close without Start must still write what the queue accepted.
	sink.Close()
	if rows := readNodeRows(t, db); len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
}

func TestNodeSinkSurvivesInsertFailure(t *testing.T) {
	db := openNodeAuditDB(t)
	sink := newTestNodeSink(t, db, time.Unix(1, 0))
	if _, err := db.Exec(`DROP TABLE audit_logs`); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	ctx := context.Background()
	sink.Start(ctx)
	sink.Emit(ctx, Event{Event: "files.write", Path: "/"})
	sink.Close()

	if got := sink.Failed(); got != 1 {
		t.Fatalf("failed = %d, want 1", got)
	}
	if got := sink.Written(); got != 0 {
		t.Fatalf("written = %d, want 0", got)
	}
}

func TestNodeChainHashCoversEveryField(t *testing.T) {
	base := Event{
		TS: time.Unix(1700000000, 5).UTC(), Actor: "admin", Event: "files.write",
		Module: "files", Tool: "files_write", Path: "/srv/a", SHA256: "abc",
		ApprovalID: "ap_1", ApprovalJTI: "jti_1", RequestID: "req_1",
		SessionID: "sess_1", Model: "m1", Tokens: 7,
	}
	const detail = `{"k":1}`
	digest := nodeChainHash("prev", base, "local", "node-1", detail)
	if again := nodeChainHash("prev", base, "local", "node-1", detail); again != digest {
		t.Fatalf("hash is not deterministic: %q != %q", again, digest)
	}
	mutations := []struct {
		name string
		got  string
	}{
		{"prev", nodeChainHash("other", base, "local", "node-1", detail)},
		{"client_id", nodeChainHash("prev", base, "panel-2", "node-1", detail)},
		{"node_id", nodeChainHash("prev", base, "local", "node-2", detail)},
		{"detail", nodeChainHash("prev", base, "local", "node-1", `{"k":2}`)},
	}
	events := []struct {
		name string
		ev   Event
	}{
		{"ts", func() Event { e := base; e.TS = e.TS.Add(time.Nanosecond); return e }()},
		{"actor", func() Event { e := base; e.Actor = "other"; return e }()},
		{"event", func() Event { e := base; e.Event = "files.read"; return e }()},
		{"module", func() Event { e := base; e.Module = "site"; return e }()},
		{"tool", func() Event { e := base; e.Tool = "files_read"; return e }()},
		{"path", func() Event { e := base; e.Path = "/srv/b"; return e }()},
		{"sha256", func() Event { e := base; e.SHA256 = "def"; return e }()},
		{"approval_id", func() Event { e := base; e.ApprovalID = "ap_2"; return e }()},
		{"approval_jti", func() Event { e := base; e.ApprovalJTI = "jti_2"; return e }()},
		{"request_id", func() Event { e := base; e.RequestID = "req_2"; return e }()},
		{"session_id", func() Event { e := base; e.SessionID = "sess_2"; return e }()},
		{"model", func() Event { e := base; e.Model = "m2"; return e }()},
		{"tokens", func() Event { e := base; e.Tokens = 8; return e }()},
	}
	for _, m := range mutations {
		if m.got == digest {
			t.Errorf("%s does not change the hash", m.name)
		}
	}
	for _, m := range events {
		if got := nodeChainHash("prev", m.ev, "local", "node-1", detail); got == digest {
			t.Errorf("%s does not change the hash", m.name)
		}
	}
}
