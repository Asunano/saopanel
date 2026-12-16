package agentcore

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/agentapi"
)

// logAnalyticsFixture writes one site log and returns its registered source id.
func logAnalyticsFixture(t *testing.T, name, body string) (*fileFixture, string) {
	t.Helper()
	fx := newFileFixture(t)
	writeFixture(t, filepath.Join(fx.root, "log", "sites", name), body, 0o644)
	return fx, "site:" + name
}

func counterCounts(rows []agentapi.LogCounter) map[string]int {
	out := make(map[string]int, len(rows))
	for _, row := range rows {
		out[row.Value] = row.Count
	}
	return out
}

const accessLogBody = "" +
	"1.1.1.1 - - [01/Jan/2026:10:00:00 +0000] \"GET /a?x=1 HTTP/1.1\" 200 100 \"-\" \"UA-A\"\n" +
	"1.1.1.2 - - [01/Jan/2026:10:15:00 +0000] \"GET /a HTTP/1.1\" 200 50 \"https://ref\" \"UA-B\"\n" +
	"1.1.1.1 - - [01/Jan/2026:11:00:00 +0000] \"POST /b HTTP/1.1\" 404 10 \"-\" \"UA-A\"\n" +
	"2.2.2.2 - - [01/Jan/2026:11:05:00 +0000] \"GET /c HTTP/1.1\" 500 20 \"-\" \"UA-C\"\n" +
	"this line is not a combined access line\n" +
	"\n"

func TestLogSummaryAccessCounts(t *testing.T) {
	fx, id := logAnalyticsFixture(t, "access.log", accessLogBody)
	rec := apiGet(t, fx.s, apiPathLogsSummary, logQuery(id))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	sum := dataAs[agentapi.LogSummary](t, envelopeOf(t, rec))
	if sum.Source != id || sum.Window != logSummaryDefaultWindow || sum.Lines != 6 {
		t.Fatalf("summary header = %+v", sum)
	}
	if sum.Status["200"] != 2 || sum.Status["404"] != 1 || sum.Status["500"] != 1 {
		t.Fatalf("status = %v", sum.Status)
	}
	if got := counterCounts(sum.TopURLs); got["/a"] != 2 || got["/b"] != 1 || got["/c"] != 1 {
		t.Fatalf("top_urls = %+v", sum.TopURLs)
	}
	if got := counterCounts(sum.TopIPs); got["1.1.1.1"] != 2 || got["1.1.1.2"] != 1 {
		t.Fatalf("top_ips = %+v", sum.TopIPs)
	}
	if got := counterCounts(sum.UserAgents); got["UA-A"] != 2 || got["UA-B"] != 1 {
		t.Fatalf("user_agents = %+v", sum.UserAgents)
	}
	if len(sum.Hours) != 2 ||
		sum.Hours[0].Hour != "2026-01-01T10:00Z" || sum.Hours[0].Requests != 2 ||
		sum.Hours[0].Bytes != 150 || sum.Hours[1].Hour != "2026-01-01T11:00Z" {
		t.Fatalf("hours = %+v", sum.Hours)
	}
	if strings.Contains(rec.Body.String(), fx.root) {
		t.Fatalf("summary leaks the data root: %s", rec.Body)
	}
}

func TestLogSummaryWindowIsEchoed(t *testing.T) {
	fx, id := logAnalyticsFixture(t, "window.log", accessLogBody)
	cases := []struct {
		raw  string
		want int64
	}{
		{"", logSummaryDefaultWindow},
		{"0", logSummaryDefaultWindow},
		{"-5", logSummaryDefaultWindow},
		{"1234", 1234},
		{"999999999", logSummaryMaxWindow},
	}
	for _, tc := range cases {
		q := logQuery(id)
		q.Set("window", tc.raw)
		rec := apiGet(t, fx.s, apiPathLogsSummary, q)
		if rec.Code != http.StatusOK {
			t.Fatalf("window %q: status = %d (%s)", tc.raw, rec.Code, rec.Body)
		}
		if sum := dataAs[agentapi.LogSummary](t, envelopeOf(t, rec)); sum.Window != tc.want {
			t.Fatalf("window %q = %d, want %d", tc.raw, sum.Window, tc.want)
		}
	}
}

