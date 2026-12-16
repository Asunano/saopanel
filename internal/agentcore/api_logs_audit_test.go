package agentcore

// P2c-4 tests for GET /v1/logs/audit. The fixture writes real rows into a real
// agent database with plain SQL: the endpoint is a reader, so those rows are its
// only input, and the chain writer itself stays covered by internal/core/audit.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/store"
	"saopanel/pkg/agentapi"
)

// auditTestBase is the oldest fixture stamp. Every row is an offset from it, so
// a range filter is expressed as base+minutes instead of a literal date.
var auditTestBase = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// auditTestRow is one chain row the fixture inserts, oldest first.
type auditTestRow struct {
	offset time.Duration
	actor  string
	event  string
	target string
	detail string
}

// auditTestRows is the standard five-row chain. Row 1 stores a detail_json that
// is not JSON at all, so the fallback is exercised by the default fixture rather
// than by a second database.
func auditTestRows() []auditTestRow {
	return []auditTestRow{
		{0, "alice", "files.write", "/www/a", `{"path":"/www/a","bytes":3}`},
		{time.Minute, "bob", "files.delete", "/www/b", `not-json`},
		{2 * time.Minute, "alice", "files.write", "/www/c", `{"tool":"files.write"}`},
		{3 * time.Minute, "local-admin", "logs.tail", "site:site.log", `{}`},
		{4 * time.Minute, "alice", "files.chmod", "/www/d", `{"mode":"0644"}`},
	}
}

// auditFixture is a server whose only wired input is a real agent database.
type auditFixture struct {
	s    *APIServer
	db   *store.DB
	rows []auditTestRow
	ids  []int64
}

