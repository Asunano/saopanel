package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/bff"
)

func TestAgentClientKeysNodeWrite(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK, Body: []byte(`{"ok":true,"data":[]}`), ContentType: "application/json"}}
	h := newInventoryHandler(newProxyNodes(), client)
	req := httptest.NewRequest(http.MethodPut, "/api/nodes/n1/v1/client-keys", strings.NewReader(`[]`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.req.Path != "/v1/client-keys" || client.req.NodeID != "n1" {
		t.Fatalf("proxy = %+v", client.req)
	}
}
