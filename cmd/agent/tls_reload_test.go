package main

// The SIGHUP loop without the process-global signal call: a channel drives it,
// so the test can prove one signal causes exactly one reload and cancellation
// ends the goroutine.

import (
	"context"
	"io"
	"log/slog"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestReloadOnSignalOncePerSignal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sig := make(chan os.Signal, 1)
	called := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		reloadOnSignal(ctx, func() bool { return true },
			func() error { called <- struct{}{}; return nil },
			sig, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()

	sig <- syscall.SIGHUP
	select {
	case <-called:
	case <-time.After(2 * time.Second):
		t.Fatal("SIGHUP did not trigger a reload")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("reload loop did not stop with the context")
	}
}

func TestReloadOnSignalSkipsLoopback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sig := make(chan os.Signal, 1)
	called := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		reloadOnSignal(ctx, func() bool { return false },
			func() error { called <- struct{}{}; return nil },
			sig, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	sig <- syscall.SIGHUP
	select {
	case <-called:
		t.Fatal("a loopback listener reloaded TLS material")
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	<-done
}
