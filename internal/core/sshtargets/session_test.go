package sshtargets

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func waitSessionText(t *testing.T, sess *Session, marker string) string {
	t.Helper()
	var got strings.Builder
	deadline := time.After(8 * time.Second)
	for {
		select {
		case ev := <-sess.Events():
			if ev.Type == "output" {
				got.Write(ev.Data)
				if strings.Contains(got.String(), marker) {
					return got.String()
				}
				continue
			}
			if ev.Type == "exit" {
				t.Fatalf("session exited before %q: %+v (output %q)", marker, ev, got.String())
			}
		case <-deadline:
			t.Fatalf("no %q in output; got %q", marker, got.String())
		}
	}
}

func waitSessionExit(t *testing.T, sess *Session) Event {
	t.Helper()
	deadline := time.After(8 * time.Second)
	for {
		select {
		case ev := <-sess.Events():
			if ev.Type == "exit" {
				return ev
			}
		case <-deadline:
			t.Fatal("session did not exit")
		}
	}
}

func confirmedTarget(t *testing.T, svc *Service, fake *fakeSSH, password string) View {
	t.Helper()
	host, port := fake.hostPort(t)
	ctx := context.Background()
	created, err := svc.Create(ctx, Input{
		Name: "fake-" + host, Host: host, Port: port, User: "root",
		AuthType: AuthPassword, Secret: password,
	}, "admin")
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	probe, err := svc.Probe(ctx, created.ID)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	view, err := svc.ConfirmHostKey(ctx, created.ID, probe.Fingerprint)
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	_ = view
	return mustView(t, svc, created.ID)
}

func mustView(t *testing.T, svc *Service, id string) View {
	t.Helper()
	view, err := svc.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("get target: %v", err)
	}
	return view
}

