package tunnel

// Codec behavior: one frame in, one frame out, in order, with a clean EOF and
// precise wire-level rejection.

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"testing"
	"testing/iotest"
)

func TestRoundTripAllFrameTypes(t *testing.T) {
	req := RequestMeta{
		Method: "POST",
		Path:   "/v1/files/upload",
		Query:  "node=a&force=1",
		Headers: []Header{
			{Name: "Content-Type", Values: []string{"application/octet-stream"}},
			{Name: "X-Trace", Values: []string{"a", "b"}},
		},
		BodyLen: 5,
	}
	resp := ResponseMeta{
		Status:  201,
		Headers: []Header{{Name: "Content-Type", Values: []string{"text/plain"}}},
		BodyLen: 3,
	}
	errMeta := ErrorMeta{Code: "upstream_unavailable", Message: "agent loopback refused"}
	frames := []Frame{
		mustRequest(t, "req-1", req),
		testBody(t, "req-1", PhaseRequest, "hello"),
		testEnd(t, "req-1", PhaseRequest),
		mustResponse(t, "req-1", resp),
		testBody(t, "req-1", PhaseResponse, "abc"),
		testEnd(t, "req-1", PhaseResponse),
		mustError(t, "req-2", errMeta),
		mustCancel(t, "req-3"),
	}
	wire := encodeAll(t, frames)
	got := decodeAll(t, wire)
	if len(got) != len(frames) {
		t.Fatalf("decoded %d frames, want %d", len(got), len(frames))
	}
	for i := range frames {
		assertFrameEqual(t, frames[i], got[i])
	}
	assertMetadata(t, got, req, resp, errMeta)
}

// assertMetadata checks the decoded JSON objects, not only their bytes.
func assertMetadata(t *testing.T, got []Frame, req RequestMeta, resp ResponseMeta, errMeta ErrorMeta) {
	t.Helper()
	gotReq, err := got[0].ParseRequest()
	if err != nil {
		t.Fatalf("parse request: %v", err)
	}
	if !reflect.DeepEqual(gotReq, req) {
		t.Fatalf("request meta = %#v, want %#v", gotReq, req)
	}
	gotResp, err := got[3].ParseResponse()
	if err != nil {
		t.Fatalf("parse response: %v", err)
	}
	if !reflect.DeepEqual(gotResp, resp) {
		t.Fatalf("response meta = %#v, want %#v", gotResp, resp)
	}
	gotErr, err := got[6].ParseError()
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if !reflect.DeepEqual(gotErr, errMeta) {
		t.Fatalf("error meta = %#v, want %#v", gotErr, errMeta)
	}
}

func TestRoundTripUnknownBodyLen(t *testing.T) {
	req := RequestMeta{Method: "GET", Path: "/v1/logs/tail", BodyLen: UnknownBodyLen}
	frame := mustRequest(t, "stream-1", req)
	got := decodeAll(t, encodeAll(t, []Frame{frame}))
	if len(got) != 1 {
		t.Fatalf("decoded %d frames, want 1", len(got))
	}
	parsed, err := got[0].ParseRequest()
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.BodyLen != UnknownBodyLen {
		t.Fatalf("body_len = %d, want %d", parsed.BodyLen, UnknownBodyLen)
	}
}

func TestInterleavedStreams(t *testing.T) {
	frames := []Frame{
		testRequest(t, "A", 4),
		testRequest(t, "B", 2),
		testBody(t, "A", PhaseRequest, "a1"),
		testBody(t, "B", PhaseRequest, "b1"),
		testBody(t, "A", PhaseRequest, "a2"),
		testEnd(t, "A", PhaseRequest),
		testResponse(t, "A", 2),
		testBody(t, "A", PhaseResponse, "ra"),
		testEnd(t, "A", PhaseResponse),
		testEnd(t, "B", PhaseRequest),
		testResponse(t, "B", 1),
		testBody(t, "B", PhaseResponse, "rb"),
		testEnd(t, "B", PhaseResponse),
	}
	got := decodeAll(t, encodeAll(t, frames))
	if len(got) != len(frames) {
		t.Fatalf("decoded %d frames, want %d", len(got), len(frames))
	}
	for i := range frames {
		assertFrameEqual(t, frames[i], got[i])
	}
	if got[2].StreamID != "A" || got[3].StreamID != "B" {
		t.Fatalf("interleaving lost: got %q then %q", got[2].StreamID, got[3].StreamID)
	}
}

func TestDecoderCleanEOF(t *testing.T) {
	dec := NewDecoder(bytes.NewReader(nil))
	if _, err := dec.ReadFrame(); !errors.Is(err, io.EOF) {
		t.Fatalf("empty reader error = %v, want io.EOF", err)
	}
	wire := encodeAll(t, []Frame{testRequest(t, "one", 0)})
	dec = NewDecoder(bytes.NewReader(wire))
	if _, err := dec.ReadFrame(); err != nil {
		t.Fatalf("first frame: %v", err)
	}
	if _, err := dec.ReadFrame(); !errors.Is(err, io.EOF) {
		t.Fatalf("after last frame error = %v, want io.EOF", err)
	}
}

func TestDecoderTruncatedFrames(t *testing.T) {
	payload := rawHeader(Version, TypeBody, FlagRequestBody, 1, 5)
	payload = append(payload, 's')
	payload = append(payload, []byte("abc")...)
	id := rawHeader(Version, TypeBody, FlagRequestBody, 4, 1)
	id = append(id, []byte("ab")...)
	cases := []struct {
		name string
		wire []byte
	}{
		{"empty header", rawHeader(Version, TypeRequest, 0, 1, 0)[:3]},
		{"stream id", id},
		{"payload", payload},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewDecoder(bytes.NewReader(tc.wire)).ReadFrame()
			if !errors.Is(err, ErrTruncatedFrame) {
				t.Fatalf("error = %v, want ErrTruncatedFrame", err)
			}
		})
	}
}

