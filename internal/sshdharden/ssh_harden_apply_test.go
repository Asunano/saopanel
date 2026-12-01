package sshdharden

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestSSHApplyWritesManagedConfigBackupsAndState(t *testing.T) {
	f := newFixture(t)
	got, err := f.mgr.Harden(context.Background(), hardenRequest(2222))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !got.Changed || !got.Reloaded || got.RolledBack {
		t.Fatalf("result = %+v", got)
	}
	if got.BackupDir == "" || len(got.BackupFiles) < 1 {
		t.Fatalf("backup = dir %q files %v", got.BackupDir, got.BackupFiles)
	}
	if !got.EscapeUntil.After(f.now) {
		t.Fatalf("escape until = %v", got.EscapeUntil)
	}
	main, _ := os.ReadFile(f.main)
	if !strings.Contains(string(main), managedBegin) || !strings.Contains(string(main), "Include "+got.ManagedPath) {
		t.Fatalf("main config missing managed include:\n%s", main)
	}
	if hasActivePort(main, 22) {
		t.Fatalf("main config still has active Port 22:\n%s", main)
	}
	managed, err := os.ReadFile(got.ManagedPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Port 2222", "Port 22", "PermitRootLogin no",
		"PasswordAuthentication no", "KbdInteractiveAuthentication no",
		"PubkeyAuthentication yes",
	} {
		if !strings.Contains(string(managed), want) {
			t.Fatalf("managed config missing %q:\n%s", want, managed)
		}
	}
	if _, err := os.Stat(statePath(f.state)); err != nil {
		t.Fatalf("escape state missing: %v", err)
	}
	if runtime.GOOS != "windows" {
		for _, path := range got.BackupFiles {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Fatalf("backup %s mode = %o", path, info.Mode().Perm())
			}
		}
	}
}

func hasActivePort(main []byte, port int) bool {
	for _, line := range strings.Split(string(main), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) >= 2 && strings.EqualFold(fields[0], "Port") && fields[1] == fmt.Sprint(port) {
			return true
		}
	}
	return false
}

func TestSSHApplyIsIdempotent(t *testing.T) {
	f := newFixture(t)
	if _, err := f.mgr.Harden(context.Background(), hardenRequest(2222)); err != nil {
		t.Fatal(err)
	}
	second, err := f.mgr.Harden(context.Background(), hardenRequest(2222))
	if codeOf(err) != protocol.CodeSSHNoChanges {
		t.Fatalf("second apply = %+v, err = %v", second, err)
	}
	if second.RolledBack || second.Changed {
		t.Fatalf("second apply result = %+v", second)
	}
}

func TestSSHDryRunReportsChangedWithoutWriting(t *testing.T) {
	f := newFixture(t)
	before, err := os.ReadFile(f.main)
	if err != nil {
		t.Fatal(err)
	}
	req := hardenRequest(2222)
	req.DryRun = true
	got, err := f.mgr.Harden(context.Background(), req)
	if err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	if !got.Changed {
		t.Fatalf("dry-run changed = false: %+v", got)
	}
	after, err := os.ReadFile(f.main)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("dry-run wrote the main SSH config")
	}
	if _, err := os.Stat(filepath.Join(f.root, "saopanel", "99-hardening.conf")); !os.IsNotExist(err) {
		t.Fatalf("dry-run wrote the managed config: %v", err)
	}
}

func TestSSHPortOnlyApplyPreservesPriorAuthHardening(t *testing.T) {
	f := newFixture(t)
	if _, err := f.mgr.Harden(context.Background(), hardenRequest(2222)); err != nil {
		t.Fatal(err)
	}
	req := protocol.SSHHardenRequest{Port: 2223}
	if _, err := f.mgr.Harden(context.Background(), req); err != nil {
		t.Fatalf("port-only apply: %v", err)
	}
	managed := filepath.Join(f.root, "saopanel", "99-hardening.conf")
	body, err := os.ReadFile(managed)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Port 2223", "Port 2222", "PermitRootLogin no", "PasswordAuthentication no"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("auth hardening lost; missing %q:\n%s", want, body)
		}
	}
}

