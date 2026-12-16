package api

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"saopanel/internal/bff"
	"saopanel/internal/core/nodehub"
)

type redisWriteCase struct {
	name, method, path, body, wantPath, wantQuery string
	tool, risk, wantNode                          string
}

var redisWriteCases = []redisWriteCase{
	{
		name: "create key (home)", method: http.MethodPost,
		path:     "/api/v1/redis/keys?db=2&conn=c1",
		body:     `{"key":"k","type":"string","ttl_seconds":0,"value":"v"}`,
		wantPath: "/v1/redis/keys", wantQuery: "db=2&conn=c1",
		tool: "redis.key.write", risk: bff.ApprovalRiskWrite, wantNode: "n1",
	},
	{
		name: "update key (explicit node)", method: http.MethodPut,
		path:     "/api/nodes/n2/v1/redis/keys?db=1&conn=c2",
		body:     `{"key":"k","type":"list","ttl_seconds":60,"list":["a"]}`,
		wantPath: "/v1/redis/keys", wantQuery: "db=1&conn=c2",
		tool: "redis.key.write", risk: bff.ApprovalRiskWrite, wantNode: "n2",
	},
	{
		name: "delete keys", method: http.MethodPost,
		path:     "/api/v1/redis/keys/delete?db=1",
		body:     `{"keys":["a","b"],"confirm":"DELETE"}`,
		wantPath: "/v1/redis/keys/delete", wantQuery: "db=1",
		tool: "redis.key.delete", risk: bff.ApprovalRiskDestructive, wantNode: "n1",
	},
	{
		name: "expire keys", method: http.MethodPost,
		path:     "/api/nodes/n1/v1/redis/keys/expire?db=3",
		body:     `{"keys":["a"],"ttl_seconds":0}`,
		wantPath: "/v1/redis/keys/expire", wantQuery: "db=3",
		tool: "redis.key.write", risk: bff.ApprovalRiskWrite, wantNode: "n1",
	},
	{
		name: "flush db", method: http.MethodPost,
		path:     "/api/v1/redis/flush?db=4",
		body:     `{"confirm":"FLUSHDB"}`,
		wantPath: "/v1/redis/flush", wantQuery: "db=4",
		tool: "redis.flush", risk: bff.ApprovalRiskDestructive, wantNode: "n1",
	},
	{
		name: "create backup", method: http.MethodPost,
		path: "/api/v1/redis/backups?conn=c3", body: `{}`,
		wantPath: "/v1/redis/backups", wantQuery: "conn=c3",
		tool: "redis.backup", risk: bff.ApprovalRiskWrite, wantNode: "n1",
	},
	{
		name: "delete backup", method: http.MethodDelete,
		path:      "/api/nodes/n1/v1/redis/backups/redis-20260201-030405.rdb?confirm=redis-20260201-030405.rdb&conn=c4",
		wantPath:  "/v1/redis/backups/redis-20260201-030405.rdb",
		wantQuery: "confirm=redis-20260201-030405.rdb&conn=c4",
		tool:      "redis.backup.delete", risk: bff.ApprovalRiskDestructive, wantNode: "n1",
	},
	{
		name: "create connection", method: http.MethodPost,
		path:     "/api/v1/redis/connections",
		body:     `{"id":"c1","name":"Prod","host":"127.0.0.1","port":6379,"password":"secret"}`,
		wantPath: "/v1/redis/connections", wantQuery: "",
		tool: "redis.connection.write", risk: bff.ApprovalRiskWrite, wantNode: "n1",
	},
	{
		name: "delete connection", method: http.MethodDelete,
		path:      "/api/nodes/n1/v1/redis/connections/c1?confirm=c1",
		wantPath:  "/v1/redis/connections/c1",
		wantQuery: "confirm=c1",
		tool:      "redis.connection.delete", risk: bff.ApprovalRiskDestructive, wantNode: "n1",
	},
}

func newRedisN2Nodes() proxyNodes {
	nodes := newProxyNodes()
	nodes.views["n2"] = nodehub.NodeView{ID: "n2", Name: "web-2", Lifecycle: "active"}
	nodes.addrs["n2"] = "http://127.0.0.1:7444"
	return nodes
}

