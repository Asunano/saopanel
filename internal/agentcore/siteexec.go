package agentcore

// Running nginx from the agent: the one place in this program that starts a
// system binary, which is why it is a file of its own.
//
//lint:allow-exec nginx -t / -T / -s reload with a fixed argv; the binary comes
//lint:allow-exec from site.nginx_bin, is resolved once per call, and is never
//lint:allow-exec passed through a shell.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func (m *SiteManager) nginxBin() (string, error) {
	if strings.ContainsRune(m.opts.NginxBin, os.PathSeparator) {
		if fi, err := os.Stat(m.opts.NginxBin); err != nil || fi.IsDir() {
			return "", fmt.Errorf("nginx binary %s is not executable", m.opts.NginxBin)
		}
		return m.opts.NginxBin, nil
	}
	path, err := exec.LookPath(m.opts.NginxBin)
	if err != nil {
		return "", fmt.Errorf("nginx is not installed (%s not in PATH)", m.opts.NginxBin)
	}
	return path, nil
}

func (m *SiteManager) runCapped(ctx context.Context, bin string, args ...string) (string, error) {
	return m.runLimited(ctx, maxNginxOutput, bin, args...)
}

// runLimited bounds stdout+stderr. nginx -T on a real box can be megabytes; a
// tool result is not the place for them, and the read caller has its own cap.
func (m *SiteManager) runLimited(ctx context.Context, limit int, bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, nginxTimeout)
	defer cancel()
	var buf bytes.Buffer
	out := &limitedWriter{w: &buf, n: limit}
	err := m.run(ctx, bin, args, out)
	if err != nil {
		return buf.String(), fmt.Errorf("nginx %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(buf.String()))
	}
	return buf.String(), nil
}

func runNginx(ctx context.Context, bin string, args []string, out io.Writer) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdout, cmd.Stderr = out, out
	return cmd.Run()
}

type limitedWriter struct {
	w io.Writer
	n int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.n <= 0 {
		return len(p), nil
	}
	if len(p) > l.n {
		p = p[:l.n]
	}
	n, err := l.w.Write(p)
	l.n -= n
	return n, err
}

type codedError struct {
	code, msg string
}

// Error is the message alone; the code travels in Code(), which is what the
// frame carries. Prefixing both doubled the code in every UI message.
func (e *codedError) Error() string { return e.msg }
func (e *codedError) Code() string  { return e.code }

// writeAtomic writes to a temp file in the same directory and renames it, so a
// reader never sees half a config.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".saopanel-tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
