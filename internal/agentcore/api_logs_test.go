package agentcore

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/agentapi"
)

func logQuery(source string) url.Values { return url.Values{"source": {source}} }

func TestLogSourcesRegisteredOnly(t *testing.T) {
	fx := newFileFixture(t)
	rec := apiGet(t, fx.s, apiPathLogsSources, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	srcs := dataAs[agentapi.LogSources](t, envelopeOf(t, rec))
	if len(srcs.Sources) != 2 {
		t.Fatalf("sources = %+v, want site + app", srcs.Sources)
	}
	want := map[string]string{
		"site:site.log": "site.log",
		"app:app.log":   "app.log",
	}
	for i, src := range srcs.Sources {
		if i > 0 && srcs.Sources[i-1].ID > src.ID {
			t.Fatalf("sources are not sorted by id: %+v", srcs.Sources)
		}
		if src.Kind != "file" || want[src.ID] != src.Title {
			t.Fatalf("source = %+v", src)
		}
		delete(want, src.ID)
	}
	if len(want) != 0 {
		t.Fatalf("missing sources: %v", want)
	}
	if strings.Contains(rec.Body.String(), fx.root) {
		t.Fatalf("sources response leaks the data root: %s", rec.Body)
	}
}

// writeSiteLogFixture adds the site log names the classification test reads:
// access, error, plain, a dot name, and a symlink with a valid-looking name.
// The symlink is best-effort; the absent id is asserted either way.
func writeSiteLogFixture(t *testing.T) *fileFixture {
	t.Helper()
	fx := newFileFixture(t)
	dir := filepath.Join(fx.root, "log", "sites")
	writeFixture(t, filepath.Join(dir, "s1.access.log"), "GET / 200\n", 0o644)
	writeFixture(t, filepath.Join(dir, "s1.error.log"), "upstream timeout\n", 0o644)
	writeFixture(t, filepath.Join(dir, "plain.log"), "plain\n", 0o644)
	writeFixture(t, filepath.Join(dir, ".hidden.access.log"), "hidden\n", 0o600)
	_ = os.Symlink(filepath.Join(dir, "s1.access.log"), filepath.Join(dir, "link.access.log"))
	return fx
}

func logSourcesByID(sources []agentapi.LogSource) map[string]agentapi.LogSource {
	out := make(map[string]agentapi.LogSource, len(sources))
	for _, src := range sources {
		out[src.ID] = src
	}
	return out
}

// logSourcesBySite is the filter the site log page applies: keep the sources
// whose site_id is the page's site, and key them by id for the stream check.
func logSourcesBySite(sources []agentapi.LogSource, siteID string) map[string]string {
	out := make(map[string]string)
	for _, src := range sources {
		if src.SiteID == siteID {
			out[src.ID] = src.Stream
		}
	}
	return out
}

// TestLogSourcesSiteIDAndStream: a site log name is the only place the site id
// and stream come from, and the site log page keeps the sources it can filter
// by site_id. A name that encodes neither (plain.log) and every app log stay
// unattributed, and the dot/symlink skip still holds.
func TestLogSourcesSiteIDAndStream(t *testing.T) {
	fx := writeSiteLogFixture(t)
	rec := apiGet(t, fx.s, apiPathLogsSources, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	srcs := dataAs[agentapi.LogSources](t, envelopeOf(t, rec))
	byID := logSourcesByID(srcs.Sources)
	want := map[string]struct{ siteID, stream string }{
		"site:s1.access.log": {"s1", "access"},
		"site:s1.error.log":  {"s1", "error"},
		"site:plain.log":     {"", ""},
		"app:app.log":        {"", ""},
	}
	for id, wantSrc := range want {
		src, ok := byID[id]
		if !ok {
			t.Fatalf("missing source %q in %+v", id, srcs.Sources)
		}
		if src.Kind != "file" || src.SiteID != wantSrc.siteID || src.Stream != wantSrc.stream {
			t.Fatalf("source %q = %+v, want site_id=%q stream=%q kind=file",
				id, src, wantSrc.siteID, wantSrc.stream)
		}
	}
	bySite := logSourcesBySite(srcs.Sources, "s1")
	if len(bySite) != 2 || bySite["site:s1.access.log"] != "access" || bySite["site:s1.error.log"] != "error" {
		t.Fatalf("sources filtered by site_id=s1 = %v, want the access and error log", bySite)
	}
	for _, id := range []string{"site:.hidden.access.log", "site:link.access.log"} {
		if _, ok := byID[id]; ok {
			t.Fatalf("source %q should not be registered: %+v", id, byID[id])
		}
	}
	body := rec.Body.String()
	for _, field := range []string{`"site_id":"s1"`, `"stream":"access"`, `"stream":"error"`} {
		if !strings.Contains(body, field) {
			t.Fatalf("sources JSON is missing %s: %s", field, body)
		}
	}
	if strings.Contains(body, fx.root) {
		t.Fatalf("sources response leaks the data root: %s", body)
	}

	rec = apiGet(t, fx.s, apiPathLogsTail, logQuery("site:s1.access.log"))
	if rec.Code != http.StatusOK {
		t.Fatalf("tail of site:s1.access.log: status = %d (%s)", rec.Code, rec.Body)
	}
	if tail := dataAs[agentapi.LogTail](t, envelopeOf(t, rec)); tail.Source != "site:s1.access.log" || tail.Count != 1 {
		t.Fatalf("tail = %+v", tail)
	}
}

func TestLogTailBounded(t *testing.T) {
	fx := newFileFixture(t)
	const body = "one\ntwo\nthree\n"

	q := logQuery("site:site.log")
	q.Set("lines", "2")
	rec := apiGet(t, fx.s, apiPathLogsTail, q)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	tail := dataAs[agentapi.LogTail](t, envelopeOf(t, rec))
	if tail.Source != "site:site.log" || tail.Count != 2 || len(tail.Lines) != 2 {
		t.Fatalf("tail = %+v", tail)
	}
	if tail.Lines[0] != "two" || tail.Lines[1] != "three" {
		t.Fatalf("lines = %v, want [two three]", tail.Lines)
	}
	if tail.Size != int64(len(body)) {
		t.Fatalf("size = %d, want %d", tail.Size, len(body))
	}
	if strings.Contains(rec.Body.String(), fx.root) {
		t.Fatalf("tail response leaks the data root: %s", rec.Body)
	}

	rec = apiGet(t, fx.s, apiPathLogsTail, logQuery("site:site.log"))
	if tail := dataAs[agentapi.LogTail](t, envelopeOf(t, rec)); tail.Count != 3 {
		t.Fatalf("default tail count = %d, want 3", tail.Count)
	}
	q.Set("lines", "999999")
	rec = apiGet(t, fx.s, apiPathLogsTail, q)
	if tail := dataAs[agentapi.LogTail](t, envelopeOf(t, rec)); tail.Count != 3 {
		t.Fatalf("clamped tail count = %d, want 3", tail.Count)
	}
}

func TestLogQueryGrepIsCaseSensitive(t *testing.T) {
	fx := newFileFixture(t)
	writeFixture(t, filepath.Join(fx.root, "log", "sites", "case.log"),
		"Alpha\nbeta Alpha\nALPHA\nalpha\n", 0o644)

	q := logQuery("site:case.log")
	q.Set("grep", "Alpha")
	rec := apiGet(t, fx.s, apiPathLogsQuery, q)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[agentapi.LogQuery](t, envelopeOf(t, rec))
	if out.Grep != "Alpha" || out.Count != 2 || len(out.Lines) != 2 {
		t.Fatalf("query = %+v", out)
	}
	if out.Lines[0] != "Alpha" || out.Lines[1] != "beta Alpha" {
		t.Fatalf("lines = %v", out.Lines)
	}
	if strings.Contains(rec.Body.String(), fx.root) {
		t.Fatalf("query response leaks the data root: %s", rec.Body)
	}
}

func TestLogSourceNotFound(t *testing.T) {
	fx := newFileFixture(t)
	for _, id := range []string{"", "site:nope.log", "app:../../etc/passwd", "site:" + fx.root} {
		q := logQuery(id)
		rec := apiGet(t, fx.s, apiPathLogsTail, q)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("source %q: status = %d, want 404", id, rec.Code)
		}
		if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "log_source_not_found" {
			t.Fatalf("source %q: envelope = %+v", id, env)
		}
		if strings.Contains(rec.Body.String(), fx.root) {
			t.Fatalf("source %q: response leaks the data root: %s", id, rec.Body)
		}
	}
}

func TestLogTailDisappearedSource(t *testing.T) {
	fx := newFileFixture(t)
	if err := os.Remove(filepath.Join(fx.root, "log", "sites", "site.log")); err != nil {
		t.Fatal(err)
	}
	rec := apiGet(t, fx.s, apiPathLogsTail, logQuery("site:site.log"))
	if rec.Code != http.StatusNotFound || envelopeOf(t, rec).Error.Code != "log_source_not_found" {
		t.Fatalf("disappeared source: status = %d body=%s", rec.Code, rec.Body)
	}
}

func TestLogSourcesEmptyIsArray(t *testing.T) {
	root := t.TempDir()
	s := newRootedAPIServer(t, root)
	rec := apiGet(t, s, apiPathLogsSources, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	srcs := dataAs[agentapi.LogSources](t, envelopeOf(t, rec))
	if srcs.Sources == nil || len(srcs.Sources) != 0 {
		t.Fatalf("sources = %#v, want an empty array", srcs.Sources)
	}
}

func TestLogAPIFailClosedWithoutRoot(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiDo(t, s, http.MethodGet, apiPathLogsSources, apiTestToken, "")
	if rec.Code != http.StatusServiceUnavailable || envelopeOf(t, rec).Error.Code != "unavailable" {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body)
	}
}

func TestLogAPIAuthAndMethod(t *testing.T) {
	fx := newFileFixture(t)
	if rec := apiDo(t, fx.s, http.MethodGet, apiPathLogsSources, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", rec.Code)
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		rec := apiDo(t, fx.s, method, apiPathLogsTail+"?source=site%3Asite.log", apiTestToken, "")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: status = %d, want 405", method, rec.Code)
		}
		if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "method_not_allowed" {
			t.Fatalf("%s: envelope = %+v", method, env)
		}
	}
}
