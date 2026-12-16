package api

// Gate tests of the image export download. Kept out of
// nodes_docker_exports_test.go to stay inside the 400-line file budget.

import (
	"net/http"
	"testing"

	"saopanel/pkg/protocol"
)

// TestP4aAgentDockerImageExportDownloadAdminAndPolicy pins the two gates a
// download shares with the save: an administrator session and docker.enabled.
// A viewer, or a panel with Docker disabled, opens no stream and reaches no
// node.
func TestP4aAgentDockerImageExportDownloadAdminAndPolicy(t *testing.T) {
	const target = "/api/nodes/n1/v1/images/exports/nginx_1.25-20261204T070000Z.tar/download"

	client := &streamBFF{resp: p4aDockerExportResponse(http.StatusOK, "tar", nil)}
	rec := doDockerRole(t, newInventoryHandler(newProxyNodes(), client),
		"viewer", http.MethodGet, target, "")
	if rec.Code != http.StatusForbidden || decodedErrorCode(t, rec) != "admin_required" {
		t.Fatalf("viewer: status = %d code = %q", rec.Code, decodedErrorCode(t, rec))
	}
	if client.calls != 0 {
		t.Fatalf("a viewer opened a stream: bff calls = %d", client.calls)
	}

	client = &streamBFF{resp: p4aDockerExportResponse(http.StatusOK, "tar", nil)}
	rec = doDockerRole(t, newDockerPolicyHandler(&DockerPolicy{Enabled: false}, client),
		"admin", http.MethodGet, target, "")
	if rec.Code != http.StatusServiceUnavailable ||
		decodedErrorCode(t, rec) != protocol.CodeDockerDisabled {
		t.Fatalf("disabled: status = %d code = %q", rec.Code, decodedErrorCode(t, rec))
	}
	if client.calls != 0 {
		t.Fatalf("a disabled panel opened a stream: bff calls = %d", client.calls)
	}

	// The same request as an administrator on an enabled panel still streams.
	client = &streamBFF{resp: p4aDockerExportResponse(http.StatusOK, "tar", nil)}
	rec = doDockerRole(t, newInventoryHandler(newProxyNodes(), client),
		"admin", http.MethodGet, target, "")
	if rec.Code != http.StatusOK || client.calls != 1 {
		t.Fatalf("admin: status = %d bff calls = %d", rec.Code, client.calls)
	}
}
