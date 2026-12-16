package agentcore

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/pkg/agentapi"
)

func TestInventoryWarningsDedupe(t *testing.T) {
	w := newInventoryWarnings()
	w.add("code", "first")
	w.add("code", "second")
	if len(w.list) != 1 || w.list[0].Message != "first" {
		t.Fatalf("warnings = %+v, want one entry", w.list)
	}
	if w.listOrNil() == nil {
		t.Fatal("listOrNil dropped a non-empty list")
	}
	if got := newInventoryWarnings().listOrNil(); got != nil {
		t.Fatalf("empty warnings = %v, want nil so omitempty drops the key", got)
	}
}

func TestInventoryEncodingMatchesWriteAPIJSON(t *testing.T) {
	// Same envelope, same bytes: the inventory handler buffers to enforce the
	// 4 MiB bound and must not change the wire format (HTML escaping, trailing
	// newline) that every other endpoint produces.
	env := agentapi.Envelope{
		OK: true,
		Data: agentapi.Inventory{
			NodeID: "n_inv",
			Warnings: []agentapi.Warning{{
				Code:    "probe",
				Message: "<not> an & escape",
			}},
		},
		RequestID: "req_encode_0001",
	}
	rec := httptest.NewRecorder()
	writeAPIJSON(rec, http.StatusOK, env)
	got, err := encodeAPIEnvelope(env)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rec.Body.Bytes(), got) {
		t.Fatalf("inventory encoding drifted:\n got %s\nwant %s", got, rec.Body.Bytes())
	}
}

func TestInventoryResponseLimit(t *testing.T) {
	if maxJSONResponseBytes != 4<<20 {
		t.Fatalf("maxJSONResponseBytes = %d, want 4 MiB (§2.6)", maxJSONResponseBytes)
	}
	// A body past the bound is refused as a sentinel error the handler maps to
	// a JSON 500, never streamed.
	_, err := encodeInventoryEnvelope(agentapi.Envelope{
		OK:        true,
		Data:      strings.Repeat("x", maxJSONResponseBytes),
		RequestID: "req_limit_0001",
	})
	if !errors.Is(err, errInventoryTooLarge) {
		t.Fatalf("oversized envelope error = %v, want errInventoryTooLarge", err)
	}
	body, err := encodeInventoryEnvelope(agentapi.Envelope{OK: true, RequestID: "req_limit_0002"})
	if err != nil || len(body) == 0 {
		t.Fatalf("small envelope = %d bytes, err %v", len(body), err)
	}
}
