package redis

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/pkg/protocol"
)

type redisCodedError struct{ code string }

func (e *redisCodedError) Error() string { return "agent failure" }
func (e *redisCodedError) Code() string  { return e.code }

type fakeRedisAgent struct {
	requests []protocol.RedisManageRequest
	reply    func(protocol.RedisManageRequest) (any, error)
	err      error
}

func (f *fakeRedisAgent) Call(_ context.Context, name string, raw json.RawMessage) (string, json.RawMessage, error) {
	if name != protocol.RedisTool {
		return "", nil, errors.New("unexpected tool " + name)
	}
	var req protocol.RedisManageRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return "", nil, err
	}
	f.requests = append(f.requests, req)
	if f.err != nil {
		return "node-1", nil, f.err
	}
	if f.reply == nil {
		return "node-1", json.RawMessage(`{}`), nil
	}
	value, err := f.reply(req)
	if err != nil {
		return "node-1", nil, err
	}
	out, err := json.Marshal(value)
	return "node-1", out, err
}

func redisRequest(method, path, body string, admin bool) *http.Request {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if admin {
		ctx := approval.WithRole(req.Context(), "admin")
		ctx = approval.WithActor(ctx, "alice")
		req = req.WithContext(ctx)
	}
	return req
}

func serveRedis(t *testing.T, m *Module, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	return rec
}

func TestRedisHTTPRequiresAdmin(t *testing.T) {
	m := New(Deps{DataDir: t.TempDir()})
	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/status", ""},
		{http.MethodGet, "/keys", ""},
		{http.MethodGet, "/key?key=k", ""},
		{http.MethodDelete, "/key", `{"key":"k","confirm":"k"}`},
		{http.MethodGet, "/backups", ""},
		{http.MethodPost, "/backups", ""},
		{http.MethodGet, "/backups/redis-20261129-120000.rdb", ""},
	}
	for _, tc := range cases {
		rec := serveRedis(t, m, redisRequest(tc.method, tc.path, tc.body, false))
		if rec.Code != http.StatusForbidden ||
			!strings.Contains(rec.Body.String(), protocol.CodeRedisAdminRequired) {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestRedisHTTPStatusAndValidation(t *testing.T) {
	agent := &fakeRedisAgent{reply: func(req protocol.RedisManageRequest) (any, error) {
		switch req.Action {
		case protocol.RedisActionStatus:
			return protocol.RedisStatus{Version: "7.2.4", DBSize: 3}, nil
		case protocol.RedisActionScan:
			return protocol.RedisScanResult{Cursor: "9", Keys: []string{"a b", "中文"}, Count: 2}, nil
		case protocol.RedisActionValue:
			return protocol.RedisValue{Key: req.Key, Type: "string", Value: "v"}, nil
		default:
			return protocol.RedisDeleteResult{Deleted: true}, nil
		}
	}}
	m := New(Deps{DataDir: t.TempDir()})
	m.SetAgent(agent)

	rec := serveRedis(t, m, redisRequest(http.MethodGet, "/status", "", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"version":"7.2.4"`) {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	rec = serveRedis(t, m, redisRequest(http.MethodGet, "/keys?match=user:*&cursor=7", "", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "中文") {
		t.Fatalf("scan = %d %s", rec.Code, rec.Body.String())
	}
	if agent.requests[len(agent.requests)-1].Cursor != "7" ||
		agent.requests[len(agent.requests)-1].Match != "user:*" {
		t.Fatalf("scan request = %+v", agent.requests[len(agent.requests)-1])
	}
	rec = serveRedis(t, m, redisRequest(http.MethodGet, "/key?key=a+b", "", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"key":"a b"`) {
		t.Fatalf("key = %d %s", rec.Code, rec.Body.String())
	}

	for _, path := range []string{
		"/keys?cursor=abc",
		"/keys?match=" + strings.Repeat("x", 129),
		"/key?key=line%0Abreak",
	} {
		rec = serveRedis(t, m, redisRequest(http.MethodGet, path, "", true))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	before := len(agent.requests)
	rec = serveRedis(t, m, redisRequest(http.MethodDelete, "/key",
		`{"key":"orders","confirm":"wrong"}`, true))
	if rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), protocol.CodeRedisConfirmInvalid) {
		t.Fatalf("confirm = %d %s", rec.Code, rec.Body.String())
	}
	if len(agent.requests) != before {
		t.Fatal("invalid delete reached agent")
	}
	rec = serveRedis(t, m, redisRequest(http.MethodDelete, "/key",
		`{"key":"orders","confirm":"orders","password":"x"}`, true))
	if rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), protocol.CodeRedisRequestInvalid) {
		t.Fatalf("unknown field = %d %s", rec.Code, rec.Body.String())
	}
}

