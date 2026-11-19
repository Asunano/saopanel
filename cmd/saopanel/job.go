package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os/signal"
	"syscall"

	"saopanel/internal/jobs"
)

// runJobCmd is the child half of the job runtime: `saopanel job --spec <file>`.
// It is deliberately a separate command so a backup can run in its own process
// with its own cgroup (01 §2.7). It writes progress and exits; the parent owns
// the terminal status.
func runJobCmd(args []string) error {
	fs := flag.NewFlagSet("saopanel job", flag.ContinueOnError)
	var spec string
	fs.StringVar(&spec, "spec", "", "path to the job spec written by the panel")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if spec == "" {
		return fmt.Errorf("usage: saopanel job --spec <file>")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	err := jobs.RunChild(ctx, spec)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("job canceled: %w", err)
	}
	return err
}
