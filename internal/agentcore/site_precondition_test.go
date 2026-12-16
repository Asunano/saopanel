package agentcore

// P3b-1: the table tests of the precondition layer. The helper is not wired to
// a route yet, so every case calls it with a request the parser must judge and
// asserts the exact status, code and details the site write handlers will
// inherit. The parse table comes first because it is the one place where a
// permissive answer would silently degrade every write to last-write-wins.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseSiteIfMatch(t *testing.T) {
	cases := []struct {
		name    string
		header  string
		rv      int
		present bool
		ok      bool
	}{
		{"empty is absent", "", 0, false, false},
		{"blank is absent", "   \t ", 0, false, false},
		{"valid", `"site:blog:7"`, 7, true, true},
		{"surrounding whitespace", `  "site:blog:7"  `, 7, true, true},
		{"weak", `W/"site:blog:7"`, 0, true, false},
		{"weak lowercase", `w/"site:blog:7"`, 0, true, false},
		{"two values", `"site:blog:7", "site:blog:8"`, 0, true, false},
		{"duplicate value", `"site:blog:7", "site:blog:7"`, 0, true, false},
		{"trailing comma", `"site:blog:7",`, 0, true, false},
		{"wildcard", `*`, 0, true, false},
		{"star and value", `*, "site:blog:7"`, 0, true, false},
		{"unquoted", `site:blog:7`, 0, true, false},
		{"single quotes", `'site:blog:7'`, 0, true, false},
		{"uppercase kind", `"Site:blog:7"`, 0, true, false},
		{"uppercase id", `"site:Blog:7"`, 0, true, false},
		{"empty id", `"site::7"`, 0, true, false},
		{"id with slash", `"site:bl/og:7"`, 0, true, false},
		{"zero version", `"site:blog:0"`, 0, true, false},
		{"negative version", `"site:blog:-1"`, 0, true, false},
		{"leading zero", `"site:blog:07"`, 0, true, false},
		{"plus sign", `"site:blog:+7"`, 0, true, false},
		{"non numeric", `"site:blog:seven"`, 0, true, false},
		{"inner space", `"site:blog: 7"`, 0, true, false},
		{"trailing space inside quotes", `"site:blog:7 "`, 0, true, false},
		{"extra segment", `"site:blog:7:extra"`, 0, true, false},
		{"other kind", `"sitecert:blog:7"`, 0, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rv, present, ok := ParseSiteIfMatch(tc.header)
			if rv != tc.rv || present != tc.present || ok != tc.ok {
				t.Fatalf("ParseSiteIfMatch(%q) = (%d, %v, %v), want (%d, %v, %v)",
					tc.header, rv, present, ok, tc.rv, tc.present, tc.ok)
			}
		})
	}
}

// sitePreconditionCall runs the helper against a request with the given
// precondition headers and body expected_version, and returns its verdict and
// response.
func sitePreconditionCall(t *testing.T, id string, version int, ifMatch string,
	expected *int) (bool, *httptest.ResponseRecorder) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, apiPathSites+"/"+id, strings.NewReader("{}"))
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	req.Header.Set("X-Request-Id", "req_siteprecond1")
	rec := httptest.NewRecorder()
	allowed := RequireSitePrecondition(rec, req, SitePreconditionTarget{ID: id, Version: version},
		expected, "req_siteprecond1")
	return allowed, rec
}

func siteVersionPtr(v int) *int { return &v }

