package tunnel

// Race-detector coverage. Encoder/Decoder are per-stream objects with no shared
// state; StreamTracker is the one explicitly concurrent helper, so many
// streams observe it at once here.

import (
	"bytes"
	"fmt"
	"sync"
	"testing"
)

func TestConcurrentIndependentCodecs(t *testing.T) {
	const workers = 16
	sets := make([][]Frame, workers)
	for i := range sets {
		id := StreamID(fmt.Sprintf("worker-%d", i))
		sets[i] = []Frame{
			testRequest(t, id, 3),
			testBody(t, id, PhaseRequest, "abc"),
			testEnd(t, id, PhaseRequest),
			testResponse(t, id, 2),
			testBody(t, id, PhaseResponse, "ok"),
			testEnd(t, id, PhaseResponse),
		}
	}
	var wg sync.WaitGroup
	for _, frames := range sets {
		wg.Add(1)
		go func(frames []Frame) {
			defer wg.Done()
			var buf bytes.Buffer
			enc := NewEncoder(&buf)
			for i, f := range frames {
				if err := enc.WriteFrame(f); err != nil {
					t.Errorf("encode frame %d: %v", i, err)
					return
				}
			}
			dec := NewDecoder(bytes.NewReader(buf.Bytes()))
			for i, want := range frames {
				got, err := dec.ReadFrame()
				if err != nil {
					t.Errorf("decode frame %d: %v", i, err)
					return
				}
				if got.Type != want.Type || got.StreamID != want.StreamID ||
					!bytes.Equal(got.Payload, want.Payload) {
					t.Errorf("frame %d mismatch: got %s/%s, want %s/%s",
						i, got.Type, got.StreamID, want.Type, want.StreamID)
				}
			}
		}(frames)
	}
	wg.Wait()
}

func TestConcurrentStreamTracker(t *testing.T) {
	const streams = 64
	tr := NewStreamTracker()
	var wg sync.WaitGroup
	for i := 0; i < streams; i++ {
		id := StreamID(fmt.Sprintf("concurrent-%d", i))
		frames := []Frame{
			testRequest(t, id, 3),
			testBody(t, id, PhaseRequest, "abc"),
			testEnd(t, id, PhaseRequest),
			testResponse(t, id, 2),
			testBody(t, id, PhaseResponse, "ok"),
			testEnd(t, id, PhaseResponse),
		}
		wg.Add(1)
		go func(id StreamID, frames []Frame) {
			defer wg.Done()
			for _, f := range frames {
				if err := tr.Observe(f); err != nil {
					t.Errorf("stream %s frame %s: %v", id, f.Type, err)
					return
				}
			}
		}(id, frames)
	}
	wg.Wait()
	if tr.Len() != 0 {
		t.Fatalf("tracked %d streams after all lifecycles, want 0", tr.Len())
	}
}