func newAuditFixture(t *testing.T) *auditFixture {
	t.Helper()
	db, err := store.OpenNode(context.Background(), filepath.Join(t.TempDir(), "state", "node.db"))
	if err != nil {
		t.Fatalf("node db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s, _ := newTestAPIServer(t, APIOptions{DB: db})
	fx := &auditFixture{s: s, db: db, rows: auditTestRows()}
	fx.seed(t)
	return fx
}

// seed inserts the rows oldest first and records the autoincrement ids, which is
// what the ORDER BY id DESC assertions compare against.
func (fx *auditFixture) seed(t *testing.T) {
	t.Helper()
	for i, row := range fx.rows {
		res, err := fx.db.SQL().ExecContext(context.Background(),
			`INSERT INTO audit_logs (ts, actor, event, target, detail_json, prev_hash, hash)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`,
			auditTestBase.Add(row.offset).Format(auditTSLayout),
			row.actor, row.event, row.target, row.detail,
			fmt.Sprintf("prev-%d", i), fmt.Sprintf("hash-%d", i))
		if err != nil {
			t.Fatalf("insert audit row %d: %v", i, err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			t.Fatalf("row %d id: %v", i, err)
		}
		fx.ids = append(fx.ids, id)
	}
}

// auditGet runs one query and decodes the envelope. A non-200 is a fixture bug,
// not a case: the failure cases go through apiGet themselves.
func auditGet(t *testing.T, fx *auditFixture, q url.Values) agentapi.AuditPage {
	t.Helper()
	rec := apiGet(t, fx.s, apiPathLogsAudit, q)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	return dataAs[agentapi.AuditPage](t, envelopeOf(t, rec))
}

// auditIDs lists the page's ids in wire order.
func auditIDs(page agentapi.AuditPage) []int64 {
	out := make([]int64, 0, len(page.Items))
	for _, row := range page.Items {
		out = append(out, row.ID)
	}
	return out
}

// auditWantIDs turns fixture row indexes (0 = oldest) into the ids the
// newest-first page must contain.
func auditWantIDs(ids []int64, rows ...int) []int64 {
	out := make([]int64, 0, len(rows))
	for i := len(ids) - 1; i >= 0; i-- {
		for _, want := range rows {
			if want == i {
				out = append(out, ids[i])
			}
		}
	}
	return out
}

// auditSameJSON compares two documents by value: dataAs round-trips the
// envelope through a map, which reorders object keys, so the decoded row cannot
// be compared byte for byte. The raw body assertion below is what pins the
// pass-through itself.
func auditSameJSON(got, want string) bool {
	var g, w any
	if json.Unmarshal([]byte(got), &g) != nil || json.Unmarshal([]byte(want), &w) != nil {
		return false
	}
	return reflect.DeepEqual(g, w)
}

func auditSameIDs(got, want []int64) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestAuditQueryNewestFirstAndDefaults(t *testing.T) {
	fx := newAuditFixture(t)
	rec := apiGet(t, fx.s, apiPathLogsAudit, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	page := dataAs[agentapi.AuditPage](t, envelopeOf(t, rec))
	if page.Total != len(fx.rows) || page.Page != 1 || page.Size != 50 {
		t.Fatalf("page = total:%d page:%d size:%d, want 5/1/50", page.Total, page.Page, page.Size)
	}
	if got, want := auditIDs(page), auditWantIDs(fx.ids, 4, 3, 2, 1, 0); !auditSameIDs(got, want) {
		t.Fatalf("ids = %v, want %v (id DESC)", got, want)
	}
	if page.RetentionDays != 90 || page.ArchiveDir != "" || len(page.Archives) != 0 {
		t.Fatalf("retention = %d archive_dir %q archives %v, want 90/\"\"/[]",
			page.RetentionDays, page.ArchiveDir, page.Archives)
	}
	// Arrays must be arrays even when empty: a null would break the page's
	// .length guards.
	body := rec.Body.String()
	for _, want := range []string{`"retention_days":90`, `"archive_dir":""`, `"archives":[]`} {
		if !strings.Contains(body, want) {
			t.Fatalf("body lacks %s: %s", want, body)
		}
	}
	if strings.Contains(body, "node.db") {
		t.Fatalf("audit response leaks the database path: %s", body)
	}
}

func TestAuditQueryFilters(t *testing.T) {
	fx := newAuditFixture(t)
	at := func(m int) string { return auditTestBase.Add(time.Duration(m) * time.Minute).Format(time.RFC3339) }
	cases := []struct {
		name string
		q    url.Values
		want []int
	}{
		{"event exact", url.Values{"event": {"files.write"}}, []int{0, 2}},
		{"actor exact", url.Values{"actor": {"alice"}}, []int{0, 2, 4}},
		{"event and actor", url.Values{"event": {"files.write"}, "actor": {"alice"}}, []int{0, 2}},
		{"unknown event", url.Values{"event": {"files.chown"}}, nil},
		{"from inclusive", url.Values{"from": {at(1)}}, []int{1, 2, 3, 4}},
		{"to inclusive", url.Values{"to": {at(3)}}, []int{0, 1, 2, 3}},
		{"window", url.Values{"from": {at(1)}, "to": {at(3)}}, []int{1, 2, 3}},
		{"event inside window", url.Values{"event": {"files.write"}, "from": {at(1)}}, []int{2}},
		{"empty window", url.Values{"from": {at(9)}, "to": {at(10)}}, nil},
		{"trimmed filter", url.Values{"actor": {"  bob  "}}, []int{1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page := auditGet(t, fx, tc.q)
			if page.Total != len(tc.want) {
				t.Fatalf("total = %d, want %d", page.Total, len(tc.want))
			}
			if got, want := auditIDs(page), auditWantIDs(fx.ids, tc.want...); !auditSameIDs(got, want) {
				t.Fatalf("ids = %v, want %v", got, want)
			}
		})
	}
}

func TestAuditQueryPagination(t *testing.T) {
	fx := newAuditFixture(t)
	all := []int{0, 1, 2, 3, 4}
	cases := []struct {
		name               string
		q                  url.Values
		wantPage, wantSize int
		want               []int
	}{
		{"first page", url.Values{"page": {"1"}, "size": {"2"}}, 1, 2, []int{4, 3}},
		{"last page", url.Values{"page": {"3"}, "size": {"2"}}, 3, 2, []int{0}},
		{"past the end", url.Values{"page": {"9"}, "size": {"2"}}, 9, 2, nil},
		{"size clamped", url.Values{"size": {"999"}}, 1, 200, all},
		{"fallbacks", url.Values{"page": {"0"}, "size": {"-4"}}, 1, 50, all},
		{"unparseable", url.Values{"page": {"abc"}, "size": {"x"}}, 1, 50, all},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page := auditGet(t, fx, tc.q)
			if page.Page != tc.wantPage || page.Size != tc.wantSize || page.Total != len(fx.rows) {
				t.Fatalf("page = %d size = %d total = %d, want %d/%d/%d",
					page.Page, page.Size, page.Total, tc.wantPage, tc.wantSize, len(fx.rows))
			}
			if got, want := auditIDs(page), auditWantIDs(fx.ids, tc.want...); !auditSameIDs(got, want) {
				t.Fatalf("ids = %v, want %v", got, want)
			}
		})
	}
	// A page past the end still answers an empty array, never null.
	rec := apiGet(t, fx.s, apiPathLogsAudit, url.Values{"page": {"9"}, "size": {"2"}})
	if !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("empty page items are not an array: %s", rec.Body)
	}
}

func TestAuditQueryDetailJSON(t *testing.T) {
	fx := newAuditFixture(t)
	rec := apiGet(t, fx.s, apiPathLogsAudit, url.Values{"event": {"files.write"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	page := dataAs[agentapi.AuditPage](t, envelopeOf(t, rec))
	byID := make(map[int64]agentapi.AuditRow, len(page.Items))
	for _, row := range page.Items {
		byID[row.ID] = row
	}
	want := map[int]string{
		0: `{"path":"/www/a","bytes":3}`,
		2: `{"tool":"files.write"}`,
	}
	for i, wantDetail := range want {
		row, ok := byID[fx.ids[i]]
		if !ok {
			t.Fatalf("row %d (id %d) missing from page", i, fx.ids[i])
		}
		if got := string(row.Detail); !auditSameJSON(got, wantDetail) {
			t.Fatalf("row %d detail = %s, want %s", i, got, wantDetail)
		}
		if row.PrevHash != fmt.Sprintf("prev-%d", i) || row.Hash != fmt.Sprintf("hash-%d", i) {
			t.Fatalf("row %d chain fields = %q/%q", i, row.PrevHash, row.Hash)
		}
	}
	// The wire body carries the object itself, not a re-encoded string.
	if !strings.Contains(rec.Body.String(), `"detail":{"path":"/www/a","bytes":3}`) {
		t.Fatalf("detail is not passed through as raw JSON: %s", rec.Body)
	}
	// A row whose detail_json is not JSON renders as an empty object.
	broken := auditGet(t, fx, url.Values{"event": {"files.delete"}})
	if len(broken.Items) != 1 || string(broken.Items[0].Detail) != `{}` {
		t.Fatalf("invalid detail_json = %+v, want detail {}", broken.Items)
	}
}

func TestAuditQueryRejectsNonRFC3339(t *testing.T) {
	fx := newAuditFixture(t)
	for _, field := range []string{"from", "to"} {
		rec := apiGet(t, fx.s, apiPathLogsAudit, url.Values{field: {"2026-12-01"}})
		err := wantAPIError(t, rec, http.StatusUnprocessableEntity, "args_invalid")
		if got, _ := err.Details["field"].(string); got != field {
			t.Fatalf("%s: details.field = %v, want %q", field, err.Details["field"], field)
		}
	}
}

func TestAuditQueryUnavailableWithoutDB(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	wantAPIError(t, apiGet(t, s, apiPathLogsAudit, nil),
		http.StatusServiceUnavailable, "audit_unavailable")
}

func TestAuditQueryMethodAndRouteGuards(t *testing.T) {
	fx := newAuditFixture(t)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		rec := apiDo(t, fx.s, method, apiPathLogsAudit, apiTestToken, "")
		wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
		if allow := rec.Header().Get("Allow"); allow != http.MethodGet {
			t.Fatalf("%s Allow = %q, want GET", method, allow)
		}
	}
	// The new route must not swallow the neighbouring 404.
	wantAPIError(t, apiGet(t, fx.s, apiPathLogsAudit+"x", nil), http.StatusNotFound, "not_found")
	// Authentication is unchanged: the route is reached only with the token.
	wantAPIError(t, apiDo(t, fx.s, http.MethodGet, apiPathLogsAudit, "", ""),
		http.StatusUnauthorized, "unauthenticated")
	// HEAD is a read, like every other GET on this surface.
	if rec := apiDo(t, fx.s, http.MethodHead, apiPathLogsAudit, apiTestToken, ""); rec.Code != http.StatusOK {
		t.Fatalf("HEAD status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
}

func TestAuditWebClientUsesV1Path(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "api", "logs.ts"))
	if err != nil {
		t.Fatalf("read web log client: %v", err)
	}
	src := string(raw)
	for _, want := range []string{
		"callV1<AuditPage>",
		"/api/v1/logs/audit",
		"query.set('from'", "query.set('to'", "query.set('event'",
		"query.set('actor'", "query.set('page'", "query.set('size'",
	} {
		if !strings.Contains(src, want) {
			t.Fatalf("web client does not use %q", want)
		}
	}
	if strings.Contains(src, "/api/logs/audit") {
		t.Fatal("web client still calls the panel's own audit path")
	}
}
