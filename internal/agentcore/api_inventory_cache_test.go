package agentcore

import (
	"net/http"
	"testing"
	"time"
)

func TestAPIInventoryConditionalAndFresh(t *testing.T) {
	inventoryTestRoot(t)
	s, clock := newInventoryAPIServer(t)

	rec := inventoryRequest(t, s, http.MethodGet, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	etag1 := rec.Header().Get("ETag")

	// Matching validator: bodyless 304, ETag still advertised.
	rec = inventoryRequest(t, s, http.MethodGet, "", map[string]string{"If-None-Match": etag1})
	if rec.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("304 carried a body: %s", rec.Body)
	}
	if got := rec.Header().Get("ETag"); got != etag1 {
		t.Fatalf("304 ETag = %q, want %q", got, etag1)
	}
	// Weak validators compare equal (§7.1 style, same as capabilities).
	rec = inventoryRequest(t, s, http.MethodGet, "", map[string]string{"If-None-Match": "W/" + etag1})
	if rec.Code != http.StatusNotModified {
		t.Fatalf("weak validator status = %d, want 304", rec.Code)
	}
	// A non-matching validator still gets the document.
	rec = inventoryRequest(t, s, http.MethodGet, "", map[string]string{"If-None-Match": `"inv:n_inv:999"`})
	if rec.Code != http.StatusOK {
		t.Fatalf("stale validator status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("ETag"); got != etag1 {
		t.Fatalf("cache hit ETag = %q, want %q", got, etag1)
	}

	// fresh=1 bypasses the cache, so the revision — and the validator — moves.
	rec = inventoryRequest(t, s, http.MethodGet, "?fresh=1", map[string]string{"If-None-Match": etag1})
	if rec.Code != http.StatusOK {
		t.Fatalf("fresh status = %d, want 200", rec.Code)
	}
	etag2 := rec.Header().Get("ETag")
	if etag2 == etag1 {
		t.Fatalf("fresh=1 kept the etag %q", etag1)
	}
	// The rebuilt document is now the cached one.
	rec = inventoryRequest(t, s, http.MethodGet, "", nil)
	if got := rec.Header().Get("ETag"); got != etag2 {
		t.Fatalf("after fresh=1 cached ETag = %q, want %q", got, etag2)
	}

	// The 10s window expires on the same clock.
	clock.at = clock.at.Add(inventoryCacheTTL + time.Second)
	rec = inventoryRequest(t, s, http.MethodGet, "", nil)
	if got := rec.Header().Get("ETag"); got == etag2 {
		t.Fatalf("cache did not expire after %s", inventoryCacheTTL)
	}
}
