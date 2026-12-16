package main

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/core/store"
	"saopanel/internal/paths"
)

func TestAuthResetPasswordUsage(t *testing.T) {
	if err := runAuthCmd(nil); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("no args error = %v", err)
	}
}

func seedCLIPanelUser(t *testing.T, root string) {
	t.Helper()
	paths.SetRoot(root)
	t.Cleanup(func() { paths.SetRoot("") })
	if err := os.MkdirAll(paths.State(), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(context.Background(), paths.DB())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer db.Close()
	if _, err := auth.New(db.SQL()).Setup(context.Background(), "admin", "saopanel2026"); err != nil {
		t.Fatalf("setup: %v", err)
	}
}

func captureAuthCLIStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	runErr := fn()
	writer.Close()
	os.Stdout = old
	out, _ := io.ReadAll(reader)
	return string(out), runErr
}

func TestAuthResetPasswordPrintsTemporaryPasswordOnce(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root recovery requires uid 0")
	}
	root := t.TempDir()
	seedCLIPanelUser(t, root)
	out, runErr := captureAuthCLIStdout(t, func() error {
		return runAuthCmd([]string{"reset-password", "--username", "admin", "-root", root})
	})
	if runErr != nil {
		t.Fatalf("reset: %v", runErr)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "temporary password for admin: ") {
		t.Fatalf("stdout = %q", out)
	}
	password := strings.TrimPrefix(lines[0], "temporary password for admin: ")
	if len(password) < 10 {
		t.Fatalf("temporary password = %q", password)
	}

	db, err := store.Open(context.Background(), paths.DB())
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer db.Close()
	svc := auth.New(db.SQL())
	if _, err := svc.Login(context.Background(), auth.LoginInput{
		Username: "admin", Password: "saopanel2026",
	}); err == nil {
		t.Fatal("old password still works after root reset")
	}
	res, err := svc.Login(context.Background(), auth.LoginInput{
		Username: "admin", Password: password, IP: "127.0.0.1", UserAgent: "cli-test",
	})
	if err != nil {
		t.Fatalf("temporary password login: %v", err)
	}
	if !res.User.MustChangePassword {
		t.Fatal("root reset did not force rotation")
	}
}
