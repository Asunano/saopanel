package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/bff"
	"saopanel/internal/core/nodehub"
)

type keySource struct{ keys []nodehub.ClientKey }

func (k keySource) ListClientKeys(context.Context) ([]nodehub.ClientKey, error) { return k.keys, nil }

func TestClientKeysSyncPushesTrustCopy(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK, Body: []byte(`{"ok":true,"data":[]}`)}}
	h := New(Options{
		DevMode: true, Nodes: newProxyNodes(), BFF: client,
		ClientKeys: keySource{keys: []nodehub.ClientKey{{
			ClientID: "pc_test", Kid: "pk_test", PublicKey: make([]byte, 32),
			Scopes: []string{"*:read"}, Enabled: true,
		}}},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/nodes/n1/client-keys/sync", strings.NewReader(""))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.req.Path != "/v1/client-keys" || client.req.Method != http.MethodPut {
		t.Fatalf("proxy = %+v", client.req)
	}
	if !strings.Contains(string(client.req.BodyBytes), `"kid":"pk_test"`) {
		t.Fatalf("body = %s", client.req.BodyBytes)
	}
}
