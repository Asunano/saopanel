package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"time"
)

// healthBody is the slice of /api/health this command reads. It is a copy, not
// an import: cmd must not depend on internal/api's response struct, and a
// probe that only needs three fields should not fail when a fourth is added.
type healthBody struct {
	OK      bool   `json:"ok"`
	Version string `json:"version"`
	Commit  string `json:"commit"`
	DB      string `json:"db"`
}

// runHealthcheck is the container probe and the installer's readiness check.
//
// The image is FROM scratch (06 §4.1), so there is no curl or wget to call from
// a HEALTHCHECK: the binary has to be able to check itself. Exit 0 means
// "serving and the database answers", anything else exits 1 with the reason on
// stderr, which is exactly what Docker and `systemctl status` display.
func runHealthcheck(args []string) error {
	fs := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "panel address (host:port)")
	timeout := fs.Duration("timeout", 3*time.Second, "whole-request timeout")
	quiet := fs.Bool("quiet", false, "print nothing on success")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *timeout <= 0 {
		return fmt.Errorf("timeout must be positive, got %s", *timeout)
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	url := "http://" + *addr + "/api/health"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("health %s: %w", url, err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("health %s: %w", url, err)
	}
	defer resp.Body.Close()

	var body healthBody
	// 4 KiB ceiling: a probe must not be a way to make the binary allocate.
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&body); err != nil {
		return fmt.Errorf("health %s: status %d, unreadable body: %w", url, resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK || !body.OK {
		return fmt.Errorf("health %s: status %d ok=%t db=%s", url, resp.StatusCode, body.OK, body.DB)
	}
	if !*quiet {
		fmt.Printf("ok version=%s commit=%s db=%s\n", body.Version, body.Commit, body.DB)
	}
	return nil
}