func TestRedisHTTPAgentErrorMapping(t *testing.T) {
	cases := map[string]int{
		protocol.CodeRedisBusy:         http.StatusConflict,
		protocol.CodeRedisUnavailable:  http.StatusServiceUnavailable,
		protocol.CodeRedisCLIMissing:   http.StatusServiceUnavailable,
		protocol.CodeRedisAuthFailed:   http.StatusBadGateway,
		protocol.CodeRedisKeyNotFound:  http.StatusNotFound,
		protocol.CodeRedisBackupFailed: http.StatusBadGateway,
		protocol.CodeRedisUnsupported:  http.StatusUnprocessableEntity,
		protocol.CodeRedisTimeout:      http.StatusGatewayTimeout,
	}
	for code, status := range cases {
		m := New(Deps{DataDir: t.TempDir()})
		m.SetAgent(&fakeRedisAgent{err: &redisCodedError{code: code}})
		rec := serveRedis(t, m, redisRequest(http.MethodGet, "/status", "", true))
		if rec.Code != status || !strings.Contains(rec.Body.String(), code) {
			t.Fatalf("%s = %d %s", code, rec.Code, rec.Body.String())
		}
	}
	m := New(Deps{DataDir: t.TempDir()})
	rec := serveRedis(t, m, redisRequest(http.MethodGet, "/status", "", true))
	if rec.Code != http.StatusServiceUnavailable ||
		!strings.Contains(rec.Body.String(), protocol.CodeRedisUnavailable) {
		t.Fatalf("missing agent = %d %s", rec.Code, rec.Body.String())
	}
}

type redisAuditSink struct{ events []audit.Event }

func (s *redisAuditSink) Emit(_ context.Context, ev audit.Event) {
	s.events = append(s.events, ev)
}

func TestRedisDeleteAuditHasNoKey(t *testing.T) {
	sink := &redisAuditSink{}
	audit.SetSink(sink)
	t.Cleanup(func() { audit.SetSink(audit.NewLogSink(nil)) })
	m := New(Deps{DataDir: t.TempDir()})
	m.SetAgent(&fakeRedisAgent{reply: func(protocol.RedisManageRequest) (any, error) {
		return protocol.RedisDeleteResult{Deleted: true}, nil
	}})
	key := "orders 中文"
	rec := serveRedis(t, m, redisRequest(http.MethodDelete, "/key",
		`{"key":"orders 中文","confirm":"orders 中文"}`, true))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	if len(sink.events) != 1 {
		t.Fatalf("events = %+v", sink.events)
	}
	ev := sink.events[0]
	digest, ok := ev.Extra["key_sha256"].(string)
	if !ok || len(digest) != 12 {
		t.Fatalf("key_sha256 = %#v", ev.Extra["key_sha256"])
	}
	if ev.Extra["key_length"] != len(key) {
		t.Fatalf("key_length = %#v", ev.Extra["key_length"])
	}
	raw, _ := json.Marshal(ev)
	if strings.Contains(string(raw), key) {
		t.Fatalf("audit leaked key: %s", raw)
	}
	if _, ok := ev.Extra["key"]; ok {
		t.Fatalf("audit extra has key field: %+v", ev.Extra)
	}
}
