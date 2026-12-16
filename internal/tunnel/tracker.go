package tunnel

// StreamTracker is the per-connection state machine the codec deliberately
// does not own. It rejects frames that are well formed on their own but
// inconsistent with the stream they name: a duplicate REQUEST or RESPONSE, a
// BODY for an unknown stream, a BODY after END, or a body that disagrees with
// the BodyLen declared up front.
//
// It observes frames in both directions of one connection, so a BODY is
// matched to its phase by its flag rather than by which loop delivered it.
// CANCEL is idempotent: a cancel racing a normal finish must not become a
// protocol error. ERROR is terminal and, unlike CANCEL, requires a live
// stream.
//
// StreamTracker is safe for concurrent use. Encoder and Decoder are not; see
// doc.go.

import (
	"fmt"
	"sync"
)

// StreamTracker remembers the open streams of one tunnel connection. Its zero
// value is usable.
type StreamTracker struct {
	mu      sync.Mutex
	streams map[StreamID]*streamState
}

// streamState is the phase of one stream. requestOpen/responseOpen mean that
// side's body is still accepting BODY frames; started fields make a duplicate
// REQUEST/RESPONSE distinguishable from a body that arrived too early.
type streamState struct {
	requestLen      int64
	responseLen     int64
	requestBytes    int64
	responseBytes   int64
	requestOpen     bool
	responseOpen    bool
	responseStarted bool
}

// NewStreamTracker returns an empty tracker. The zero value works too.
func NewStreamTracker() *StreamTracker {
	return &StreamTracker{streams: make(map[StreamID]*streamState)}
}

// Observe validates f and applies it to the tracked state. A nil error means
// the frame is consistent; any other error is a protocol violation and the
// caller should close the connection rather than continue past it.
func (t *StreamTracker) Observe(f Frame) error {
	if err := f.Validate(); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.streams == nil {
		t.streams = make(map[StreamID]*streamState)
	}
	switch f.Type {
	case TypeRequest:
		return t.startRequest(f)
	case TypeBody:
		return t.observeBody(f)
	case TypeEnd:
		return t.observeEnd(f)
	case TypeResponse:
		return t.startResponse(f)
	case TypeError:
		return t.terminate(f.StreamID)
	case TypeCancel:
		delete(t.streams, f.StreamID)
		return nil
	default:
		return fmt.Errorf("%w: %s", ErrUnknownType, f.Type)
	}
}

// Forget drops a stream after the local handler finished with it, for example
// when a canceled request never produced its own terminal frame.
func (t *StreamTracker) Forget(id StreamID) {
	t.mu.Lock()
	delete(t.streams, id)
	t.mu.Unlock()
}

// Active reports whether id is still tracked.
func (t *StreamTracker) Active(id StreamID) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	_, ok := t.streams[id]
	return ok
}

// Len returns the number of streams still tracked.
func (t *StreamTracker) Len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.streams)
}

// startRequest opens a stream and records both declared body lengths.
func (t *StreamTracker) startRequest(f Frame) error {
	meta, err := f.ParseRequest()
	if err != nil {
		return err
	}
	if _, ok := t.streams[f.StreamID]; ok {
		return fmt.Errorf("%w: %s is already active", ErrDuplicateStream, f.StreamID)
	}
	t.streams[f.StreamID] = &streamState{
		requestLen:  meta.BodyLen,
		requestOpen: true,
	}
	return nil
}

// startResponse records the one response metadata frame a request may have.
func (t *StreamTracker) startResponse(f Frame) error {
	meta, err := f.ParseResponse()
	if err != nil {
		return err
	}
	st, err := t.lookup(f.StreamID)
	if err != nil {
		return err
	}
	if st.responseStarted {
		return fmt.Errorf("%w: %s already responded", ErrDuplicateResponse, f.StreamID)
	}
	st.responseStarted = true
	st.responseOpen = true
	st.responseLen = meta.BodyLen
	return nil
}

// observeBody accounts a chunk against its phase and rejects overflow early.
func (t *StreamTracker) observeBody(f Frame) error {
	st, err := t.lookup(f.StreamID)
	if err != nil {
		return err
	}
	phase, err := f.BodyPhase()
	if err != nil {
		return err
	}
	n := int64(len(f.Payload))
	if phase == PhaseRequest {
		if !st.requestOpen {
			return fmt.Errorf("%w: request body of %s is closed", ErrStreamClosed, f.StreamID)
		}
		st.requestBytes += n
		return checkNotOver(st.requestLen, st.requestBytes, f.StreamID, phase)
	}
	if !st.responseOpen {
		return fmt.Errorf("%w: response body of %s arrived before RESPONSE", ErrStreamClosed, f.StreamID)
	}
	st.responseBytes += n
	return checkNotOver(st.responseLen, st.responseBytes, f.StreamID, phase)
}

// observeEnd closes one phase and enforces the declared total length.
func (t *StreamTracker) observeEnd(f Frame) error {
	st, err := t.lookup(f.StreamID)
	if err != nil {
		return err
	}
	phase, err := f.BodyPhase()
	if err != nil {
		return err
	}
	if phase == PhaseRequest {
		if !st.requestOpen {
			return fmt.Errorf("%w: request body of %s is closed", ErrStreamClosed, f.StreamID)
		}
		if err := checkExact(st.requestLen, st.requestBytes, f.StreamID, phase); err != nil {
			return err
		}
		st.requestOpen = false
		if st.responseStarted && !st.responseOpen {
			delete(t.streams, f.StreamID)
		}
		return nil
	}
	if !st.responseOpen {
		return fmt.Errorf("%w: response END for %s arrived before RESPONSE", ErrStreamClosed, f.StreamID)
	}
	if err := checkExact(st.responseLen, st.responseBytes, f.StreamID, phase); err != nil {
		return err
	}
	st.responseOpen = false
	if !st.requestOpen {
		delete(t.streams, f.StreamID)
	}
	return nil
}

// terminate removes a stream on ERROR. A terminal frame for an unknown stream
// is a mismatch: only CANCEL is allowed to race a finish.
func (t *StreamTracker) terminate(id StreamID) error {
	if _, err := t.lookup(id); err != nil {
		return err
	}
	delete(t.streams, id)
	return nil
}

// lookup returns the state for id or the unknown-stream error.
func (t *StreamTracker) lookup(id StreamID) (*streamState, error) {
	st, ok := t.streams[id]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownStream, id)
	}
	return st, nil
}

// checkNotOver rejects a chunk that pushes a known-length body past its
// declared size.
func checkNotOver(declared, got int64, id StreamID, phase BodyPhase) error {
	if declared >= 0 && got > declared {
		return fmt.Errorf("%w: %s %s body has %d bytes, declared %d",
			ErrBodyLengthMismatch, id, phase, got, declared)
	}
	return nil
}

// checkExact requires END to arrive exactly at a known declared length.
func checkExact(declared, got int64, id StreamID, phase BodyPhase) error {
	if declared >= 0 && got != declared {
		return fmt.Errorf("%w: %s %s body ended at %d bytes, declared %d",
			ErrBodyLengthMismatch, id, phase, got, declared)
	}
	return nil
}