func TestRequireSitePrecondition(t *testing.T) {
	cases := []struct {
		name     string
		ifMatch  string
		expected *int
		allowed  bool
		status   int
		code     string
		reason   string
	}{
		{"missing both", "", nil, false, http.StatusPreconditionRequired, codePreconditionRequired, ""},
		{"blank header is missing", "   ", nil, false, http.StatusPreconditionRequired, codePreconditionRequired, ""},
		{"if-match current", `"site:blog:7"`, nil, true, 0, "", ""},
		{"expected_version current", "", siteVersionPtr(7), true, 0, "", ""},
		{"both current", `"site:blog:7"`, siteVersionPtr(7), true, 0, "", ""},
		{"if-match stale", `"site:blog:6"`, nil, false, http.StatusConflict, codeVersionConflict, ""},
		{"expected_version stale", "", siteVersionPtr(6), false, http.StatusConflict, codeVersionConflict, ""},
		{"both stale", `"site:blog:6"`, siteVersionPtr(6), false, http.StatusConflict, codeVersionConflict, ""},
		{"both disagree", `"site:blog:6"`, siteVersionPtr(7), false, http.StatusUnprocessableEntity, codeArgsInvalid, "expected_version_mismatch"},
		{"weak if-match", `W/"site:blog:7"`, nil, false, http.StatusUnprocessableEntity, codeArgsInvalid, "if_match_invalid"},
		{"multi if-match", `"site:blog:7", "site:blog:8"`, nil, false, http.StatusUnprocessableEntity, codeArgsInvalid, "if_match_invalid"},
		{"wildcard if-match", `*`, nil, false, http.StatusUnprocessableEntity, codeArgsInvalid, "if_match_invalid"},
		{"unquoted if-match", `site:blog:7`, nil, false, http.StatusUnprocessableEntity, codeArgsInvalid, "if_match_invalid"},
		{"other site etag", `"site:shop:7"`, nil, false, http.StatusUnprocessableEntity, codeArgsInvalid, "if_match_resource_mismatch"},
		{"zero expected_version", "", siteVersionPtr(0), false, http.StatusUnprocessableEntity, codeArgsInvalid, "expected_version_invalid"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allowed, rec := sitePreconditionCall(t, "blog", 7, tc.ifMatch, tc.expected)
			if allowed != tc.allowed {
				t.Fatalf("allowed = %v, want %v (%s)", allowed, tc.allowed, rec.Body)
			}
			if tc.allowed {
				if rec.Body.Len() != 0 || rec.Code != http.StatusOK {
					t.Fatalf("a passing precondition wrote a response: %d %s", rec.Code, rec.Body)
				}
				return
			}
			err := wantAPIError(t, rec, tc.status, tc.code)
			if tc.reason != "" && err.Details["reason"] != tc.reason {
				t.Fatalf("reason = %v, want %q", err.Details["reason"], tc.reason)
			}
			if err.Details["resource"] != "site:blog" {
				t.Fatalf("resource = %v, want site:blog", err.Details["resource"])
			}
		})
	}
}

// TestRequireSitePreconditionRejectsHeaderList keeps two field lines from
// becoming "the first one wins": RFC 7232 combines them into a list, and a list
// is exactly what §7.2 refuses. The create guard refuses one too.
func TestRequireSitePreconditionRejectsHeaderList(t *testing.T) {
	req := httptest.NewRequest(http.MethodPut, apiPathSites+"/blog", strings.NewReader("{}"))
	req.Header.Add("If-Match", `"site:blog:7"`)
	req.Header.Add("If-Match", `"site:blog:8"`)
	rec := httptest.NewRecorder()
	if RequireSitePrecondition(rec, req, SitePreconditionTarget{ID: "blog", Version: 7}, nil, "req_list1") {
		t.Fatal("two If-Match field lines were accepted")
	}
	if err := wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid); err.Details["reason"] != "if_match_invalid" {
		t.Fatalf("reason = %v, want if_match_invalid", err.Details["reason"])
	}

	create := httptest.NewRequest(http.MethodPut, apiPathSites+"/blog", strings.NewReader("{}"))
	create.Header.Add("If-None-Match", "*")
	create.Header.Add("If-None-Match", `"site:blog:7"`)
	rec = httptest.NewRecorder()
	if RequireSiteCreatePrecondition(rec, create, "blog", false, "req_list2") {
		t.Fatal("two If-None-Match field lines were accepted as a create guard")
	}
	wantAPIError(t, rec, http.StatusPreconditionRequired, codePreconditionRequired)
}

