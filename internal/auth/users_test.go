package auth

import (
	"context"
	"errors"
	"testing"
)

const (
	testOperatorPass = "Operator#12345"
	testViewerPass   = "Viewer#12345"
	testSecondPass   = "Second#12345"
)

func setupAdmin(t *testing.T) (*Service, context.Context) {
	t.Helper()
	svc := newService(t)
	ctx := context.Background()
	if _, err := svc.Setup(ctx, "admin", "saopanel2026"); err != nil {
		t.Fatalf("setup: %v", err)
	}
	return svc, ctx
}

func TestCreateAndListUsers(t *testing.T) {
	svc, ctx := setupAdmin(t)
	op, err := svc.CreateUser(ctx, "admin", UserCreate{
		Username: "alice", Password: testOperatorPass, Role: RoleOperator,
	})
	if err != nil {
		t.Fatalf("create operator: %v", err)
	}
	if op.Role != RoleOperator || op.Disabled {
		t.Fatalf("operator = %+v", op)
	}
	if _, err := svc.CreateUser(ctx, "admin", UserCreate{
		Username: "alice", Password: testViewerPass, Role: RoleViewer,
	}); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("duplicate err = %v", err)
	}
	if _, err := svc.CreateUser(ctx, "admin", UserCreate{
		Username: "bob", Password: "short", Role: RoleViewer,
	}); !errors.Is(err, ErrPasswordPolicy) {
		t.Fatalf("weak password err = %v", err)
	}
	if _, err := svc.CreateUser(ctx, "admin", UserCreate{
		Username: "bob", Password: testViewerPass, Role: "root",
	}); !errors.Is(err, ErrRoleInvalid) {
		t.Fatalf("role err = %v", err)
	}
	users, err := svc.ListUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 2 {
		t.Fatalf("users = %d, want 2", len(users))
	}
}

func TestViewerLoginAndDisabledRejection(t *testing.T) {
	svc, ctx := setupAdmin(t)
	viewer, err := svc.CreateUser(ctx, "admin", UserCreate{
		Username: "carol", Password: testViewerPass, Role: RoleViewer,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.Login(ctx, LoginInput{Username: "carol", Password: testViewerPass,
		IP: "127.0.0.1", UserAgent: "test"})
	if err != nil {
		t.Fatalf("viewer login: %v", err)
	}
	if res.User.Role != RoleViewer {
		t.Fatalf("role = %q", res.User.Role)
	}

	disabled := true
	if _, err := svc.UpdateUser(ctx, "admin", viewer.ID, UserPatch{Disabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Login(ctx, LoginInput{Username: "carol", Password: testViewerPass,
		IP: "127.0.0.1", UserAgent: "test"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("disabled login err = %v", err)
	}
	if _, ok, _ := svc.Session(ctx, res.Token); ok {
		t.Fatal("disabled account must lose its existing session")
	}
}

func TestRoleChangeAppliesToExistingSession(t *testing.T) {
	svc, ctx := setupAdmin(t)
	viewer, err := svc.CreateUser(ctx, "admin", UserCreate{
		Username: "dave", Password: testViewerPass, Role: RoleViewer,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.Login(ctx, LoginInput{Username: "dave", Password: testViewerPass,
		IP: "10.0.0.1", UserAgent: "test"})
	if err != nil {
		t.Fatal(err)
	}
	role := RoleOperator
	if _, err := svc.UpdateUser(ctx, "admin", viewer.ID, UserPatch{Role: &role}); err != nil {
		t.Fatal(err)
	}
	u, ok, err := svc.Session(ctx, res.Token)
	if err != nil || !ok {
		t.Fatalf("session = %v %v", ok, err)
	}
	if u.Role != RoleOperator {
		t.Fatalf("session role = %q, want operator", u.Role)
	}
}

func TestLastAdminProtection(t *testing.T) {
	svc, ctx := setupAdmin(t)
	users, _ := svc.ListUsers(ctx)
	adminID := users[0].ID

	viewer := RoleViewer
	if _, err := svc.UpdateUser(ctx, "admin", adminID, UserPatch{Role: &viewer}); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("demote last admin err = %v", err)
	}
	disabled := true
	if _, err := svc.UpdateUser(ctx, "admin", adminID, UserPatch{Disabled: &disabled}); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("disable last admin err = %v", err)
	}
	second, err := svc.CreateUser(ctx, "admin", UserCreate{
		Username: "admin2", Password: testSecondPass, Role: RoleAdmin,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateUser(ctx, "admin", adminID, UserPatch{Role: &viewer}); err != nil {
		t.Fatalf("demote with a second admin: %v", err)
	}
	if _, err := svc.UpdateUser(ctx, "admin", second.ID, UserPatch{Disabled: &disabled}); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("disable last admin after demote err = %v", err)
	}
	if err := svc.DeleteUser(ctx, "admin2", second.ID, adminID); err != nil {
		t.Fatalf("delete non-admin: %v", err)
	}
}

func TestDeleteSelfAndPasswordReset(t *testing.T) {
	svc, ctx := setupAdmin(t)
	users, _ := svc.ListUsers(ctx)
	adminID := users[0].ID
	if err := svc.DeleteUser(ctx, "admin", adminID, adminID); !errors.Is(err, ErrCannotDeleteSelf) {
		t.Fatalf("delete self err = %v", err)
	}
	viewer, err := svc.CreateUser(ctx, "admin", UserCreate{
		Username: "erin", Password: testViewerPass, Role: RoleViewer,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.Login(ctx, LoginInput{Username: "erin", Password: testViewerPass,
		IP: "10.0.0.2", UserAgent: "test"})
	if err != nil {
		t.Fatal(err)
	}
	newPass := "Reset#12345"
	if _, err := svc.AdminResetPassword(ctx, adminID, viewer.ID, "saopanel2026", newPass, true); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := svc.Session(ctx, res.Token); ok {
		t.Fatal("password reset must revoke existing sessions")
	}
	if _, err := svc.Login(ctx, LoginInput{Username: "erin", Password: testViewerPass,
		IP: "10.0.0.2", UserAgent: "test"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password err = %v", err)
	}
	if _, err := svc.Login(ctx, LoginInput{Username: "erin", Password: newPass,
		IP: "10.0.0.2", UserAgent: "test"}); err != nil {
		t.Fatalf("new password login: %v", err)
	}
}
