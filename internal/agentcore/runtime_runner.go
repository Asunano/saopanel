package agentcore

//lint:allow-exec runtime probes and nginx takeover only start fixed binaries
// with fixed argv: nginx -v/-V/-t/-s reload and systemctl show. No shell is
// involved and no caller supplies a path or argument.

import (
	"bytes"
	"context"
	"os/exec"
)

const runtimeOutputLimit = 4096

// runtimeRunner is the process seam for runtime detection and nginx takeover.
// Tests replace it with a table-driven fake.
type runtimeRunner interface {
	LookPath(name string) (string, error)
	Run(ctx context.Context, name string, args ...string) (stdout, stderr []byte, err error)
}

type execRuntimeRunner struct{}

func (execRuntimeRunner) LookPath(name string) (string, error) {
	return exec.LookPath(name)
}

func (execRuntimeRunner) Run(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr cappedBuffer
	stdout.limit, stderr.limit = runtimeOutputLimit, runtimeOutputLimit
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.limit > 0 {
		room := b.limit - b.buf.Len()
		if room <= 0 {
			return len(p), nil
		}
		if len(p) > room {
			_, _ = b.buf.Write(p[:room])
			return len(p), nil
		}
	}
	return b.buf.Write(p)
}

func (b *cappedBuffer) Bytes() []byte { return b.buf.Bytes() }

func runtimeOutput(stdout, stderr []byte) []byte {
	out := make([]byte, 0, len(stdout)+len(stderr))
	out = append(out, stdout...)
	out = append(out, stderr...)
	if len(out) > runtimeOutputLimit {
		out = out[:runtimeOutputLimit]
	}
	return out
}
