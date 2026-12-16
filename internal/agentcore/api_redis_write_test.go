package agentcore

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

func redisJSONCall(t *testing.T, s *APIServer, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return apiWriteBody(t, s, method, path, apiTestToken, []byte(body),
		map[string]string{"Content-Type": "application/json"})
}

func TestAPIRedisKeyCreateAndUpdate(t *testing.T) {
	mgr := &apiRedisManager{}
	s := newRedisTestServer(t, mgr)

	rec := redisJSONCall(t, s, http.MethodPost, apiPathRedisKeys+"?db=3",
		`{"key":"user:1","type":"string","ttl_seconds":60,"value":"line1\nline2"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("create = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[protocol.RedisKeyWriteResult](t, envelopeOf(t, rec))
	if out.Key != "user:1" || out.Type != "string" || out.TTLSeconds != 60 {
		t.Fatalf("create result = %+v", out)
	}
	if mgr.db != 3 || mgr.conn != "" || mgr.writeReq.Value == nil ||
		*mgr.writeReq.Value != "line1\nline2" {
		t.Fatalf("manager create = db %d conn %q req %+v", mgr.db, mgr.conn, mgr.writeReq)
	}

	mgr.calls = 0
	rec = redisJSONCall(t, s, http.MethodPut, apiPathRedisKeys+"?db=2&conn=remote",
		`{"key":"user:1","type":"string","ttl_seconds":0,"value":""}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("update = %d (%s)", rec.Code, rec.Body)
	}
	if mgr.db != 2 || mgr.conn != "remote" || mgr.writeReq.Value == nil || *mgr.writeReq.Value != "" {
		t.Fatalf("manager update = db %d conn %q req %+v", mgr.db, mgr.conn, mgr.writeReq)
	}
	out = dataAs[protocol.RedisKeyWriteResult](t, envelopeOf(t, rec))
	if out.Key != "user:1" || out.TTLSeconds != 0 {
		t.Fatalf("update result = %+v", out)
	}
}

