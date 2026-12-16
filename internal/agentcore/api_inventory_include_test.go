package agentcore

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/pkg/agentapi"
)

func TestAPIInventoryIncludeSections(t *testing.T) {
	inventoryTestRoot(t)
	s, _ := newInventoryAPIServer(t)

	rec := inventoryRequest(t, s, http.MethodGet, "?include=sites,apps", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	inv := dataAs[agentapi.Inventory](t, envelopeOf(t, rec))
	if got, want := strings.Join(siteIDs(inv), ","), "blog,shop"; got != want {
		t.Fatalf("sites = %q, want %q (00-common.conf excluded)", got, want)
	}
	if got, want := strings.Join(appIDs(inv), ","), "nginx,redis"; got != want {
		t.Fatalf("apps = %q, want %q", got, want)
	}
	if inv.Counts.Sites != 2 || inv.Counts.Apps != 2 {
		t.Fatalf("counts = %+v", inv.Counts)
	}
	if inventoryWarning(inv, agentapi.WarningServicesNotImplemented) {
		t.Fatal("services warning must not appear unless services was included")
	}
	etagComma := rec.Header().Get("ETag")

	// The repeated-parameter spelling is the same request: same cache entry,
	// same validator.
	rec = inventoryRequest(t, s, http.MethodGet, "?include=sites&include=apps", nil)
	if got := rec.Header().Get("ETag"); got != etagComma {
		t.Fatalf("include spelled twice got ETag %q, want %q", got, etagComma)
	}
	if got, want := strings.Join(siteIDs(dataAs[agentapi.Inventory](t, envelopeOf(t, rec))), ","), "blog,shop"; got != want {
		t.Fatalf("repeated include sites = %q, want %q", got, want)
	}
}

func TestAPIInventoryIncludePlaceholders(t *testing.T) {
	inventoryTestRoot(t)
	s, _ := newInventoryAPIServer(t)

	// services/containers are honest placeholders: 200, zeroed, with a warning.
	rec := inventoryRequest(t, s, http.MethodGet, "?include=services,containers", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("services/containers status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	inv := dataAs[agentapi.Inventory](t, envelopeOf(t, rec))
	if inv.Services == nil || *inv.Services != (agentapi.ServiceCounts{}) {
		t.Fatalf("services = %+v, want a zeroed object", inv.Services)
	}
	if inv.Containers == nil || *inv.Containers != (agentapi.ContainerCounts{}) {
		t.Fatalf("containers = %+v, want a zeroed object", inv.Containers)
	}
	for _, code := range []string{agentapi.WarningServicesNotImplemented, agentapi.WarningContainersNotImplemented} {
		if !inventoryWarning(inv, code) {
			t.Fatalf("warnings %v are missing %q", inv.Warnings, code)
		}
	}
	if inv.Sites != nil || inv.Apps != nil {
		t.Fatal("only the requested sections may appear")
	}

	// An unknown section name is ignored, so it maps to the default document.
	plain := inventoryRequest(t, s, http.MethodGet, "", nil)
	bogus := inventoryRequest(t, s, http.MethodGet, "?include=bogus", nil)
	if plain.Header().Get("ETag") != bogus.Header().Get("ETag") {
		t.Fatalf("unknown include must reuse the default document: %q vs %q",
			plain.Header().Get("ETag"), bogus.Header().Get("ETag"))
	}
}