func TestLogSummaryTopIsBounded(t *testing.T) {
	var body strings.Builder
	for i := 0; i < 25; i++ {
		fmt.Fprintf(&body, "10.0.0.1 - - [01/Jan/2026:10:00:00 +0000] "+
			"\"GET /p%02d HTTP/1.1\" 200 1 \"-\" \"UA\"\n", i)
	}
	fx, id := logAnalyticsFixture(t, "top.log", body.String())
	rec := apiGet(t, fx.s, apiPathLogsSummary, logQuery(id))
	sum := dataAs[agentapi.LogSummary](t, envelopeOf(t, rec))
	if len(sum.TopURLs) != logSummaryTopN {
		t.Fatalf("top_urls rows = %d, want %d", len(sum.TopURLs), logSummaryTopN)
	}
	if sum.TopURLs[0].Value != "/p00" || sum.TopURLs[0].Count != 1 {
		t.Fatalf("top_urls[0] = %+v", sum.TopURLs[0])
	}
}

func TestLogSummaryReadsBoundedTail(t *testing.T) {
	var body strings.Builder
	for i := 0; i < logTailMaxLines+500; i++ {
		fmt.Fprintf(&body, "10.0.0.1 - - [01/Jan/2026:10:00:00 +0000] "+
			"\"GET /p%d HTTP/1.1\" 200 1 \"-\" \"UA\"\n", i)
	}
	fx, id := logAnalyticsFixture(t, "large.log", body.String())
	sum := dataAs[agentapi.LogSummary](t, envelopeOf(t,
		apiGet(t, fx.s, apiPathLogsSummary, logQuery(id))))
	if sum.Lines != logTailMaxLines {
		t.Fatalf("lines = %d, want %d", sum.Lines, logTailMaxLines)
	}
}

func TestLogErrorsBucketsOnlyErrorWarnings(t *testing.T) {
	body := strings.Join([]string{
		`2026-01-01T00:00:00Z level=INFO msg=ok`,
		`2026-01-01T00:00:01Z level=ERROR msg="upstream failed" upstream=10.0.0.1 code=502`,
		`2026-01-01T00:00:02Z level=ERROR msg="upstream failed" upstream=10.0.0.2 code=504`,
		`2026-01-01T00:00:03Z level=WARN msg="slow request" took=1.2s`,
		`2026/01/01 00:00:04 [error] 123#0: *456 connect() failed`,
		`2026/01/01 00:00:05 [warn] 124#0: *457 upstream timeout`,
		`2026/01/01 00:00:06 [info] 125#0: *458 healthy`,
		`level=DEBUG msg=noise`,
	}, "\n") + "\n"
	fx, id := logAnalyticsFixture(t, "errors.log", body)
	rec := apiGet(t, fx.s, apiPathLogsErrors, logQuery(id))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	out := dataAs[agentapi.LogErrorBuckets](t, envelopeOf(t, rec))
	if out.Source != id || len(out.Buckets) != 4 {
		t.Fatalf("buckets = %+v", out.Buckets)
	}
	total := 0
	var merged *agentapi.LogErrorBucket
	for i := range out.Buckets {
		total += out.Buckets[i].Count
		if strings.Contains(out.Buckets[i].Sample, "upstream failed") {
			merged = &out.Buckets[i]
		}
	}
	if total != 5 || merged == nil || merged.Count != 2 {
		t.Fatalf("total = %d, merged = %+v", total, merged)
	}
	if !strings.Contains(merged.Fingerprint, "upstream=<n>.<n>.<n>.<n>") {
		t.Fatalf("fingerprint did not normalise the address: %q", merged.Fingerprint)
	}
	if strings.Contains(rec.Body.String(), "level=INFO") ||
		strings.Contains(rec.Body.String(), "level=DEBUG") {
		t.Fatalf("non-error lines reached the buckets: %s", rec.Body)
	}
}