func TestAPIRedisKeyWriteDecodesAllTypes(t *testing.T) {
	mgr := &apiRedisManager{}
	s := newRedisTestServer(t, mgr)
	cases := []struct{ name, body string }{
		{"hash", `{"key":"h","type":"hash","ttl_seconds":0,"hash":[{"field":"f","value":"v"}]}`},
		{"list", `{"key":"l","type":"list","ttl_seconds":0,"list":["a","b"]}`},
		{"set", `{"key":"s","type":"set","ttl_seconds":0,"set":["a"]}`},
		{"zset", `{"key":"z","type":"zset","ttl_seconds":5,"zset":[{"member":"m","score":1.5}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := redisJSONCall(t, s, http.MethodPost, apiPathRedisKeys, tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
			}
			out := dataAs[protocol.RedisKeyWriteResult](t, envelopeOf(t, rec))
			if out.Type != tc.name {
				t.Fatalf("type = %q, want %q", out.Type, tc.name)
			}
		})
	}
	if z := mgr.writeReq.ZSet; z != nil && len(*z) == 1 && (*z)[0].Score != "1.5" {
		t.Fatalf("numeric zset score = %q, want 1.5", (*z)[0].Score)
	}
}

func TestAPIRedisKeyWriteValidation(t *testing.T) {
	mgr := &apiRedisManager{}
	s := newRedisTestServer(t, mgr)
	cases := []struct {
		name, method, path, body, code string
	}{
		{"unknown field", http.MethodPost, apiPathRedisKeys,
			`{"key":"k","type":"string","value":"v","extra":1}`, protocol.CodeRedisRequestInvalid},
		{"trailing json", http.MethodPost, apiPathRedisKeys,
			`{"key":"k","type":"string","value":"v"} {}`, protocol.CodeRedisRequestInvalid},
		{"missing key", http.MethodPost, apiPathRedisKeys,
			`{"type":"string","value":"v"}`, protocol.CodeRedisKeyInvalid},
		{"bad type", http.MethodPost, apiPathRedisKeys,
			`{"key":"k","type":"json","value":"v"}`, protocol.CodeRedisRequestInvalid},
		{"stream", http.MethodPost, apiPathRedisKeys,
			`{"key":"k","type":"stream"}`, protocol.CodeRedisUnsupported},
		{"negative ttl", http.MethodPost, apiPathRedisKeys,
			`{"key":"k","type":"string","ttl_seconds":-1,"value":"v"}`, protocol.CodeRedisRequestInvalid},
		{"huge ttl", http.MethodPost, apiPathRedisKeys,
			`{"key":"k","type":"string","ttl_seconds":315360001,"value":"v"}`, protocol.CodeRedisRequestInvalid},
		{"mismatched field", http.MethodPost, apiPathRedisKeys,
			`{"key":"k","type":"string","value":"v","list":["a"]}`, protocol.CodeRedisRequestInvalid},
		{"empty hash", http.MethodPost, apiPathRedisKeys,
			`{"key":"k","type":"hash","hash":[]}`, protocol.CodeRedisRequestInvalid},
		{"missing value", http.MethodPost, apiPathRedisKeys,
			`{"key":"k","type":"string"}`, protocol.CodeRedisRequestInvalid},
		{"nul element", http.MethodPost, apiPathRedisKeys,
			`{"key":"k","type":"list","list":["a\u0000b"]}`, protocol.CodeRedisRequestInvalid},
		{"bad score", http.MethodPost, apiPathRedisKeys,
			`{"key":"k","type":"zset","zset":[{"member":"m","score":"abc"}]}`, protocol.CodeRedisRequestInvalid},
		{"invalid db", http.MethodPost, apiPathRedisKeys + "?db=256",
			`{"key":"k","type":"string","value":"v"}`, protocol.CodeRedisRequestInvalid},
		{"empty body", http.MethodPost, apiPathRedisKeys, ``, protocol.CodeRedisRequestInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr.calls = 0
			rec := redisJSONCall(t, s, tc.method, tc.path, tc.body)
			wantAPIError(t, rec, http.StatusUnprocessableEntity, tc.code)
			if mgr.calls != 0 {
				t.Fatalf("manager calls = %d", mgr.calls)
			}
		})
	}
}

func TestAPIRedisKeyWriteManagerErrors(t *testing.T) {
	cases := []struct {
		code   string
		status int
	}{
		{protocol.CodeRedisKeyExists, http.StatusConflict},
		{protocol.CodeRedisTypeMismatch, http.StatusConflict},
		{protocol.CodeRedisBusy, http.StatusConflict},
		{protocol.CodeRedisKeyNotFound, http.StatusNotFound},
		{protocol.CodeRedisConnectionNotFound, http.StatusNotFound},
		{protocol.CodeRedisBackupInvalid, http.StatusUnprocessableEntity},
		{protocol.CodeRedisBackupFailed, http.StatusBadGateway},
		{protocol.CodeRedisTimeout, http.StatusGatewayTimeout},
		{protocol.CodeRedisUnavailable, http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			mgr := &apiRedisManager{err: redisctl.Coded(tc.code, "boom")}
			s := newRedisTestServer(t, mgr)
			rec := redisJSONCall(t, s, http.MethodPut, apiPathRedisKeys,
				`{"key":"k","type":"string","value":"v"}`)
			wantAPIError(t, rec, tc.status, tc.code)
		})
	}
}

func TestAPIRedisHTTPStatusNewCodes(t *testing.T) {
	cases := map[string]int{
		protocol.CodeRedisKeyExists:          http.StatusConflict,
		protocol.CodeRedisTypeMismatch:       http.StatusConflict,
		protocol.CodeRedisBusy:               http.StatusConflict,
		protocol.CodeRedisBackupNotFound:     http.StatusNotFound,
		protocol.CodeRedisConnectionNotFound: http.StatusNotFound,
		protocol.CodeRedisConfirmInvalid:     http.StatusUnprocessableEntity,
		protocol.CodeRedisBackupInvalid:      http.StatusUnprocessableEntity,
		protocol.CodeRedisBackupFailed:       http.StatusBadGateway,
	}
	for code, want := range cases {
		if got := redisHTTPStatus(code); got != want {
			t.Fatalf("redisHTTPStatus(%q) = %d, want %d", code, got, want)
		}
	}
}

func TestAPIRedisBatchDeleteExpireFlush(t *testing.T) {
	mgr := &apiRedisManager{
		deleteResult: protocol.RedisDeleteResult{Deleted: 1, Missing: 1},
		expireResult: protocol.RedisExpireResult{Updated: 2, Missing: 0},
	}
	s := newRedisTestServer(t, mgr)

	rec := redisJSONCall(t, s, http.MethodPost, apiPathRedisKeysDelete+"?db=4",
		`{"keys":["a","b","a"],"confirm":"DELETE"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d (%s)", rec.Code, rec.Body)
	}
	del := dataAs[protocol.RedisDeleteResult](t, envelopeOf(t, rec))
	if del.Deleted != 1 || del.Missing != 1 || mgr.db != 4 ||
		strings.Join(mgr.deleteReq.Keys, ",") != "a,b" {
		t.Fatalf("delete result = %+v req = %+v db = %d", del, mgr.deleteReq, mgr.db)
	}

	rec = redisJSONCall(t, s, http.MethodPost, apiPathRedisKeysExpire+"?db=1",
		`{"keys":["a","b","a"],"ttl_seconds":0}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expire = %d (%s)", rec.Code, rec.Body)
	}
	exp := dataAs[protocol.RedisExpireResult](t, envelopeOf(t, rec))
	if exp.Updated != 2 || exp.Missing != 0 || len(mgr.expireReq.Keys) != 2 ||
		mgr.expireReq.TTLSeconds != 0 || mgr.db != 1 {
		t.Fatalf("expire result = %+v req = %+v", exp, mgr.expireReq)
	}

	rec = redisJSONCall(t, s, http.MethodPost, apiPathRedisFlush+"?db=5",
		`{"confirm":"FLUSHDB"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("flush = %d (%s)", rec.Code, rec.Body)
	}
	fl := dataAs[protocol.RedisFlushResult](t, envelopeOf(t, rec))
	if !fl.Flushed || fl.DB != 5 || mgr.flushConfirm != "FLUSHDB" || mgr.db != 5 {
		t.Fatalf("flush result = %+v req = %q db = %d", fl, mgr.flushConfirm, mgr.db)
	}
}

func TestAPIRedisDestructiveConfirmValidation(t *testing.T) {
	mgr := &apiRedisManager{}
	s := newRedisTestServer(t, mgr)
	cases := []struct{ name, path, body string }{
		{"delete missing confirm", apiPathRedisKeysDelete, `{"keys":["a"]}`},
		{"delete wrong confirm", apiPathRedisKeysDelete, `{"keys":["a"],"confirm":"delete"}`},
		{"delete confirm plus empty keys", apiPathRedisKeysDelete, `{"keys":[],"confirm":"NO"}`},
		{"flush missing confirm", apiPathRedisFlush, `{}`},
		{"flush wrong confirm", apiPathRedisFlush, `{"confirm":"FLUSHALL"}`},
		{"flush unknown field", apiPathRedisFlush, `{"confirm":"FLUSHDB","extra":1}`},
		{"expire negative ttl", apiPathRedisKeysExpire, `{"keys":["a"],"ttl_seconds":-1}`},
		{"expire too many keys", apiPathRedisKeysExpire,
			`{"keys":` + strings.Repeat(`"a",`, 100) + `"b"],"ttl_seconds":10}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr.calls = 0
			rec := redisJSONCall(t, s, http.MethodPost, tc.path, tc.body)
			code := protocol.CodeRedisConfirmInvalid
			if tc.name == "flush unknown field" || tc.name == "expire negative ttl" ||
				tc.name == "expire too many keys" {
				code = protocol.CodeRedisRequestInvalid
			}
			wantAPIError(t, rec, http.StatusUnprocessableEntity, code)
			if mgr.calls != 0 {
				t.Fatalf("manager calls = %d", mgr.calls)
			}
		})
	}
}

func TestAPIRedisKeysActionMethodDiscrimination(t *testing.T) {
	mgr := &apiRedisManager{value: protocol.RedisValue{Key: "delete", Type: "string"}}
	s := newRedisTestServer(t, mgr)
	for _, key := range []string{"delete", "expire"} {
		rec := apiGet(t, s, apiPathRedisKeys+"/"+key, nil)
		if rec.Code != http.StatusOK || mgr.valueKey != key {
			t.Fatalf("GET key %q = %d key %q", key, rec.Code, mgr.valueKey)
		}
	}
	mgr.calls = 0
	wantAPIError(t, redisJSONCall(t, s, http.MethodPut, apiPathRedisKeysDelete,
		`{"keys":["a"],"confirm":"DELETE"}`),
		http.StatusMethodNotAllowed, "method_not_allowed")
	if mgr.calls != 0 {
		t.Fatalf("rejected action reached manager: %d", mgr.calls)
	}

	notAllowed := []struct{ method, path string }{
		{http.MethodGet, apiPathRedisFlush},
		{http.MethodPost, apiPathRedisStatus},
		{http.MethodDelete, apiPathRedisKeys},
		{http.MethodDelete, apiPathRedisKeysDelete},
		{http.MethodGet, apiPathRedisKeys + "/"},
		{http.MethodPost, apiPathRedisKeys + "/delete/extra"},
		{http.MethodPost, "/v1/redis/command"},
	}
	for _, tc := range notAllowed {
		rec := redisJSONCall(t, s, tc.method, tc.path, `{}`)
		if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s = %d (%s)", tc.method, tc.path, rec.Code, rec.Body)
		}
	}
	if e := redisJSONCall(t, s, http.MethodGet, apiPathRedisFlush, ""); e.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET flush = %d", e.Code)
	}
}

func TestAPIRedisConnectionParamIsForwarded(t *testing.T) {
	mgr := &apiRedisManager{err: redisctl.Coded(protocol.CodeRedisConnectionNotFound, "remote disabled")}
	s := newRedisTestServer(t, mgr)
	rec := apiGet(t, s, apiPathRedisStatus+"?conn=conn_1", nil)
	wantAPIError(t, rec, http.StatusNotFound, protocol.CodeRedisConnectionNotFound)
	if mgr.conn != "conn_1" {
		t.Fatalf("status conn = %q", mgr.conn)
	}
	mgr.conn = ""
	rec = redisJSONCall(t, s, http.MethodPost, apiPathRedisKeys+"?conn=conn_2",
		`{"key":"k","type":"string","value":"v"}`)
	wantAPIError(t, rec, http.StatusNotFound, protocol.CodeRedisConnectionNotFound)
	if mgr.conn != "conn_2" {
		t.Fatalf("create conn = %q", mgr.conn)
	}
}

func TestAPIRedisUnavailableWrite(t *testing.T) {
	s := newRedisTestServer(t, nil)
	rec := redisJSONCall(t, s, http.MethodPost, apiPathRedisKeys,
		`{"key":"k","type":"string","value":"v"}`)
	wantAPIError(t, rec, http.StatusServiceUnavailable, protocol.CodeRedisUnavailable)
}
