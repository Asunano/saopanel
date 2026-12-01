package database

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func adoptHTTPBody(t *testing.T, in AdoptServerInput) []byte {
	t.Helper()
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal adopt input: %v", err)
	}
	return raw
}

func TestAdoptServerHTTPRequiresAdmin(t *testing.T) {
	h := newHarness(t)
	allowAdoption(h, nil)
	body := adoptHTTPBody(t, adoptInput("httpadmin", engineMySQL, managementAdopted, adoptMySQLDSN))
	req := httptest.NewRequest(http.MethodPost, "/servers", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.module.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), CodeAdminRequired) {
		t.Fatalf("response = %d %s", rec.Code, rec.Body.String())
	}
	if serverSecretFileExists(t, h, "httpadmin") {
		t.Fatal("anonymous adoption wrote a secret")
	}
}

func TestAdoptServerHTTPValidationAndConflict(t *testing.T) {
	h := newHarness(t)
	allowAdoption(h, nil)
	insertManagementServer(t, h, "managed", engineMySQL, managementManaged)
	srv := newAdminServer(t, h)
	confirm := adoptInput("confirmhttp", engineMySQL, managementAdopted, adoptMySQLDSN)
	confirm.Confirm = "other"
	mode := adoptInput("modehttp", engineMySQL, managementManaged, adoptMySQLDSN)
	dsn := adoptInput("dsnhttp", engineMySQL, managementAdopted, "not-a-dsn")
	cases := []struct {
		in     AdoptServerInput
		code   string
		status int
	}{
		{confirm, CodeConfirmInvalid, http.StatusUnprocessableEntity},
		{mode, CodeServerAdoptInvalid, http.StatusUnprocessableEntity},
		{dsn, CodeDSNInvalid, http.StatusUnprocessableEntity},
		{adoptInput("managed", engineMySQL, managementAdopted, adoptMySQLDSN),
			CodeServerConflict, http.StatusConflict},
	}
	for _, tc := range cases {
		resp, err := http.Post(srv.URL+"/servers", "application/json",
			bytes.NewReader(adoptHTTPBody(t, tc.in)))
		if err != nil {
			t.Fatalf("post %s: %v", tc.in.ID, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != tc.status {
			t.Fatalf("%s status = %d, body = %s", tc.in.ID, resp.StatusCode, body)
		}
		var failure apiErrorBody
		if err := json.Unmarshal(body, &failure); err != nil || failure.Error.Code != tc.code {
			t.Fatalf("%s code = %q, want %s (%v, %s)", tc.in.ID, failure.Error.Code, tc.code, err, body)
		}
	}
}

func TestAdoptServerHTTPVerificationFailure(t *testing.T) {
	h := newHarness(t)
	denyAdoption(h, coded(CodeUnreachable, "connection refused"))
	srv := newAdminServer(t, h)
	in := adoptInput("httpfail", engineMySQL, managementAdopted, adoptMySQLDSN)
	resp, err := http.Post(srv.URL+"/servers", "application/json",
		bytes.NewReader(adoptHTTPBody(t, in)))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var failure apiErrorBody
	if err := json.NewDecoder(resp.Body).Decode(&failure); err != nil || failure.Error.Code != CodeUnreachable {
		t.Fatalf("failure = %+v err=%v", failure, err)
	}
	if serverSecretFileExists(t, h, in.ID) {
		t.Fatal("failed HTTP adoption wrote a secret")
	}
	if _, err := h.module.servers.GetServer(context.Background(), in.ID); codeOf(err) != CodeServerNotFound {
		t.Fatalf("failed HTTP adoption persisted a server: %v", err)
	}
}

func TestAdoptServerHTTPSuccessNoLeak(t *testing.T) {
	h := newHarness(t)
	allowAdoption(h, nil)
	srv := newAdminServer(t, h)
	in := adoptInput("httpadopted", engineMySQL, managementReadonly, adoptMySQLDSN)
	resp, err := http.Post(srv.URL+"/servers", "application/json",
		bytes.NewReader(adoptHTTPBody(t, in)))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.StatusCode, raw)
	}
	if strings.Contains(string(raw), "adopt-secret-123") || strings.Contains(string(raw), "mysql://") {
		t.Fatalf("response leaked the dsn: %s", raw)
	}
	var result struct {
		Server Server `json:"server"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if result.Server.ID != in.ID || result.Server.ManagementMode != managementReadonly ||
		!result.Server.HasAdminSecret {
		t.Fatalf("server = %+v", result.Server)
	}
	if !serverSecretFileExists(t, h, in.ID) {
		t.Fatal("successful HTTP adoption did not write a secret")
	}
}
