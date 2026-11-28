package database

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
)

func TestManagementHTTPGate(t *testing.T) {
	h := newHarness(t)
	h.register(t)
	roleHandler := func(role string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if role != "" {
				r = r.WithContext(approval.WithRole(r.Context(), role))
			}
			h.module.HTTP().ServeHTTP(w, r)
		})
	}
	anon := httptest.NewServer(roleHandler(""))
	defer anon.Close()
	admin := httptest.NewServer(roleHandler("admin"))
	defer admin.Close()

	resp, err := http.Get(anon.URL + "/databases/app/management")
	if err != nil {
		t.Fatalf("anonymous request: %v", err)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("anonymous management status = %d", resp.StatusCode)
	}
	resp.Body.Close()
	resp, err = http.Post(admin.URL+"/databases/app/management/enable", "application/json",
		strings.NewReader(`{"confirm":"app"}`))
	if err != nil {
		t.Fatalf("enable request: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("enable status = %d", resp.StatusCode)
	}
	resp.Body.Close()
	resp, err = http.Get(admin.URL + "/databases/app/management")
	if err != nil {
		t.Fatalf("status request: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("management status = %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestManagementGateSQLite(t *testing.T) {
	h := newHarness(t)
	h.register(t)
	ctx := approval.WithRole(context.Background(), "admin")

	if _, err := h.module.EnableManagement(ctx, "app", "", "app"); err != nil {
		t.Fatalf("enable: %v", err)
	}
	info, err := h.module.Management(ctx, "app")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !info.Source.ManagementEnabled || info.AdminCredentialRequired || !info.Supported {
		t.Fatalf("management info = %+v", info)
	}
	if info.Source.ManagedAt.IsZero() {
		t.Fatal("managed_at was not set")
	}
	if _, err := h.module.DisableManagement(ctx, "app"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	info, err = h.module.Management(ctx, "app")
	if err != nil {
		t.Fatalf("status after disable: %v", err)
	}
	if info.Source.ManagementEnabled {
		t.Fatal("management remained enabled")
	}
}

func TestManagementRequiresAdminAndConfirm(t *testing.T) {
	h := newHarness(t)
	h.register(t)
	if _, err := h.module.EnableManagement(context.Background(), "app", "", "app"); codeOf(err) != CodeAdminRequired {
		t.Fatalf("non-admin error = %v", err)
	}
	ctx := approval.WithRole(context.Background(), "admin")
	if _, err := h.module.EnableManagement(ctx, "app", "", "wrong"); codeOf(err) != CodeConfirmInvalid {
		t.Fatalf("wrong confirm error = %v", err)
	}
	if _, err := h.module.EnableManagement(ctx, "app", "unexpected", "app"); codeOf(err) != CodeManagementUnsupported {
		t.Fatalf("sqlite admin dsn error = %v", err)
	}
}

func TestPurgeRemovesAdminSecret(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	src, err := h.module.st.Insert(ctx, Source{
		ID: "remote", Engine: engineMySQL, DisplayName: "Remote", DSNRedacted: "mysql://reader:***@host/db",
		HasSecret: true, ReadOnly: true,
	})
	if err != nil {
		t.Fatalf("insert remote: %v", err)
	}
	roTmp, roFinal, err := h.module.stageSecret(src.ID, "readonly-dsn")
	if err != nil {
		t.Fatalf("stage readonly secret: %v", err)
	}
	if err := renameSecret(roTmp, roFinal); err != nil {
		t.Fatalf("store readonly secret: %v", err)
	}
	adminTmp, adminFinal, err := h.module.stageAdminSecret(src.ID, "admin-dsn")
	if err != nil {
		t.Fatalf("stage admin secret: %v", err)
	}
	if err := renameSecret(adminTmp, adminFinal); err != nil {
		t.Fatalf("store admin secret: %v", err)
	}
	if _, err := h.module.st.SetManagement(ctx, src.ID, true, true); err != nil {
		t.Fatalf("set management: %v", err)
	}
	adminPath, _ := h.module.adminSecretPath(src.ID)
	if _, err := os.Stat(adminPath); err != nil {
		t.Fatalf("admin secret: %v", err)
	}
	if err := h.module.Unregister(ctx, src.ID); err != nil {
		t.Fatalf("unregister: %v", err)
	}
	if _, err := os.Stat(adminPath); err != nil {
		t.Fatalf("admin secret removed by soft delete: %v", err)
	}
	if err := h.module.PurgeTrash(ctx, src.ID, src.ID); err != nil {
		t.Fatalf("purge: %v", err)
	}
	if _, err := os.Stat(adminPath); !os.IsNotExist(err) {
		t.Fatalf("admin secret still exists after purge: %v", err)
	}
}
