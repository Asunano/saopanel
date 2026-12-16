package agentcore

// P4d-2 endpoint tests for the DSN write path: create stores the credential and
// answers has_secret, update replaces it only when a DSN is sent, delete removes
// it. Every test uses the real approval fixture root, so the file assertions are
// about the tree the server actually owns.

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/agentapi"
)

const databaseEndpointDSN = "postgres://saopanel:TOPSECRET@127.0.0.1:5432/app"

// secretPath is where the agent stores one server's DSN under the fixture root.
func secretPath(root, id string) string {
	return filepath.Join(root, "state", "secrets", "databases", id+".dsn")
}

func readSecret(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read secret %s: %v", path, err)
	}
	return string(raw)
}

func assertNoSecret(t *testing.T, root, id string) {
	t.Helper()
	if _, err := os.Stat(secretPath(root, id)); !os.IsNotExist(err) {
		t.Fatalf("secret file for %s survived: %v", id, err)
	}
}

func TestAPIDatabaseServerCreateWithDSN(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	in := databaseServerBody("pg-main")
	in.DSN = databaseEndpointDSN

	rec := fx.call(t, apiToolDatabaseWrite, http.MethodPost, apiPathDatabaseServers, jsonBytes(t, in), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d (%s)", rec.Code, rec.Body)
	}
	got := dataAs[agentapi.DatabaseServer](t, envelopeOf(t, rec))
	if !got.HasSecret || got.DSN != "" {
		t.Fatalf("created server = %+v", got)
	}
	if raw := readSecret(t, secretPath(fx.root, "pg-main")); raw != databaseEndpointDSN {
		t.Fatalf("stored DSN = %q", raw)
	}
	if row, err := fx.repo.GetServer(context.Background(), "pg-main"); err != nil ||
		row.SecretRef != "state/secrets/databases/pg-main.dsn" {
		t.Fatalf("row secret_ref = %+v, %v", row, err)
	}
	for _, forbidden := range []string{"TOPSECRET", `"dsn"`, "secret_ref"} {
		if strings.Contains(rec.Body.String(), forbidden) {
			t.Fatalf("create leaked %q: %s", forbidden, rec.Body)
		}
	}

	// The predicate is read back through both read shapes, not only the write
	// response.
	rec = fx.do(t, http.MethodGet, apiPathDatabaseServers+"/pg-main", nil, "")
	if get := dataAs[agentapi.DatabaseServer](t, envelopeOf(t, rec)); !get.HasSecret {
		t.Fatalf("GET has_secret = false: %+v", get)
	}
	rec = fx.do(t, http.MethodGet, apiPathDatabaseServers, nil, "")
	list := dataAs[agentapi.DatabaseServerList](t, envelopeOf(t, rec))
	if len(list.Items) != 1 || !list.Items[0].HasSecret {
		t.Fatalf("list = %+v", list)
	}
}

func TestAPIDatabaseServerCreateWithoutDSN(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	rec := fx.call(t, apiToolDatabaseWrite, http.MethodPost, apiPathDatabaseServers,
		jsonBytes(t, databaseServerBody("pg-main")), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d (%s)", rec.Code, rec.Body)
	}
	got := dataAs[agentapi.DatabaseServer](t, envelopeOf(t, rec))
	if got.HasSecret {
		t.Fatalf("a create without dsn reported has_secret: %+v", got)
	}
	assertNoSecret(t, fx.root, "pg-main")
	if row, err := fx.repo.GetServer(context.Background(), "pg-main"); err != nil || row.SecretRef != "" {
		t.Fatalf("row secret_ref = %+v, %v", row, err)
	}
}

// TestAPIDatabaseServerCreateRollsBackSecret fails the row write after the DSN
// was staged: the file must not outlive the refused row.
func TestAPIDatabaseServerCreateRollsBackSecret(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	for _, tc := range []struct {
		name string
		in   agentapi.DatabaseServer
	}{
		{"bad engine", func() agentapi.DatabaseServer {
			in := databaseServerBody("pg-main")
			in.Engine, in.DSN = "mysql", databaseEndpointDSN
			return in
		}()},
		{"bad dsn", func() agentapi.DatabaseServer {
			in := databaseServerBody("pg-main")
			in.DSN = "postgres://saopanel:TOPSECRET@127.0.0.1/app\x00"
			return in
		}()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := fx.call(t, apiToolDatabaseWrite, http.MethodPost, apiPathDatabaseServers,
				jsonBytes(t, tc.in), nil)
			wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
			if strings.Contains(rec.Body.String(), "TOPSECRET") {
				t.Fatalf("error leaked the DSN: %s", rec.Body)
			}
			assertNoSecret(t, fx.root, "pg-main")
		})
	}
}

// createServerWithDSN registers one server through the endpoint and fails the
// test unless it was created.
func createServerWithDSN(t *testing.T, fx *databaseWriteFixture, in agentapi.DatabaseServer) {
	t.Helper()
	rec := fx.call(t, apiToolDatabaseWrite, http.MethodPost, apiPathDatabaseServers, jsonBytes(t, in), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d (%s)", rec.Code, rec.Body)
	}
}

// renamedServerBody is one valid update that does not carry a DSN.
func renamedServerBody() agentapi.DatabaseServer {
	in := databaseServerBody("pg-main")
	in.Name = "Renamed"
	return in
}