func TestPasswordSessionEchoAndResize(t *testing.T) {
	svc, _ := newTestService(t)
	fake := newFakeSSH(t, "s3cret", nil)
	view := confirmedTarget(t, svc, fake, "s3cret")
	ctx := context.Background()

	sess, err := svc.OpenSession(ctx, view.ID, "admin", "1.2.3.4", 100, 30)
	if err != nil {
		t.Fatalf("open session: %v", err)
	}
	waitSessionText(t, sess, "fake-ssh>")
	if err := sess.Input([]byte("hello\n")); err != nil {
		t.Fatalf("input: %v", err)
	}
	waitSessionText(t, sess, "got:hello")
	if err := sess.Resize(120, 40); err != nil {
		t.Fatalf("resize: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if fake.cols.Load() == 120 && fake.rows.Load() == 40 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if fake.cols.Load() != 120 || fake.rows.Load() != 40 {
		t.Fatalf("remote pty = %dx%d, want 120x40", fake.cols.Load(), fake.rows.Load())
	}
	sess.Close("test_done")
	ev := waitSessionExit(t, sess)
	if ev.Reason != "test_done" {
		t.Fatalf("exit reason = %q", ev.Reason)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		svc.mu.Lock()
		live, active := len(svc.live), svc.active[view.ID]
		svc.mu.Unlock()
		if live == 0 && active == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("session was not removed from the manager")
}

func TestKeyAuthSession(t *testing.T) {
	privateKey, publicKey := privateKeyPEM(t)
	fake := newFakeSSH(t, "", publicKey)
	svc, _ := newTestService(t)
	host, port := fake.hostPort(t)
	ctx := context.Background()
	view, err := svc.Create(ctx, Input{
		Name: "keyed", Host: host, Port: port, User: "root",
		AuthType: AuthKey, Secret: privateKey,
	}, "admin")
	if err != nil {
		t.Fatalf("create key target: %v", err)
	}
	probe, err := svc.Probe(ctx, view.ID)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if _, err := svc.ConfirmHostKey(ctx, view.ID, probe.Fingerprint); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	sess, err := svc.OpenSession(ctx, view.ID, "admin", "127.0.0.1", 80, 24)
	if err != nil {
		t.Fatalf("open key session: %v", err)
	}
	defer sess.Close("test_done")
	waitSessionText(t, sess, "fake-ssh>")
}

func TestJumpChainOpensTargetSession(t *testing.T) {
	jump := newFakeSSH(t, "jump-pass", nil)
	target := newFakeSSH(t, "target-pass", nil)
	svc, _ := newTestService(t)
	ctx := context.Background()
	jumpView := confirmedTarget(t, svc, jump, "jump-pass")
	host, port := target.hostPort(t)
	view, err := svc.Create(ctx, Input{
		Name: "behind-jump", Host: host, Port: port, User: "root",
		AuthType: AuthPassword, Secret: "target-pass", ProxyJump: jumpView.ID,
	}, "admin")
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	probe, err := svc.Probe(ctx, view.ID)
	if err != nil {
		t.Fatalf("probe through jump: %v", err)
	}
	if _, err := svc.ConfirmHostKey(ctx, view.ID, probe.Fingerprint); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	sess, err := svc.OpenSession(ctx, view.ID, "admin", "127.0.0.1", 80, 24)
	if err != nil {
		t.Fatalf("open through jump: %v", err)
	}
	defer sess.Close("test_done")
	waitSessionText(t, sess, "fake-ssh>")
}

func TestHostKeyMismatchRefusesConnection(t *testing.T) {
	first := newFakeSSH(t, "pw", nil)
	second := newFakeSSH(t, "pw", nil)
	svc, _ := newTestService(t)
	ctx := context.Background()
	firstView := confirmedTarget(t, svc, first, "pw")
	host, port := second.hostPort(t)
	created, err := svc.Create(ctx, Input{
		Name: "moved", Host: host, Port: port, User: "root",
		AuthType: AuthPassword, Secret: "pw",
	}, "admin")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// Pin the first server's key to the second server without changing host or
	// port, which is exactly the stale-trust state a mismatch must refuse.
	if _, err := svc.Update(ctx, created.ID, Input{
		Name: created.Name, Host: host, Port: port, User: "root",
		AuthType: AuthPassword, Secret: "", KnownHosts: firstView.KnownHosts,
	}); err != nil {
		t.Fatalf("pin stale key: %v", err)
	}
	if _, err := svc.OpenSession(ctx, created.ID, "admin", "127.0.0.1", 80, 24); !errors.Is(err, ErrHostKeyMismatch) {
		t.Fatalf("open = %v, want ErrHostKeyMismatch", err)
	}
}

func TestWrongPasswordDoesNotLeakCredential(t *testing.T) {
	fake := newFakeSSH(t, "right-pass", nil)
	svc, _ := newTestService(t)
	host, port := fake.hostPort(t)
	ctx := context.Background()
	view, err := svc.Create(ctx, Input{
		Name: "wrong", Host: host, Port: port, User: "root",
		AuthType: AuthPassword, Secret: "wrong-pass",
	}, "admin")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	probe, err := svc.Probe(ctx, view.ID)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if _, err := svc.ConfirmHostKey(ctx, view.ID, probe.Fingerprint); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	_, err = svc.OpenSession(ctx, view.ID, "admin", "127.0.0.1", 80, 24)
	if !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("open = %v, want ErrAuthFailed", err)
	}
	if strings.Contains(err.Error(), "wrong-pass") {
		t.Fatal("credential leaked into the error")
	}
}

func TestEditKeepsConfirmedHostKeyWhenHostUnchanged(t *testing.T) {
	fake := newFakeSSH(t, "pw", nil)
	svc, _ := newTestService(t)
	view := confirmedTarget(t, svc, fake, "pw")
	if view.KnownHosts == "" {
		t.Fatal("confirm did not store a known_hosts line")
	}
	updated, err := svc.Update(context.Background(), view.ID, Input{
		Name: "renamed", Host: view.Host, Port: view.Port, User: "root",
		AuthType: AuthPassword, Secret: "",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.KnownHosts == "" || updated.HostFingerprint == "" {
		t.Fatalf("an edit without known_hosts cleared the confirmation: %+v", updated)
	}
}

func TestConfirmRejectsWrongFingerprint(t *testing.T) {
	fake := newFakeSSH(t, "pw", nil)
	svc, _ := newTestService(t)
	host, port := fake.hostPort(t)
	ctx := context.Background()
	view := createPasswordTarget(t, svc, host, port)
	if _, err := svc.Probe(ctx, view.ID); err != nil {
		t.Fatalf("probe: %v", err)
	}
	if _, err := svc.ConfirmHostKey(ctx, view.ID, "SHA256:not-the-key"); !errors.Is(err, ErrHostKeyMismatch) {
		t.Fatalf("confirm = %v, want ErrHostKeyMismatch", err)
	}
}

func TestMovingTargetClearsStaleHostKey(t *testing.T) {
	first := newFakeSSH(t, "pw", nil)
	second := newFakeSSH(t, "pw", nil)
	svc, _ := newTestService(t)
	view := confirmedTarget(t, svc, first, "pw")
	host, port := second.hostPort(t)
	updated, err := svc.Update(context.Background(), view.ID, Input{
		Name: view.Name, Host: host, Port: port, User: "root",
		AuthType: AuthPassword, Secret: "", KnownHosts: view.KnownHosts,
	})
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	if updated.KnownHosts != "" || updated.HostFingerprint != "" {
		t.Fatalf("moving the target kept the old key: %+v", updated)
	}
}
