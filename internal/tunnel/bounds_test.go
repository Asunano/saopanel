package tunnel

// Bounds and metadata rejection: every cap is checked before the frame reaches
// a caller, and the cap constants are exercised at their exact edge.

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestMaxFramePayloadBound(t *testing.T) {
	chunk := bytes.Repeat([]byte{0xab}, MaxFramePayload)
	frame, err := BodyFrame("max", PhaseRequest, chunk)
	if err != nil {
		t.Fatalf("max payload rejected: %v", err)
	}
	got := decodeAll(t, encodeAll(t, []Frame{frame}))
	if len(got) != 1 || !bytes.Equal(got[0].Payload, chunk) {
		t.Fatalf("max payload did not round-trip: %d frames", len(got))
	}
	over := append(chunk, 0x00)
	if _, err := BodyFrame("over", PhaseRequest, over); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversized body error = %v, want ErrFrameTooLarge", err)
	}
}

func TestMaxStreamIDBound(t *testing.T) {
	maxID := StreamID(strings.Repeat("a", MaxStreamIDBytes))
	if _, err := RequestFrame(maxID, RequestMeta{Method: "GET", Path: "/v1/health"}); err != nil {
		t.Fatalf("max stream id rejected: %v", err)
	}
	overID := StreamID(strings.Repeat("a", MaxStreamIDBytes+1))
	if _, err := RequestFrame(overID, RequestMeta{Method: "GET", Path: "/v1/health"}); !errors.Is(err, ErrInvalidStreamID) {
		t.Fatalf("oversized id error = %v, want ErrInvalidStreamID", err)
	}
	bad := []StreamID{"", "a b", "a/b", "a\nb", "a\x00b", "a?b"}
	for _, id := range bad {
		if _, err := RequestFrame(id, RequestMeta{Method: "GET", Path: "/v1/health"}); !errors.Is(err, ErrInvalidStreamID) {
			t.Fatalf("id %q error = %v, want ErrInvalidStreamID", id, err)
		}
	}
}

func TestMetadataTotalBound(t *testing.T) {
	under := RequestMeta{Method: "GET", Path: "/v1/health", Headers: paddedHeaders(80, 600)}
	frame, err := RequestFrame("under", under)
	if err != nil {
		t.Fatalf("under-bound metadata rejected: %v", err)
	}
	if len(frame.Payload) > MaxMetadataBytes {
		t.Fatalf("payload %d exceeds bound %d", len(frame.Payload), MaxMetadataBytes)
	}
	over := RequestMeta{Method: "GET", Path: "/v1/health", Headers: paddedHeaders(100, 700)}
	if _, err := RequestFrame("over", over); !errors.Is(err, ErrMetadataTooLarge) {
		t.Fatalf("over-bound metadata error = %v, want ErrMetadataTooLarge", err)
	}
}

// paddedHeaders builds count headers whose values are size bytes each.
func paddedHeaders(count, size int) []Header {
	out := make([]Header, 0, count)
	for i := 0; i < count; i++ {
		out = append(out, Header{Name: "X-Pad", Values: []string{strings.Repeat("p", size)}})
	}
	return out
}

func TestHeaderLineBounds(t *testing.T) {
	cases := []struct {
		name    string
		headers []Header
		want    error
	}{
		{"count max", paddedHeaders(MaxHeaderCount, 1), nil},
		{"count over", paddedHeaders(MaxHeaderCount+1, 1), ErrInvalidMetadata},
		{"name max", []Header{{Name: strings.Repeat("N", MaxHeaderNameBytes), Values: []string{"v"}}}, nil},
		{"name over", []Header{{Name: strings.Repeat("N", MaxHeaderNameBytes+1), Values: []string{"v"}}}, ErrInvalidMetadata},
		{"value max", []Header{{Name: "X", Values: []string{strings.Repeat("v", MaxHeaderValueBytes)}}}, nil},
		{"value over", []Header{{Name: "X", Values: []string{strings.Repeat("v", MaxHeaderValueBytes+1)}}}, ErrInvalidMetadata},
		{"empty values", []Header{{Name: "X"}}, ErrInvalidMetadata},
		{"bad name", []Header{{Name: "Bad Header", Values: []string{"v"}}}, ErrInvalidMetadata},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := RequestFrame("hdr", RequestMeta{Method: "GET", Path: "/v1/health", Headers: tc.headers})
			if tc.want == nil && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestMalformedMetadataRejected(t *testing.T) {
	cases := []struct {
		name string
		wire []byte
	}{
		{"invalid json", rawFrame(Version, TypeRequest, 0, "s", []byte(`{"method":`))},
		{"empty object", rawFrame(Version, TypeRequest, 0, "s", []byte(`{}`))},
		{"relative path", rawFrame(Version, TypeRequest, 0, "s", []byte(`{"method":"GET","path":"v1/health","body_len":0}`))},
		{"bad method", rawFrame(Version, TypeRequest, 0, "s", []byte(`{"method":"GE T","path":"/v1/health","body_len":0}`))},
		{"path with query", rawFrame(Version, TypeRequest, 0, "s", []byte(`{"method":"GET","path":"/v1/health?x=1","body_len":0}`))},
		{"negative body len", rawFrame(Version, TypeRequest, 0, "s", []byte(`{"method":"GET","path":"/v1/health","body_len":-2}`))},
		{"header control", rawFrame(Version, TypeRequest, 0, "s", []byte(`{"method":"GET","path":"/v1/health","body_len":0,"headers":[{"name":"X","values":["a\r\nb"]}]}`))},
		{"status low", rawFrame(Version, TypeResponse, 0, "s", []byte(`{"status":99,"body_len":0}`))},
		{"status high", rawFrame(Version, TypeResponse, 0, "s", []byte(`{"status":600,"body_len":0}`))},
		{"empty error code", rawFrame(Version, TypeError, 0, "s", []byte(`{"code":"","message":"x"}`))},
		{"bad error code", rawFrame(Version, TypeError, 0, "s", []byte(`{"code":"bad code","message":"x"}`))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewDecoder(bytes.NewReader(tc.wire)).ReadFrame()
			if !errors.Is(err, ErrInvalidMetadata) {
				t.Fatalf("error = %v, want ErrInvalidMetadata", err)
			}
		})
	}
}

func TestFrameAccessorsRejectWrongType(t *testing.T) {
	resp := testResponse(t, "wrong", 0)
	if _, err := resp.ParseRequest(); !errors.Is(err, ErrUnexpectedType) {
		t.Fatalf("ParseRequest(RESPONSE) error = %v, want ErrUnexpectedType", err)
	}
	if _, err := resp.BodyPhase(); !errors.Is(err, ErrUnexpectedType) {
		t.Fatalf("BodyPhase(RESPONSE) error = %v, want ErrUnexpectedType", err)
	}
	if _, err := testRequest(t, "wrong", 0).ParseResponse(); !errors.Is(err, ErrUnexpectedType) {
		t.Fatalf("ParseResponse(REQUEST) error = %v, want ErrUnexpectedType", err)
	}
}