func TestAgentRedisWritesMappedToAgentRoutes(t *testing.T) {
	for _, tc := range redisWriteCases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newRedisN2Nodes(), client)
			rec := doDatabaseWrite(t, h, tc.method, tc.path, tc.body, map[string]string{
				"Content-Type":     "application/json",
				"X-Approval-Token": "browser-token",
				"Cookie":           "saopanel_session=secret",
				"Origin":           "https://panel.example",
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 1 || client.req.Method != tc.method || client.req.Path != tc.wantPath {
				t.Fatalf("request = %s %s calls=%d", client.req.Method, client.req.Path, client.calls)
			}
			if client.req.RawQuery != tc.wantQuery {
				t.Fatalf("raw query = %q, want %q", client.req.RawQuery, tc.wantQuery)
			}
			if string(client.req.BodyBytes) != tc.body {
				t.Fatalf("body = %q, want %q", client.req.BodyBytes, tc.body)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != tc.tool || ap.Risk != tc.risk ||
				ap.NodeID != tc.wantNode || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if client.req.Timeout <= bff.DefaultTimeout {
				t.Fatalf("timeout = %s, want above the BFF default", client.req.Timeout)
			}
			if tc.wantPath == "/v1/redis/backups" && client.req.Timeout < 15*time.Minute {
				t.Fatalf("backup timeout = %s, want >= 15m", client.req.Timeout)
			}
			wantAddr := "http://127.0.0.1:7443"
			if tc.wantNode == "n2" {
				wantAddr = "http://127.0.0.1:7444"
			}
			if client.addr != wantAddr {
				t.Fatalf("addr = %q, want %q", client.addr, wantAddr)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
			for _, name := range []string{"Cookie", "Origin"} {
				if v := client.req.Header.Get(name); v != "" {
					t.Fatalf("%s forwarded: %q", name, v)
				}
			}
			if got := client.req.Header.Get("Content-Type"); got != "application/json" {
				t.Fatalf("Content-Type = %q", got)
			}
		})
	}
}

func TestAgentRedisWriteBodyLimitAndHeaders(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
		Body: []byte(`{"ok":true}`), ContentType: "application/json"}}
	h := newInventoryHandler(newProxyNodes(), client)
	huge := `{"key":"k","type":"string","value":"` + strings.Repeat("a", agentWriteBodyMax) + `"}`
	rec := doDatabaseWrite(t, h, http.MethodPost, "/api/v1/redis/keys", huge, nil)
	if rec.Code != http.StatusRequestEntityTooLarge || decodedErrorCode(t, rec) != "payload_too_large" {
		t.Fatalf("oversize = %d code=%q", rec.Code, decodedErrorCode(t, rec))
	}
	if client.calls != 0 {
		t.Fatalf("oversize reached BFF: %d", client.calls)
	}

	rec = doDatabaseWrite(t, h, http.MethodPost, "/api/v1/redis/keys",
		`{"key":"k","type":"string","value":"v"}`, map[string]string{
			"Content-Type":    "application/json",
			"Idempotency-Key": "redis-1",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("header write = %d: %s", rec.Code, rec.Body.String())
	}
	if client.req.Header.Get("Idempotency-Key") != "redis-1" {
		t.Fatalf("Idempotency-Key = %q", client.req.Header.Get("Idempotency-Key"))
	}
}

func TestAgentRedisWriteStatusAndNoHomeNode(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status: http.StatusConflict, Body: []byte(`{"ok":false,"error":{"code":"redis_key_exists"}}`),
		ContentType: "application/json",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doDatabaseWrite(t, h, http.MethodPost, "/api/v1/redis/keys",
		`{"key":"k","type":"string","value":"v"}`, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status passthrough = %d: %s", rec.Code, rec.Body.String())
	}
	if decodedErrorCode(t, rec) != "redis_key_exists" {
		t.Fatalf("code = %q", decodedErrorCode(t, rec))
	}

	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	client = &proxyBFF{}
	h = newInventoryHandler(nodes, client)
	rec = doDatabaseWrite(t, h, http.MethodPost, "/api/v1/redis/keys",
		`{"key":"k","type":"string","value":"v"}`, nil)
	if rec.Code != http.StatusConflict || decodedErrorCode(t, rec) != "node_required" {
		t.Fatalf("no home = %d code=%q", rec.Code, decodedErrorCode(t, rec))
	}
	if client.calls != 0 {
		t.Fatalf("no-home write reached BFF: %d", client.calls)
	}
}

func TestAgentRedisReadsViaExactRoutesAndBackups(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status: http.StatusOK, Body: []byte(`{"ok":true,"data":{}}`),
		ContentType: "application/json",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	cases := []struct{ path, wantPath, query string }{
		{"/api/v1/redis/keys?db=2&match=a*", "/v1/redis/keys", "db=2&match=a*"},
		{"/api/v1/redis/keys/delete?db=1", "/v1/redis/keys/delete", "db=1"},
		{"/api/v1/redis/backups?conn=c1", "/v1/redis/backups", "conn=c1"},
		{"/api/v1/redis/connections?conn=c1", "/v1/redis/connections", "conn=c1"},
		{"/api/nodes/n1/v1/redis/connections", "/v1/redis/connections", ""},
	}
	for _, tc := range cases {
		client.calls = 0
		rec := doProxy(t, h, http.MethodGet, tc.path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", tc.path, rec.Code, rec.Body.String())
		}
		if client.req.Path != tc.wantPath || client.req.RawQuery != tc.query {
			t.Fatalf("GET %s -> %s?%s", tc.path, client.req.Path, client.req.RawQuery)
		}
		if client.req.Approval != nil {
			t.Fatalf("read carried approval %+v", client.req.Approval)
		}
	}
}

func redisDownloadResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header: http.Header{
			"Content-Type":           {"application/octet-stream"},
			"Content-Disposition":    {`attachment; filename="redis-20260201-030405.rdb"`},
			"Content-Length":         {strconv.Itoa(len(body))},
			"Accept-Ranges":          {"bytes"},
			"Cache-Control":          {"no-store"},
			"X-Content-Type-Options": {"nosniff"},
			"Set-Cookie":             {"agent_session=secret"},
			"Location":               {"/elsewhere"},
		},
		Body: io.NopCloser(strings.NewReader(body)),
	}
}

func TestAgentRedisBackupDownloadStreams(t *testing.T) {
	const body = "REDIS0011payload"
	client := &streamBFF{resp: redisDownloadResponse(http.StatusOK, body)}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doProxy(t, h, http.MethodGet,
		"/api/nodes/n1/v1/redis/backups/redis-20260201-030405.rdb/download?conn=c1",
		map[string]string{
			"Range":             "bytes=0-4",
			"If-Modified-Since": "Wed, 21 Oct 2015 07:28:00 GMT",
			"Cookie":            "saopanel_session=secret",
		})
	if rec.Code != http.StatusOK || rec.Body.String() != body {
		t.Fatalf("download = %d %q", rec.Code, rec.Body.String())
	}
	if client.calls != 1 || client.req.Path != "/v1/redis/backups/redis-20260201-030405.rdb/download" ||
		client.req.RawQuery != "conn=c1" {
		t.Fatalf("request = %s %s?%s calls=%d", client.req.Method, client.req.Path, client.req.RawQuery, client.calls)
	}
	if client.req.Header.Get("Range") != "bytes=0-4" ||
		client.req.Header.Get("If-Modified-Since") == "" ||
		client.req.Header.Get("Cookie") != "" {
		t.Fatalf("forwarded headers = %v", client.req.Header)
	}
	for name, want := range map[string]string{
		"Content-Type":           "application/octet-stream",
		"Content-Disposition":    `attachment; filename="redis-20260201-030405.rdb"`,
		"Content-Length":         strconv.Itoa(len(body)),
		"Cache-Control":          "no-store",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := rec.Header().Get(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"Set-Cookie", "Location"} {
		if rec.Header().Get(name) != "" {
			t.Fatalf("%s leaked: %q", name, rec.Header().Get(name))
		}
	}
}

func TestAgentRedisBackupDownloadHomeAndGuards(t *testing.T) {
	client := &streamBFF{resp: redisDownloadResponse(http.StatusOK, "REDIS")}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doProxy(t, h, http.MethodGet,
		"/api/v1/redis/backups/redis-20260201-030405.rdb/download", nil)
	if rec.Code != http.StatusOK || client.req.Path != "/v1/redis/backups/redis-20260201-030405.rdb/download" {
		t.Fatalf("home download = %d path=%q", rec.Code, client.req.Path)
	}

	rec = doProxy(t, h, http.MethodPost,
		"/api/v1/redis/backups/redis-20260201-030405.rdb/download", nil)
	if rec.Code != http.StatusMethodNotAllowed || decodedErrorCode(t, rec) != "method_not_allowed" {
		t.Fatalf("POST download = %d code=%q", rec.Code, decodedErrorCode(t, rec))
	}

	client.calls = 0
	rec = doProxy(t, h, http.MethodGet,
		"/api/nodes/missing/v1/redis/backups/redis-20260201-030405.rdb/download", nil)
	if rec.Code != http.StatusNotFound || client.calls != 0 {
		t.Fatalf("unknown node = %d calls=%d", rec.Code, client.calls)
	}
}

func TestAgentRedisBackupDownloadRequiresAdmin(t *testing.T) {
	h, _, _ := newBFFAdminGateHandler(t)
	operator := rbacLoginCookie(t, h, "alice", "Operator#12345")
	rec := doJSON(t, h, http.MethodGet,
		"/api/v1/redis/backups/redis-20260201-030405.rdb/download", "", operator, "")
	if rec.Code != http.StatusForbidden || decodedErrorCode(t, rec) != "admin_required" {
		t.Fatalf("operator download = %d code=%q", rec.Code, decodedErrorCode(t, rec))
	}
}

func TestAgentRedisWritesRequireAdmin(t *testing.T) {
	h, _, client := newBFFAdminGateHandler(t)
	operator := rbacLoginCookie(t, h, "alice", "Operator#12345")
	for _, tc := range redisWriteCases {
		client.calls = 0
		rec := doJSON(t, h, tc.method, tc.path, tc.body, operator, "")
		if rec.Code != http.StatusForbidden || decodedErrorCode(t, rec) != "admin_required" {
			t.Fatalf("operator %s = %d code=%q", tc.name, rec.Code, decodedErrorCode(t, rec))
		}
		if client.calls != 0 {
			t.Fatalf("operator %s reached BFF %d time(s)", tc.name, client.calls)
		}
	}
}