// TestRequireSitePreconditionConflictDetails pins the §5.4 conflict payload: a
// panel shows how far behind its cache is from these four fields alone.
func TestRequireSitePreconditionConflictDetails(t *testing.T) {
	allowed, rec := sitePreconditionCall(t, "blog", 7, `"site:blog:6"`, nil)
	if allowed {
		t.Fatal("a stale If-Match was allowed")
	}
	err := wantAPIError(t, rec, http.StatusConflict, codeVersionConflict)
	if err.Details["expected_version"] != float64(6) || err.Details["current_version"] != float64(7) {
		t.Fatalf("versions = %v/%v, want 6/7", err.Details["expected_version"], err.Details["current_version"])
	}
	if err.Details["current_etag"] != `"site:blog:7"` {
		t.Fatalf("current_etag = %v", err.Details["current_etag"])
	}
}

// TestRequireSitePreconditionCallerBug keeps a nil/zero target from silently
// opening the gate: a handler that forgot to read the row must fail loudly.
func TestRequireSitePreconditionCallerBug(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, apiPathSites+"/blog", nil)
	if RequireSitePrecondition(rec, req, SitePreconditionTarget{ID: "blog"}, nil, "req_bug") {
		t.Fatal("a target without a version was allowed")
	}
	wantAPIError(t, rec, http.StatusInternalServerError, "internal")
}

func siteCreateCall(t *testing.T, ifNoneMatch string, exists bool) (bool, *httptest.ResponseRecorder) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, apiPathSites+"/blog", strings.NewReader("{}"))
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	rec := httptest.NewRecorder()
	allowed := RequireSiteCreatePrecondition(rec, req, "blog", exists, "req_sitecreate1")
	return allowed, rec
}

func TestRequireSiteCreatePrecondition(t *testing.T) {
	cases := []struct {
		name        string
		ifNoneMatch string
		exists      bool
		allowed     bool
		status      int
		code        string
	}{
		{"missing guard", "", false, false, http.StatusPreconditionRequired, codePreconditionRequired},
		{"blank guard", "   ", false, false, http.StatusPreconditionRequired, codePreconditionRequired},
		{"etag guard is not a create", `"site:blog:1"`, false, false, http.StatusPreconditionRequired, codePreconditionRequired},
		{"weak star", `W/*`, false, false, http.StatusPreconditionRequired, codePreconditionRequired},
		{"star with value", `*, "site:blog:1"`, false, false, http.StatusPreconditionRequired, codePreconditionRequired},
		{"star on free id", "*", false, true, 0, ""},
		{"star with whitespace", "  *  ", false, true, 0, ""},
		{"star on taken id", "*", true, false, http.StatusConflict, codeAlreadyExists},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allowed, rec := siteCreateCall(t, tc.ifNoneMatch, tc.exists)
			if allowed != tc.allowed {
				t.Fatalf("allowed = %v, want %v (%s)", allowed, tc.allowed, rec.Body)
			}
			if tc.allowed {
				return
			}
			err := wantAPIError(t, rec, tc.status, tc.code)
			if err.Details["resource"] != "site:blog" {
				t.Fatalf("resource = %v, want site:blog", err.Details["resource"])
			}
		})
	}
}

// TestSiteDeleteConfirmTarget pins the route table §3.7 uses for confirm: the
// site id, the trash id, and nothing at all for a deeper path or another tool.
func TestSiteDeleteConfirmTarget(t *testing.T) {
	cases := []struct {
		name, tool, path, want string
		ok                     bool
	}{
		{"site", apiToolSitesDelete, apiPathSites + "/blog", "blog", true},
		{"trash", apiToolSitesDelete, apiPathSitesTrash + "/tr_9", "tr_9", true},
		{"trash shelf", apiToolSitesDelete, apiPathSitesTrash, "", false},
		{"deeper path", apiToolSitesDelete, apiPathSites + "/blog/certificates", "", false},
		{"outside the surface", apiToolSitesDelete, "/v1/files", "", false},
		{"other tool", apiToolSitesUpdate, apiPathSites + "/blog", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodDelete, tc.path, nil)
			got, ok := confirmTarget(tc.tool, req)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("confirmTarget(%q) = (%q, %v), want (%q, %v)", tc.path, got, ok, tc.want, tc.ok)
			}
		})
	}
}