func TestDecoderRejectsUnknownHeaderFields(t *testing.T) {
	validPayload := []byte(`{"method":"GET","path":"/v1/health","body_len":0}`)
	cases := []struct {
		name string
		wire []byte
		want error
	}{
		{"version 2", rawFrame(2, TypeRequest, 0, "s", validPayload), ErrUnknownVersion},
		{"type 0", rawFrame(Version, 0, 0, "s", validPayload), ErrUnknownType},
		{"type 7", rawFrame(Version, 7, 0, "s", validPayload), ErrUnknownType},
		{"type 255", rawFrame(Version, 255, 0, "s", validPayload), ErrUnknownType},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewDecoder(bytes.NewReader(tc.wire)).ReadFrame()
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestDecoderRejectsInvalidShape(t *testing.T) {
	meta := []byte(`{"method":"GET","path":"/v1/health","body_len":0}`)
	cases := []struct {
		name string
		wire []byte
		want error
	}{
		{"body no flag", rawFrame(Version, TypeBody, 0, "s", []byte("x")), ErrInvalidFlags},
		{"body both flags", rawFrame(Version, TypeBody, FlagRequestBody|FlagResponseBody, "s", []byte("x")), ErrInvalidFlags},
		{"body unknown bit", rawFrame(Version, TypeBody, FlagRequestBody|0x80, "s", []byte("x")), ErrInvalidFlags},
		{"body empty", rawFrame(Version, TypeBody, FlagRequestBody, "s", nil), ErrInvalidMetadata},
		{"end payload", rawFrame(Version, TypeEnd, FlagRequestBody, "s", []byte("x")), ErrInvalidMetadata},
		{"cancel payload", rawFrame(Version, TypeCancel, 0, "s", []byte("x")), ErrInvalidMetadata},
		{"request flags", rawFrame(Version, TypeRequest, FlagRequestBody, "s", meta), ErrInvalidFlags},
		{"request empty", rawFrame(Version, TypeRequest, 0, "s", nil), ErrInvalidMetadata},
		{"id length 0", rawHeader(Version, TypeRequest, 0, 0, 0), ErrInvalidStreamID},
		{"id length 65", rawHeader(Version, TypeRequest, 0, MaxStreamIDBytes+1, 0), ErrInvalidStreamID},
		{"id alphabet", rawFrame(Version, TypeRequest, 0, "bad/id", meta), ErrInvalidStreamID},
		{"payload over", rawHeader(Version, TypeBody, FlagRequestBody, 1, MaxFramePayload+1), ErrFrameTooLarge},
		{"metadata over", rawHeader(Version, TypeRequest, 0, 1, MaxMetadataBytes+1), ErrMetadataTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewDecoder(bytes.NewReader(tc.wire)).ReadFrame()
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestDecoderWorksWithOneByteReader(t *testing.T) {
	frames := []Frame{
		testRequest(t, "tiny", 3),
		testBody(t, "tiny", PhaseRequest, "abc"),
		testEnd(t, "tiny", PhaseRequest),
	}
	wire := encodeAll(t, frames)
	dec := NewDecoder(iotest.OneByteReader(bytes.NewReader(wire)))
	for i := range frames {
		got, err := dec.ReadFrame()
		if err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		assertFrameEqual(t, frames[i], got)
	}
	if _, err := dec.ReadFrame(); !errors.Is(err, io.EOF) {
		t.Fatalf("final error = %v, want io.EOF", err)
	}
}

func TestEncoderHandlesShortWrites(t *testing.T) {
	var dst shortWriter
	frame := testBody(t, "short", PhaseRequest, "0123456789")
	if err := NewEncoder(&dst).WriteFrame(frame); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, err := NewDecoder(bytes.NewReader(dst.buf.Bytes())).ReadFrame()
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	assertFrameEqual(t, frame, got)
}

func TestNilCodecReturnsError(t *testing.T) {
	if err := NewEncoder(nil).WriteFrame(testEnd(t, "nil", PhaseRequest)); !errors.Is(err, ErrNilIO) {
		t.Fatalf("nil encoder error = %v, want ErrNilIO", err)
	}
	if _, err := NewDecoder(nil).ReadFrame(); !errors.Is(err, ErrNilIO) {
		t.Fatalf("nil decoder error = %v, want ErrNilIO", err)
	}
}

// shortWriter returns at most three bytes per call, exercising writeAll.
type shortWriter struct {
	buf bytes.Buffer
}

func (w *shortWriter) Write(p []byte) (int, error) {
	if len(p) > 3 {
		p = p[:3]
	}
	return w.buf.Write(p)
}

func TestEncoderRejectsInvalidFrameBeforeWriting(t *testing.T) {
	cases := []struct {
		name  string
		frame Frame
		want  error
	}{
		{"empty stream id", Frame{Type: TypeRequest, Payload: []byte(`{}`)}, ErrInvalidStreamID},
		{"cancel with payload", Frame{Type: TypeCancel, StreamID: "s", Payload: []byte("x")}, ErrInvalidMetadata},
		{"unknown type", Frame{Type: 0x7f, StreamID: "s"}, ErrUnknownType},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := NewEncoder(&buf).WriteFrame(tc.frame)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if buf.Len() != 0 {
				t.Fatalf("invalid frame wrote %d bytes, want 0", buf.Len())
			}
		})
	}
}
