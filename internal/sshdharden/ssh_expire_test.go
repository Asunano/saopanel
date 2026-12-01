package sshdharden

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

func TestSSHExpireRemovesOldPortAfterWindow(t *testing.T) {
	f := newFixture(t)
	got, err := f.mgr.Harden(context.Background(), hardenRequest(2222))
	if err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(25 * time.Hour)
	if err := f.mgr.Expire(context.Background()); err != nil {
		t.Fatalf("expire: %v", err)
	}
	managed, err := os.ReadFile(got.ManagedPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(managed), "Port 2222") || strings.Contains(string(managed), "Port 22\n") {
		t.Fatalf("managed config after expiry:\n%s", managed)
	}
	if _, err := os.Stat(statePath(f.state)); !os.IsNotExist(err) {
		t.Fatalf("escape state still present: %v", err)
	}
}

func TestSSHExpireWaitsBeforeWindow(t *testing.T) {
	f := newFixture(t)
	got, err := f.mgr.Harden(context.Background(), hardenRequest(2222))
	if err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Hour)
	if err := f.mgr.Expire(context.Background()); err != nil {
		t.Fatalf("expire before deadline: %v", err)
	}
	managed, _ := os.ReadFile(got.ManagedPath)
	if !strings.Contains(string(managed), "Port 22\n") {
		t.Fatalf("old port removed too early:\n%s", managed)
	}
	if _, err := os.Stat(statePath(f.state)); err != nil {
		t.Fatalf("escape state removed too early: %v", err)
	}
}

func TestSSHRequestValidation(t *testing.T) {
	cases := []struct {
		name string
		req  protocol.SSHHardenRequest
		code string
	}{
		{"port zero", protocol.SSHHardenRequest{Port: 0, DisablePassword: true, AdminUser: "deploy"}, protocol.CodeSSHPortInvalid},
		{"port high", protocol.SSHHardenRequest{Port: 70000, DisablePassword: true, AdminUser: "deploy"}, protocol.CodeSSHPortInvalid},
		{"root admin", protocol.SSHHardenRequest{Port: 22, DisableRoot: true, AdminUser: "root"}, protocol.CodeSSHUserInvalid},
		{"bad user", protocol.SSHHardenRequest{Port: 22, DisablePassword: true, AdminUser: "Bad User"}, protocol.CodeSSHUserInvalid},
		{"missing admin", protocol.SSHHardenRequest{Port: 22, DisablePassword: true}, protocol.CodeSSHUserInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newFixture(t).mgr.Harden(context.Background(), tc.req)
			if codeOf(err) != tc.code {
				t.Fatalf("err = %v, want %s", err, tc.code)
			}
		})
	}
}

func TestSSHConcurrentApplyIsBusy(t *testing.T) {
	f := newFixture(t)
	f.mgr.mu.Lock()
	_, err := f.mgr.Harden(context.Background(), hardenRequest(2222))
	f.mgr.mu.Unlock()
	if codeOf(err) != protocol.CodeSSHBusy {
		t.Fatalf("err = %v, want %s", err, protocol.CodeSSHBusy)
	}
}

func TestSSHUnavailableWhenHostToolsAreMissing(t *testing.T) {
	cases := []struct {
		name string
		set  func(*fixture)
		code string
	}{
		{
			name: "config",
			set:  func(f *fixture) { _ = os.Remove(f.main) },
			code: protocol.CodeSSHConfigMissing,
		},
		{
			name: "sshd",
			set: func(f *fixture) {
				f.mgr.opts.LookPath = func(string) (string, error) { return "", errors.New("missing") }
			},
			code: protocol.CodeSSHSshdMissing,
		},
		{
			name: "systemd",
			set: func(f *fixture) {
				f.mgr.opts.LookPath = func(name string) (string, error) {
					if name == "sshd" {
						return "/usr/sbin/sshd", nil
					}
					return "", errors.New("missing")
				}
			},
			code: protocol.CodeSSHSystemdMissing,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			tc.set(f)
			req := hardenRequest(2222)
			req.DryRun = true
			_, err := f.mgr.Harden(context.Background(), req)
			if codeOf(err) != tc.code {
				t.Fatalf("err = %v, want %s", err, tc.code)
			}
		})
	}
}
