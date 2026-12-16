package tunnel

// Shared fixtures for the codec, bounds and tracker tests. Every helper talks
// only to bytes.Buffer/bytes.Reader: these tests perform no file or network I/O.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

func mustFrame(t *testing.T, f Frame, err error) Frame {
	t.Helper()
	if err != nil {
		t.Fatalf("build frame: %v", err)
	}
	return f
}

func mustRequest(t *testing.T, id StreamID, meta RequestMeta) Frame {
	t.Helper()
	f, err := RequestFrame(id, meta)
	return mustFrame(t, f, err)
}

func mustResponse(t *testing.T, id StreamID, meta ResponseMeta) Frame {
	t.Helper()
	f, err := ResponseFrame(id, meta)
	return mustFrame(t, f, err)
}

func mustError(t *testing.T, id StreamID, meta ErrorMeta) Frame {
	t.Helper()
	f, err := ErrorFrame(id, meta)
	return mustFrame(t, f, err)
}

func mustCancel(t *testing.T, id StreamID) Frame {
	t.Helper()
	f, err := CancelFrame(id)
	return mustFrame(t, f, err)
}

func encodeAll(t *testing.T, frames []Frame) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := NewEncoder(&buf)
	for i, f := range frames {
		if err := enc.WriteFrame(f); err != nil {
			t.Fatalf("encode frame %d: %v", i, err)
		}
	}
	return buf.Bytes()
}

func decodeAll(t *testing.T, wire []byte) []Frame {
	t.Helper()
	dec := NewDecoder(bytes.NewReader(wire))
	var out []Frame
	for {
		f, err := dec.ReadFrame()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("decode frame %d: %v", len(out), err)
		}
		out = append(out, f)
	}
}

func assertFrameEqual(t *testing.T, want, got Frame) {
	t.Helper()
	if got.Type != want.Type {
		t.Fatalf("type = %s, want %s", got.Type, want.Type)
	}
	if got.Flags != want.Flags {
		t.Fatalf("flags = 0x%02x, want 0x%02x", uint8(got.Flags), uint8(want.Flags))
	}
	if got.StreamID != want.StreamID {
		t.Fatalf("stream id = %q, want %q", got.StreamID, want.StreamID)
	}
	if !bytes.Equal(got.Payload, want.Payload) {
		t.Fatalf("payload = %q, want %q", got.Payload, want.Payload)
	}
}

// rawHeader builds an 8-byte header without the stream ID or payload.
func rawHeader(version byte, typ FrameType, flags Flags, idLen int, payloadLen uint32) []byte {
	var h [HeaderSize]byte
	h[0] = version
	h[1] = byte(typ)
	h[2] = byte(flags)
	h[3] = byte(idLen)
	binary.BigEndian.PutUint32(h[4:], payloadLen)
	return h[:]
}

// rawFrame builds a hand-written frame, bypassing the constructors so a test
// can express a wire-level violation.
func rawFrame(version byte, typ FrameType, flags Flags, id string, payload []byte) []byte {
	out := append([]byte(nil), rawHeader(version, typ, flags, len(id), uint32(len(payload)))...)
	out = append(out, id...)
	return append(out, payload...)
}

func testRequest(t *testing.T, id StreamID, bodyLen int64) Frame {
	t.Helper()
	return mustRequest(t, id, RequestMeta{Method: "GET", Path: "/v1/health", BodyLen: bodyLen})
}

func testResponse(t *testing.T, id StreamID, bodyLen int64) Frame {
	t.Helper()
	return mustResponse(t, id, ResponseMeta{Status: 200, BodyLen: bodyLen})
}

func testBody(t *testing.T, id StreamID, phase BodyPhase, chunk string) Frame {
	t.Helper()
	f, err := BodyFrame(id, phase, []byte(chunk))
	return mustFrame(t, f, err)
}

func testEnd(t *testing.T, id StreamID, phase BodyPhase) Frame {
	t.Helper()
	f, err := EndFrame(id, phase)
	return mustFrame(t, f, err)
}
