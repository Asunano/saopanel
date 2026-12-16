package nodehub

// The small pieces a tunnel stream hands to its caller and to an ERROR frame:
// the response body wrapper, the idle timer and the diagnostic truncation.

import (
	"sync"
	"time"

	"saopanel/internal/tunnel"
)

// tunnelBodyReader is the response body handed to the caller. Close retires the
// underlying stream, so the http.Response contract and the tunnel lifecycle
// agree without the transport having to track it.
type tunnelBodyReader struct{ st *TunnelStream }

func (b *tunnelBodyReader) Read(p []byte) (int, error) { return b.st.bodyR.Read(p) }

func (b *tunnelBodyReader) Close() error {
	b.st.Close()
	return nil
}

// streamTimer is a stream deadline. It is created with the stream but armed in
// start, after the REQUEST is on the wire; touch postpones it and stop releases
// it. The one-shot total budget simply never touches.
type streamTimer struct {
	mu      sync.Mutex
	d       time.Duration
	fire    func()
	timer   *time.Timer
	stopped bool
}

func newStreamTimer(d time.Duration, fire func()) *streamTimer {
	return &streamTimer{d: d, fire: fire}
}

// start arms the timer unless it was already stopped or zero-length.
func (t *streamTimer) start() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timer != nil || t.stopped || t.d <= 0 {
		return
	}
	t.timer = time.AfterFunc(t.d, t.fire)
}

func (t *streamTimer) touch() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timer != nil && !t.stopped {
		t.timer.Reset(t.d)
	}
}

func (t *streamTimer) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopped = true
	if t.timer != nil {
		t.timer.Stop()
	}
}

// tunnelMessage keeps an ERROR diagnostic inside the metadata bound. Callers
// pass I/O text, never headers, so no credential can reach it.
func tunnelMessage(msg string) string {
	if len(msg) > tunnel.MaxErrorMessageBytes {
		return msg[:tunnel.MaxErrorMessageBytes]
	}
	return msg
}
