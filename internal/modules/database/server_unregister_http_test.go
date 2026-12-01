package database

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestServerUnregisterHTTPSuccess(t *testing.T) {
	h := newHarness(t)
	id := "http-server"
	seedUnregisterServer(t, h, id, engineMySQL, managementAdopted)
	seedCatalog(t, h, id, "appdb")
	srv := newAdminServer(t, h)

	req, err := http.NewRequest(http.MethodDelete, srv.URL+"/servers/"+id+"?confirm="+id, nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("delete server: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var res ServerUnregisterResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if res.Unregistered != id || !res.SecretRemoved || res.CatalogDatabases != 1 {
		t.Fatalf("result = %+v", res)
	}
}

func TestServerUnregisterHTTPBadConfirm(t *testing.T) {
	h := newHarness(t)
	id := "http-confirm"
	seedUnregisterServer(t, h, id, engineMySQL, managementAdopted)
	srv := newAdminServer(t, h)
	req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/servers/"+id+"?confirm=other", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("delete server: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var body apiErrorBody
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Code != CodeConfirmInvalid {
		t.Fatalf("code = %s", body.Error.Code)
	}
}

func TestServerUnregisterHTTPManaged(t *testing.T) {
	h := newHarness(t)
	id := "http-managed"
	seedUnregisterServer(t, h, id, enginePostgres, managementManaged)
	srv := newAdminServer(t, h)
	req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/servers/"+id+"?confirm="+id, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("delete server: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var body apiErrorBody
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Code != CodeServerManaged {
		t.Fatalf("code = %s", body.Error.Code)
	}
}