func TestLogErrorsTailLines(t *testing.T) {
	body := "level=INFO msg=ok\nlevel=ERROR msg=first\nlevel=WARN msg=second\n"
	fx, id := logAnalyticsFixture(t, "tail-errors.log", body)
	q := logQuery(id)
	q.Set("lines", "2")
	out := dataAs[agentapi.LogErrorBuckets](t, envelopeOf(t,
		apiGet(t, fx.s, apiPathLogsErrors, q)))
	if len(out.Buckets) != 2 {
		t.Fatalf("buckets = %+v, want the two tail lines", out.Buckets)
	}
}

func TestLogErrorsTopIsBounded(t *testing.T) {
	var body strings.Builder
	for i := 0; i < 25; i++ {
		fmt.Fprintf(&body, "2026-01-01T00:00:00Z level=ERROR msg=\"err-%c\"\n", 'a'+i)
	}
	fx, id := logAnalyticsFixture(t, "top-errors.log", body.String())
	out := dataAs[agentapi.LogErrorBuckets](t, envelopeOf(t,
		apiGet(t, fx.s, apiPathLogsErrors, logQuery(id))))
	if len(out.Buckets) != logErrorTopN {
		t.Fatalf("buckets = %d, want %d", len(out.Buckets), logErrorTopN)
	}
}

func TestLogAnalyticsWireFields(t *testing.T) {
	fx, id := logAnalyticsFixture(t, "wire.log", accessLogBody+
		`2026-01-01T00:00:00Z level=ERROR msg="wire check"`+"\n")
	rec := apiGet(t, fx.s, apiPathLogsSummary, logQuery(id))
	for _, key := range []string{
		`"source"`, `"window"`, `"lines"`, `"status"`, `"top_urls"`,
		`"top_ips"`, `"hours"`, `"user_agents"`,
	} {
		if !strings.Contains(rec.Body.String(), key) {
			t.Fatalf("summary body is missing %s: %s", key, rec.Body)
		}
	}
	rec = apiGet(t, fx.s, apiPathLogsErrors, logQuery(id))
	for _, key := range []string{`"source"`, `"buckets"`, `"fingerprint"`, `"count"`, `"sample"`} {
		if !strings.Contains(rec.Body.String(), key) {
			t.Fatalf("errors body is missing %s: %s", key, rec.Body)
		}
	}
}

func TestLogAnalyticsUnknownSource(t *testing.T) {
	fx := newFileFixture(t)
	for _, path := range []string{apiPathLogsSummary, apiPathLogsErrors} {
		for _, id := range []string{"", "site:nope.log", "app:../../etc/passwd"} {
			rec := apiGet(t, fx.s, path, logQuery(id))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s source %q: status = %d, want 404", path, id, rec.Code)
			}
			if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "log_source_not_found" {
				t.Fatalf("%s source %q: envelope = %+v", path, id, env)
			}
		}
	}
}

func TestLogAnalyticsAuthAndMethod(t *testing.T) {
	fx := newFileFixture(t)
	for _, path := range []string{apiPathLogsSummary, apiPathLogsErrors} {
		if rec := apiDo(t, fx.s, http.MethodGet, path, "", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s unauthenticated status = %d, want 401", path, rec.Code)
		}
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
			rec := apiDo(t, fx.s, method, path+"?source=site%3Asite.log", apiTestToken, "")
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("%s %s: status = %d, want 405", method, path, rec.Code)
			}
			if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "method_not_allowed" {
				t.Fatalf("%s %s: envelope = %+v", method, path, env)
			}
		}
	}
}