// TestAPIDatabaseServerUpdatePreservesSecret pins the absent-DSN half: a PUT
// must carry the registered reference over, never clear it.
func TestAPIDatabaseServerUpdatePreservesSecret(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	created := databaseServerBody("pg-main")
	created.DSN = databaseEndpointDSN
	createServerWithDSN(t, fx, created)

	rec := fx.call(t, apiToolDatabaseWrite, http.MethodPut,
		apiPathDatabaseServers+"/pg-main", jsonBytes(t, renamedServerBody()),
		map[string]string{"If-Match": `"db:pg-main:1"`})
	if rec.Code != http.StatusOK {
		t.Fatalf("preserve PUT = %d (%s)", rec.Code, rec.Body)
	}
	if got := dataAs[agentapi.DatabaseServer](t, envelopeOf(t, rec)); !got.HasSecret {
		t.Fatal("a PUT without dsn cleared has_secret")
	}
	if raw := readSecret(t, secretPath(fx.root, "pg-main")); raw != databaseEndpointDSN {
		t.Fatalf("a PUT without dsn rewrote the secret: %q", raw)
	}
}

// TestAPIDatabaseServerUpdateReplacesSecret covers the present-DSN half and a
// rejected replacement: the file changes only when the whole request is valid.
func TestAPIDatabaseServerUpdateReplacesSecret(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	created := databaseServerBody("pg-main")
	created.DSN = databaseEndpointDSN
	createServerWithDSN(t, fx, created)

	path := apiPathDatabaseServers + "/pg-main"
	replaced := renamedServerBody()
	replaced.DSN = "postgres://saopanel:NEWSECRET@127.0.0.1:5432/app"
	// A stale version is refused before the DSN is staged.
	rec := fx.call(t, apiToolDatabaseWrite, http.MethodPut, path, jsonBytes(t, replaced),
		map[string]string{"If-Match": `"db:pg-main:2"`})
	wantAPIError(t, rec, http.StatusConflict, codeVersionConflict)
	if raw := readSecret(t, secretPath(fx.root, "pg-main")); raw != databaseEndpointDSN {
		t.Fatalf("a stale PUT changed the secret: %q", raw)
	}
	rec = fx.call(t, apiToolDatabaseWrite, http.MethodPut, path, jsonBytes(t, replaced),
		map[string]string{"If-Match": `"db:pg-main:1"`})
	if rec.Code != http.StatusOK {
		t.Fatalf("replace PUT = %d (%s)", rec.Code, rec.Body)
	}
	if got := dataAs[agentapi.DatabaseServer](t, envelopeOf(t, rec)); !got.HasSecret {
		t.Fatal("a PUT with dsn reported has_secret=false")
	}
	if raw := readSecret(t, secretPath(fx.root, "pg-main")); raw != replaced.DSN {
		t.Fatalf("secret was not replaced: %q", raw)
	}
	row, err := fx.repo.GetServer(context.Background(), "pg-main")
	if err != nil || row.SecretRef != "state/secrets/databases/pg-main.dsn" ||
		row.ResourceVersion != 2 || row.Name != "Renamed" {
		t.Fatalf("row after replace = %+v, %v", row, err)
	}
	for _, forbidden := range []string{"NEWSECRET", "TOPSECRET", `"dsn"`} {
		if strings.Contains(rec.Body.String(), forbidden) {
			t.Fatalf("update leaked %q: %s", forbidden, rec.Body)
		}
	}

	bad := renamedServerBody()
	bad.DSN = "postgres://saopanel:NEWSECRET@127.0.0.1/app\x00"
	rec = fx.call(t, apiToolDatabaseWrite, http.MethodPut, path, jsonBytes(t, bad),
		map[string]string{"If-Match": `"db:pg-main:2"`})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	if raw := readSecret(t, secretPath(fx.root, "pg-main")); raw != replaced.DSN {
		t.Fatalf("a rejected dsn changed the file: %q", raw)
	}
	if row, err := fx.repo.GetServer(context.Background(), "pg-main"); err != nil || row.ResourceVersion != 2 {
		t.Fatalf("a rejected dsn moved the version: %+v, %v", row, err)
	}
}

func TestAPIDatabaseServerDeleteRemovesSecret(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	created := databaseServerBody("gone")
	created.DSN = databaseEndpointDSN
	rec := fx.call(t, apiToolDatabaseWrite, http.MethodPost, apiPathDatabaseServers, jsonBytes(t, created), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d (%s)", rec.Code, rec.Body)
	}
	path := apiPathDatabaseServers + "/gone?confirm=gone"
	rec = fx.call(t, apiToolDatabaseDelete, http.MethodDelete, path, nil,
		map[string]string{"If-Match": `"db:gone:1"`})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d (%s)", rec.Code, rec.Body)
	}
	assertNoSecret(t, fx.root, "gone")
	if _, err := fx.repo.GetServer(context.Background(), "gone"); err == nil {
		t.Fatal("the row survived the delete")
	}
}

// TestAPIDatabaseSecretStoreFailureHidesDSN forces the directory create to fail
// and checks both the response and the agent log: neither may repeat the value.
func TestAPIDatabaseSecretStoreFailureHidesDSN(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	blocked := filepath.Join(fx.root, "state", "blocked")
	if err := os.WriteFile(blocked, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("plant blocking file: %v", err)
	}
	var logBuf bytes.Buffer
	fx.s.log = slog.New(slog.NewTextHandler(&logBuf, nil))
	fx.s.dbsecrets.dir = filepath.Join(blocked, "databases")
	in := databaseServerBody("pg-main")
	in.DSN = databaseEndpointDSN

	rec := fx.call(t, apiToolDatabaseWrite, http.MethodPost, apiPathDatabaseServers, jsonBytes(t, in), nil)
	wantAPIError(t, rec, http.StatusInternalServerError, "internal")
	for _, text := range []string{rec.Body.String(), logBuf.String()} {
		if strings.Contains(text, "TOPSECRET") {
			t.Fatalf("store failure leaked the DSN: %q", text)
		}
	}
	if _, err := fx.repo.GetServer(context.Background(), "pg-main"); err == nil {
		t.Fatal("a failed secret write still created the row")
	}
}