func TestSSHApplyRejectsMissingKeyBeforeWriting(t *testing.T) {
	f := newFixture(t)
	if err := os.Remove(filepath.Join(f.home, ".ssh", "authorized_keys")); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(f.main)
	req := hardenRequest(2222)
	req.DryRun = true
	got, err := f.mgr.Harden(context.Background(), req)
	if codeOf(err) != protocol.CodeSSHPublicKeyMissing {
		t.Fatalf("err = %v, result = %+v", err, got)
	}
	after, _ := os.ReadFile(f.main)
	if string(before) != string(after) {
		t.Fatal("missing-key plan modified config")
	}
}

func TestSSHApplyRejectsPortInIncludedFile(t *testing.T) {
	f := newFixture(t)
	extra := filepath.Join(f.root, "extra.conf")
	writeTestFile(t, extra, "Port 2200\n", 0o644)
	writeTestFile(t, f.main, "Include extra.conf\nPort 22\n", 0o644)
	got, err := f.mgr.Harden(context.Background(), hardenRequest(2222))
	if codeOf(err) != protocol.CodeSSHIncludePortUnsupported {
		t.Fatalf("err = %v, result = %+v", err, got)
	}
}

func TestSSHApplyRefusesMatchBlocksWhenDisablingAuth(t *testing.T) {
	f := newFixture(t)
	writeTestFile(t, f.main, "Port 22\nMatch User backup\n  PasswordAuthentication yes\n", 0o644)
	got, err := f.mgr.Harden(context.Background(), hardenRequest(2222))
	if codeOf(err) != protocol.CodeSSHConfigInvalid {
		t.Fatalf("err = %v, result = %+v", err, got)
	}
	body, _ := os.ReadFile(f.main)
	if strings.Contains(string(body), managedBegin) {
		t.Fatal("refused apply still wrote managed config")
	}
}

func TestSSHValidateFailureRestoresFiles(t *testing.T) {
	f := newFixture(t)
	before, _ := os.ReadFile(f.main)
	var tests int
	f.runner.fn = func(name string, args []string) (string, error) {
		if strings.HasSuffix(name, "sshd") && len(args) > 0 && args[0] == "-t" {
			tests++
			if tests == 2 {
				return "bad config line 9", errors.New("exit 1")
			}
		}
		return fakeHost(name, args)
	}
	got, err := f.mgr.Harden(context.Background(), hardenRequest(2222))
	if codeOf(err) != protocol.CodeSSHValidateFailed || !got.RolledBack {
		t.Fatalf("err = %v, result = %+v", err, got)
	}
	after, _ := os.ReadFile(f.main)
	if string(before) != string(after) {
		t.Fatalf("main not restored:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if _, err := os.Stat(filepath.Join(f.root, "saopanel", "99-hardening.conf")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("managed file not removed: %v", err)
	}
	for _, call := range f.runner.calls() {
		if strings.Contains(call, "systemctl reload") {
			t.Fatalf("reload ran after failed validation: %v", f.runner.calls())
		}
	}
}

func TestSSHReloadFailureRestoresAndReloadsOld(t *testing.T) {
	f := newFixture(t)
	before, _ := os.ReadFile(f.main)
	var reloads int
	f.runner.fn = func(name string, args []string) (string, error) {
		if strings.HasSuffix(name, "systemctl") {
			reloads++
			if reloads == 1 {
				return "Job for ssh.service failed", errors.New("exit 1")
			}
			return "", nil
		}
		return fakeHost(name, args)
	}
	got, err := f.mgr.Harden(context.Background(), hardenRequest(2222))
	if codeOf(err) != protocol.CodeSSHReloadFailed || !got.RolledBack {
		t.Fatalf("err = %v, result = %+v", err, got)
	}
	after, _ := os.ReadFile(f.main)
	if string(before) != string(after) {
		t.Fatal("main not restored after reload failure")
	}
	if reloads != 2 {
		t.Fatalf("reloads = %d, want failed reload + old reload", reloads)
	}
}
