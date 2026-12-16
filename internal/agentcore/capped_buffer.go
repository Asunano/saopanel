package agentcore

import "bytes"

// runtimeOutputLimit bounds the stdout and stderr the agent keeps from one
// fixed child command.
const runtimeOutputLimit = 4096

// cappedBuffer keeps the head of a child process stream and drops the rest, so
// a chatty command cannot grow the agent's memory without bound.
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
