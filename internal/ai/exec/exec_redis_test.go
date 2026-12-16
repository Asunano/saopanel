package exec

// Redis read-only skill tools: status, SCAN page and one key value, including
// key escaping and dot-segment refusal.

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestRedisReadToolsMapToRoutes(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	if _, err := ts.invoke(t, "redis.status", `{}`); err != nil {
		t.Fatal(err)
	}
	c := l.last()
	if c.method != http.MethodGet || c.path != "/v1/redis/status" {
		t.Fatalf("status call = %s %s", c.method, c.path)
	}
	requireNoApproval(t, c)
	if _, err := ts.invoke(t, "redis.keys", `{"match":"user:*","cursor":"12"}`); err != nil {
		t.Fatal(err)
	}
	c = l.last()
	if c.method != http.MethodGet || c.path != "/v1/redis/keys" {
		t.Fatalf("keys call = %s %s", c.method, c.path)
	}
	requireQuery(t, c, map[string]string{"match": "user:*", "cursor": "12"})
	requireNoApproval(t, c)
	if _, err := ts.invoke(t, "redis.keys", `{}`); err != nil {
		t.Fatal(err)
	}
	if l.last().query != "" {
		t.Fatalf("empty keys query = %q, want none", l.last().query)
	}
	for _, key := range []string{"user:1", "带 空格", "a/b"} {
		args := `{"key":"` + key + `"}`
		if _, err := ts.invoke(t, "redis.key", args); err != nil {
			t.Fatalf("redis.key %q: %v", key, err)
		}
		c = l.last()
		want := "/v1/redis/keys/" + url.PathEscape(key)
		if c.method != http.MethodGet || c.path != want {
			t.Fatalf("key call = %s %s, want GET %s", c.method, c.path, want)
		}
		requireNoApproval(t, c)
	}
}

func TestRedisArgsRejectKeyAndScanInjection(t *testing.T) {
	l := &fakeLink{}
	ts := newToolset(t, l)
	bad := []struct{ tool, args string }{
		{"redis.status", `{"extra":1}`},
		{"redis.keys", `{"match":"` + strings.Repeat("a", 129) + `"}`},
		{"redis.keys", `{"match":"a\u0000b"}`},
		{"redis.keys", `{"cursor":"1x"}`},
		{"redis.keys", `{"cursor":"123456789012345678901"}`},
		{"redis.keys", `{"cursor":"99999999999999999999"}`},
		{"redis.keys", `{"match":"*","extra":1}`},
		{"redis.key", `{"key":""}`},
		{"redis.key", `{"key":"."}`},
		{"redis.key", `{"key":".."}`},
		{"redis.key", `{"key":"a/../b"}`},
		{"redis.key", `{"key":"a\nb"}`},
		{"redis.key", `{"key":"` + strings.Repeat("a", 1025) + `"}`},
		{"redis.key", `{"key":"a","extra":1}`},
	}
	for _, tc := range bad {
		if _, err := ts.invoke(t, tc.tool, tc.args); err == nil ||
			!strings.Contains(err.Error(), "args_invalid") {
			t.Fatalf("%s %s = %v, want args_invalid", tc.tool, tc.args, err)
		}
	}
	if len(l.calls) != 0 {
		t.Fatalf("rejected redis args reached the node: %+v", l.calls)
	}
}
