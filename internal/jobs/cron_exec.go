package jobs

// The typed half of a cron run. A shell task keeps the old argv path; backup,
// url and log tasks are executed here, in the child, so the panel never opens a
// socket or deletes a file itself.

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	cronpkg "saopanel/internal/cron"
	"saopanel/pkg/protocol"
)

func runCronTask(ctx context.Context, spec Spec, rep ReportFunc, logw io.Writer) error {
	c := spec.Cron
	switch cronpkg.TaskType(c.Type) {
	case cronpkg.TypeBackup:
		return runBackupTask(ctx, *c, rep, logw)
	case cronpkg.TypeURL:
		return runURLCheck(ctx, spec, *c, rep, logw)
	case cronpkg.TypeLog:
		return runLogTask(ctx, *c, rep, logw)
	case cronpkg.TypeDatabaseBackup:
		// The agent's cron executor intercepts this type before a scope: it
		// creates a catalogue row and runs the database dump executor. A child
		// that saw it has no registry and must not guess a command.
		return fmt.Errorf("cron: database_backup runs in the agent, not the child")
	default:
		return fmt.Errorf("cron: unknown task type %q", c.Type)
	}
}

// runURLCheck performs one HTTP check. The status and the keyword are both
// asserted when configured; the elapsed time is printed so the history shows
// more than "ok".
func runURLCheck(ctx context.Context, spec Spec, c protocol.CronTask, rep ReportFunc, logw io.Writer) error {
	if err := cronpkg.CheckHTTPURL(c.URL, c.AllowPrivate); err != nil {
		return fmt.Errorf("url_check: %w", err)
	}
	timeout := time.Duration(spec.RuntimeMaxSec) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	client := &http.Client{
		Timeout:   timeout,
		Transport: guardTransport(c.AllowPrivate),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("stopped after 5 redirects")
			}
			return cronpkg.CheckHTTPURL(req.URL.String(), c.AllowPrivate)
		},
	}
	var body io.Reader
	if c.Body != "" {
		body = strings.NewReader(c.Body)
	}
	req, err := http.NewRequestWithContext(ctx, methodOrGet(c.Method), c.URL, body)
	if err != nil {
		return fmt.Errorf("url_check: %w", err)
	}
	for name, value := range c.Headers {
		req.Header.Set(name, value)
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", "saopanel-url-check/1.0")
	}
	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("url_check: %w", err)
	}
	defer resp.Body.Close()
	took := time.Since(started)
	fmt.Fprintf(logw, "%s %s -> %d in %s\n", req.Method, c.URL, resp.StatusCode, took)
	if want := expectedStatus(c.ExpectStatus); resp.StatusCode != want {
		return fmt.Errorf("url_check: status %d, want %d (in %s)", resp.StatusCode, want, took)
	}
	if c.ExpectContains == "" {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		rep(100, fmt.Sprintf("HTTP %d in %s", resp.StatusCode, took))
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("url_check: reading body: %w", err)
	}
	if !strings.Contains(string(raw), c.ExpectContains) {
		return fmt.Errorf("url_check: body does not contain %q (in %s)", c.ExpectContains, took)
	}
	rep(100, fmt.Sprintf("HTTP %d and keyword found in %s", resp.StatusCode, took))
	return nil
}

// guardTransport is the SSRF guard that survives DNS rebinding: the hostname is
// resolved here, every answer is checked, and the connection is made to the
// checked address rather than letting the kernel resolve it again.
func guardTransport(allowPrivate bool) *http.Transport {
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Transport{
		Proxy:                 nil,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		ForceAttemptHTTP2:     true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			return dialChecked(ctx, dialer, network, port, ips, allowPrivate)
		},
	}
}

func dialChecked(ctx context.Context, dialer *net.Dialer, network, port string,
	ips []netip.Addr, allowPrivate bool) (net.Conn, error) {
	var firstErr error
	for _, addr := range ips {
		if err := cronpkg.CheckIP(addr, allowPrivate); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(addr.String(), port))
		if err == nil {
			return conn, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	if firstErr == nil {
		firstErr = fmt.Errorf("host %s resolved to no usable address", network)
	}
	return nil, firstErr
}

func methodOrGet(method string) string {
	if method == "" {
		return http.MethodGet
	}
	return method
}

func expectedStatus(status int) int {
	if status == 0 {
		return http.StatusOK
	}
	return status
}
