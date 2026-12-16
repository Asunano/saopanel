package agentcore

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

func TestAPIRedisConnectionsList(t *testing.T) {
	mgr := &apiRedisManager{connList: protocol.RedisConnectionList{
		Connections: []protocol.RedisConnection{
			{ID: "c1", Name: "Prod", Host: "10.0.0.5", Port: 6380, HasPassword: true,
				CreatedAt: "2026-12-15T10:00:00Z"},
		},
	}}
	s := newRedisTestServer(t, mgr)
	rec := apiGet(t, s, apiPathRedisConnections, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[protocol.RedisConnectionList](t, envelopeOf(t, rec))
	if len(out.Connections) != 1 || out.Connections[0].ID != "c1" ||
		out.Connections[0].Host != "10.0.0.5" || out.Connections[0].Port != 6380 ||
		!out.Connections[0].HasPassword {
		t.Fatalf("list payload = %+v", out)
	}
	if strings.Contains(rec.Body.String(), `"password"`) {
		t.Fatalf("list leaked password field: %s", rec.Body)
	}

	empty := &apiRedisManager{}
	s = newRedisTestServer(t, empty)
	rec = apiGet(t, s, apiPathRedisConnections, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"connections":[]`) {
		t.Fatalf("empty list = %d %s", rec.Code, rec.Body)
	}
}

func TestAPIRedisConnectionCreate(t *testing.T) {
	mgr := &apiRedisManager{}
	s := newRedisTestServer(t, mgr)
	const secret = "super-secret-password"
	body := `{"id":"c1","name":"Prod","host":"127.0.0.1","port":6379,"password":"` + secret + `"}`
	rec := redisJSONCall(t, s, http.MethodPost, apiPathRedisConnections, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("create = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[protocol.RedisConnection](t, envelopeOf(t, rec))
	if out.ID != "c1" || out.Name != "Prod" || out.Host != "127.0.0.1" ||
		out.Port != 6379 || !out.HasPassword {
		t.Fatalf("create payload = %+v", out)
	}
	if mgr.connInput.ID != "c1" || mgr.connInput.Password != secret || mgr.connInput.Port != 6379 {
		t.Fatalf("manager input = %+v", mgr.connInput)
	}
	if strings.Contains(rec.Body.String(), secret) || strings.Contains(rec.Body.String(), `"password"`) {
		t.Fatalf("create response leaked password: %s", rec.Body)
	}
}

func TestAPIRedisConnectionCreateValidation(t *testing.T) {
	mgr := &apiRedisManager{}
	s := newRedisTestServer(t, mgr)
	cases := []string{
		``,
		`{`,
		`{"id":"c1","name":"n","host":"127.0.0.1","port":6379,"extra":1}`,
		`{"id":"local","name":"n","host":"127.0.0.1","port":6379}`,
		`{"id":"c1","name":" ","host":"127.0.0.1","port":6379}`,
		`{"id":"c1","name":"n","host":"http://x","port":6379}`,
		`{"id":"c1","name":"n","host":"127.0.0.1","port":0}`,
		`{"id":"c1","name":"n","host":"127.0.0.1","port":6379,"password":"a\nb"}`,
		`{"id":"c1","name":"n","host":"127.0.0.1","port":6379,"password":"` + strings.Repeat("p", 513) + `"}`,
	}
	for i, body := range cases {
		mgr.calls = 0
		rec := redisJSONCall(t, s, http.MethodPost, apiPathRedisConnections, body)
		wantAPIError(t, rec, http.StatusUnprocessableEntity, protocol.CodeRedisRequestInvalid)
		if mgr.calls != 0 {
			t.Fatalf("case %d invalid create reached manager", i)
		}
	}
}

func TestAPIRedisConnectionCreateFailuresAndNoLeak(t *testing.T) {
	env := newRedisConnTestEnv(t, &agentRedisFakeExec{fn: func([]string, []string) ([]byte, []byte, error) {
		return nil, []byte("connection refused"), errFakeBackup
	}})
	s := newRedisTestServer(t, env.mgr)
	const secret = "topsecret-value"
	cases := []struct {
		name, host, wantMsg string
	}{
		{"metadata", "169.254.169.254", "元数据"},
		{"ping", "127.0.0.1", "无法连接远程 Redis"},
	}
	for _, tc := range cases {
		body := `{"id":"c1","name":"n","host":"` + tc.host + `","port":6379,"password":"` + secret + `"}`
		rec := redisJSONCall(t, s, http.MethodPost, apiPathRedisConnections, body)
		wantAPIError(t, rec, http.StatusUnprocessableEntity, protocol.CodeRedisConnectionFailed)
		if !strings.Contains(rec.Body.String(), tc.wantMsg) ||
			strings.Contains(rec.Body.String(), secret) {
			t.Fatalf("%s response = %s", tc.name, rec.Body)
		}
	}
	rec := apiGet(t, s, apiPathRedisConnections, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"connections":[]`) {
		t.Fatalf("failed creates saved: %d %s", rec.Code, rec.Body)
	}

	mgr := &apiRedisManager{connErr: redisctl.Coded(protocol.CodeRedisConnectionExists, "同名 Redis 连接已存在")}
	s = newRedisTestServer(t, mgr)
	rec = redisJSONCall(t, s, http.MethodPost, apiPathRedisConnections,
		`{"id":"c1","name":"n","host":"127.0.0.1","port":6379}`)
	wantAPIError(t, rec, http.StatusConflict, protocol.CodeRedisConnectionExists)
	mgr.connErr = redisctl.Coded(protocol.CodeRedisConnectionFailed, "无法连接远程 Redis")
	rec = redisJSONCall(t, s, http.MethodPost, apiPathRedisConnections,
		`{"id":"c1","name":"n","host":"127.0.0.1","port":6379}`)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, protocol.CodeRedisConnectionFailed)
}

func TestAPIRedisConnectionDelete(t *testing.T) {
	mgr := &apiRedisManager{}
	s := newRedisTestServer(t, mgr)
	rec := apiDo(t, s, http.MethodDelete,
		apiPathRedisConnections+"/c1?confirm=c1", apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[protocol.RedisConnectionDeleteResult](t, envelopeOf(t, rec))
	if !out.Deleted || mgr.connID != "c1" {
		t.Fatalf("delete payload = %+v id=%q", out, mgr.connID)
	}

	mgr.calls = 0
	for _, path := range []string{
		apiPathRedisConnections + "/c1?confirm=c2",
		apiPathRedisConnections + "/c1",
	} {
		wantAPIError(t, apiDo(t, s, http.MethodDelete, path, apiTestToken, ""),
			http.StatusUnprocessableEntity, protocol.CodeRedisConfirmInvalid)
	}
	if mgr.calls != 0 {
		t.Fatalf("bad confirm reached manager: %d", mgr.calls)
	}
	wantAPIError(t, apiDo(t, s, http.MethodDelete,
		apiPathRedisConnections+"/BAD?confirm=BAD", apiTestToken, ""),
		http.StatusUnprocessableEntity, protocol.CodeRedisRequestInvalid)
	if mgr.calls != 0 {
		t.Fatalf("bad id reached manager: %d", mgr.calls)
	}

	mgr.connErr = redisctl.Coded(protocol.CodeRedisConnectionNotFound, "远程 Redis 连接不存在")
	rec = apiDo(t, s, http.MethodDelete,
		apiPathRedisConnections+"/missing?confirm=missing", apiTestToken, "")
	wantAPIError(t, rec, http.StatusNotFound, protocol.CodeRedisConnectionNotFound)
	if mgr.connID != "missing" {
		t.Fatalf("manager id = %q", mgr.connID)
	}
}

func TestAPIRedisConnectionRoutingAndStatusMap(t *testing.T) {
	mgr := &apiRedisManager{}
	s := newRedisTestServer(t, mgr)
	cases := []struct {
		method, path string
		status       int
		code         string
	}{
		{http.MethodPut, apiPathRedisConnections, http.StatusMethodNotAllowed, "method_not_allowed"},
		{http.MethodDelete, apiPathRedisConnections, http.StatusMethodNotAllowed, "method_not_allowed"},
		{http.MethodGet, apiPathRedisConnections + "/c1", http.StatusMethodNotAllowed, "method_not_allowed"},
		{http.MethodPost, apiPathRedisConnections + "/c1", http.StatusMethodNotAllowed, "method_not_allowed"},
		{http.MethodDelete, apiPathRedisConnections + "/", http.StatusNotFound, "not_found"},
		{http.MethodDelete, apiPathRedisConnections + "/c1/extra", http.StatusNotFound, "not_found"},
		{http.MethodGet, apiPathRedisConnections + "/", http.StatusNotFound, "not_found"},
	}
	for _, tc := range cases {
		rec := apiDo(t, s, tc.method, tc.path, apiTestToken, "")
		wantAPIError(t, rec, tc.status, tc.code)
	}
	if mgr.calls != 0 {
		t.Fatalf("invalid routes reached manager: %d", mgr.calls)
	}
	wantStatus := map[string]int{
		protocol.CodeRedisConnectionExists:   http.StatusConflict,
		protocol.CodeRedisConnectionFailed:   http.StatusUnprocessableEntity,
		protocol.CodeRedisConnectionNotFound: http.StatusNotFound,
	}
	for code, status := range wantStatus {
		if got := redisHTTPStatus(code); got != status {
			t.Fatalf("redisHTTPStatus(%q) = %d, want %d", code, got, status)
		}
	}
}
