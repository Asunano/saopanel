package agentcore

//lint:allow-exec the single process runner for the P2 cmd/net release: cmd.diag
//lint:allow-exec runs only the fixed command-table binaries with argv built from
//lint:allow-exec validated ids/units/paths, net.ping runs the fixed ping binary
//lint:allow-exec resolved from /bin or /usr/bin, and cmd.run executes only the
//lint:allow-exec panel-allowlisted absolute path after approval. No shell is
//lint:allow-exec ever used, env is minimal and cwd is /.
//
// Process execution helpers shared by cmd.diag, cmd.run and net.ping. Every
// command is exec.CommandContext with a fixed argv slice, a minimal environment,
// cwd=/, no shell and a context timeout. Output writers keep only the first N
// bytes (and keep draining the pipe) so a chatty command cannot grow memory or
// block on a full pipe.

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

const fixedCmdWaitDelay = time.Second

type fixedExecResult struct {
	stdout      []byte
	stderr      []byte
	stdoutTrunc bool
	stderrTrunc bool
	exitCode    int
	timedOut    bool
	startErr    bool
	err         error
	elapsedMS   int64
}

func minimalCmdEnv() []string {
	return []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
}

func findFixedBinary(candidates ...string) (string, bool) {
	for _, path := range candidates {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
			continue
		}
		return path, true
	}
	return "", false
}

func runFixedArgv(ctx context.Context, argv []string, stdoutLimit, stderrLimit int) fixedExecResult {
	out := fixedExecResult{exitCode: -1}
	if len(argv) == 0 || argv[0] == "" {
		out.startErr, out.err = true, errors.New("empty argv")
		return out
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = minimalCmdEnv()
	cmd.Dir = "/"
	cmd.WaitDelay = fixedCmdWaitDelay
	stdout := newCappedWriter(stdoutLimit)
	stderr := newCappedWriter(stderrLimit)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	started := time.Now()
	err := cmd.Run()
	out.elapsedMS = time.Since(started).Milliseconds()
	out.stdout, out.stderr = stdout.bytes(), stderr.bytes()
	out.stdoutTrunc, out.stderrTrunc = stdout.truncated, stderr.truncated
	applyFixedExecError(&out, ctx, err)
	return out
}

func applyFixedExecError(out *fixedExecResult, ctx context.Context, err error) {
	if err == nil {
		out.exitCode = 0
		return
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		applyExitError(out, ctx, exit)
		return
	}
	out.exitCode = -1
	out.err = err
	out.startErr = true
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		out.timedOut, out.err = true, context.DeadlineExceeded
	}
}

func applyExitError(out *fixedExecResult, ctx context.Context, exit *exec.ExitError) {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		out.exitCode, out.timedOut, out.err = -1, true, context.DeadlineExceeded
	case ctx.Err() != nil:
		out.exitCode, out.startErr, out.err = -1, true, ctx.Err()
	default:
		out.exitCode = exit.ExitCode()
	}
}

type cappedWriter struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func newCappedWriter(limit int) *cappedWriter {
	return &cappedWriter{limit: limit}
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if w.buf.Len() >= w.limit {
		w.truncated = true
		return len(p), nil
	}
	remain := w.limit - w.buf.Len()
	if len(p) > remain {
		_, _ = w.buf.Write(p[:remain])
		w.truncated = true
		return len(p), nil
	}
	_, _ = w.buf.Write(p)
	return len(p), nil
}

func (w *cappedWriter) bytes() []byte { return w.buf.Bytes() }

// clampCombinedOutput enforces a shared budget: stdout first, then stderr.
func clampCombinedOutput(stdout, stderr []byte, stdoutTrunc, stderrTrunc bool,
	limit int) (string, string, bool) {
	if len(stdout) > limit {
		stdout, stdoutTrunc = stdout[:limit], true
	}
	remain := limit - len(stdout)
	if remain < 0 {
		remain = 0
	}
	if len(stderr) > remain {
		stderr, stderrTrunc = stderr[:remain], true
	}
	return string(stdout), string(stderr), stdoutTrunc || stderrTrunc
}

// limitPSTop takes the first top lines of ps output, header included.
func limitPSTop(stdout string, top int) (string, bool) {
	if stdout == "" || top <= 0 {
		return stdout, false
	}
	lines := strings.Split(stdout, "\n")
	trailing := strings.HasSuffix(stdout, "\n")
	if trailing {
		lines = lines[:len(lines)-1]
	}
	if len(lines) <= top {
		return stdout, false
	}
	out := strings.Join(lines[:top], "\n")
	if trailing {
		out += "\n"
	}
	return out, true
}

func applyExecErrorToResult(res *CmdRunResult, out fixedExecResult) {
	switch {
	case out.timedOut:
		res.Error = "command timed out"
	case out.startErr && out.err != nil:
		res.Error = out.err.Error()
	}
}
