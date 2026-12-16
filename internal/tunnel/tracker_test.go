package tunnel

// StreamTracker state machine: valid lifecycles pass, every phase violation is
// rejected with the sentinel a caller can branch on.

import (
	"errors"
	"testing"
)

func TestTrackerAcceptsLifecycle(t *testing.T) {
	tr := NewStreamTracker()
	frames := []Frame{
		testRequest(t, "live", 5),
		testBody(t, "live", PhaseRequest, "hello"),
		testEnd(t, "live", PhaseRequest),
		testResponse(t, "live", 3),
		testBody(t, "live", PhaseResponse, "abc"),
		testEnd(t, "live", PhaseResponse),
	}
	for i, f := range frames {
		if err := tr.Observe(f); err != nil {
			t.Fatalf("frame %d (%s): %v", i, f.Type, err)
		}
	}
	if tr.Len() != 0 || tr.Active("live") {
		t.Fatalf("finished stream still tracked: len=%d active=%v", tr.Len(), tr.Active("live"))
	}
}

func TestTrackerAcceptsUnknownBodyLen(t *testing.T) {
	tr := NewStreamTracker()
	frames := []Frame{
		testRequest(t, "tail", UnknownBodyLen),
		testBody(t, "tail", PhaseRequest, "one"),
		testBody(t, "tail", PhaseRequest, "two"),
		testEnd(t, "tail", PhaseRequest),
		testResponse(t, "tail", UnknownBodyLen),
		testBody(t, "tail", PhaseResponse, "payload"),
		testEnd(t, "tail", PhaseResponse),
	}
	for i, f := range frames {
		if err := tr.Observe(f); err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
	}
	if tr.Len() != 0 {
		t.Fatalf("tracked %d streams, want 0", tr.Len())
	}
}

func TestTrackerZeroValueWorks(t *testing.T) {
	var tr StreamTracker
	if err := tr.Observe(testRequest(t, "zero", 0)); err != nil {
		t.Fatalf("zero-value tracker: %v", err)
	}
	if !tr.Active("zero") {
		t.Fatal("request not tracked")
	}
	tr.Forget("zero")
	if tr.Len() != 0 {
		t.Fatalf("tracked %d streams after Forget, want 0", tr.Len())
	}
}

func TestTrackerRejectsDuplicateStreams(t *testing.T) {
	tr := NewStreamTracker()
	if err := tr.Observe(testRequest(t, "dup", 0)); err != nil {
		t.Fatalf("first request: %v", err)
	}
	if err := tr.Observe(testRequest(t, "dup", 0)); !errors.Is(err, ErrDuplicateStream) {
		t.Fatalf("duplicate request error = %v, want ErrDuplicateStream", err)
	}
	if err := tr.Observe(testResponse(t, "dup", 0)); err != nil {
		t.Fatalf("response: %v", err)
	}
	if err := tr.Observe(testResponse(t, "dup", 0)); !errors.Is(err, ErrDuplicateResponse) {
		t.Fatalf("duplicate response error = %v, want ErrDuplicateResponse", err)
	}
}

func TestTrackerRejectsUnknownStream(t *testing.T) {
	tr := NewStreamTracker()
	cases := []Frame{
		testBody(t, "ghost", PhaseRequest, "x"),
		testEnd(t, "ghost", PhaseRequest),
		testResponse(t, "ghost", 0),
		mustError(t, "ghost", ErrorMeta{Code: "upstream_unavailable"}),
	}
	for i, f := range cases {
		if err := tr.Observe(f); !errors.Is(err, ErrUnknownStream) {
			t.Fatalf("case %d (%s) error = %v, want ErrUnknownStream", i, f.Type, err)
		}
	}
	if err := tr.Observe(mustCancel(t, "ghost")); err != nil {
		t.Fatalf("cancel for unknown stream = %v, want nil", err)
	}
}

func TestTrackerRejectsMismatchedPhases(t *testing.T) {
	cases := []struct {
		name  string
		setup []Frame
		bad   Frame
		want  error
	}{
		{"request body after end", []Frame{testRequest(t, "s", 0), testEnd(t, "s", PhaseRequest)},
			testBody(t, "s", PhaseRequest, "late"), ErrStreamClosed},
		{"response body before response", []Frame{testRequest(t, "s", 0)},
			testBody(t, "s", PhaseResponse, "early"), ErrStreamClosed},
		{"response end before response", []Frame{testRequest(t, "s", 0)},
			testEnd(t, "s", PhaseResponse), ErrStreamClosed},
		{"duplicate request end", []Frame{testRequest(t, "s", 0), testEnd(t, "s", PhaseRequest)},
			testEnd(t, "s", PhaseRequest), ErrStreamClosed},
		{"body after response end", []Frame{testRequest(t, "s", 0), testResponse(t, "s", 0),
			testEnd(t, "s", PhaseResponse)}, testBody(t, "s", PhaseResponse, "late"), ErrStreamClosed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := NewStreamTracker()
			for _, f := range tc.setup {
				if err := tr.Observe(f); err != nil {
					t.Fatalf("setup: %v", err)
				}
			}
			if err := tr.Observe(tc.bad); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestTrackerEnforcesDeclaredBodyLen(t *testing.T) {
	cases := []struct {
		name  string
		setup []Frame
		bad   Frame
		want  error
	}{
		{"request overflow", []Frame{testRequest(t, "s", 3)},
			testBody(t, "s", PhaseRequest, "toolong"), ErrBodyLengthMismatch},
		{"request short end", []Frame{testRequest(t, "s", 5), testBody(t, "s", PhaseRequest, "abc")},
			testEnd(t, "s", PhaseRequest), ErrBodyLengthMismatch},
		{"response overflow", []Frame{testRequest(t, "s", 0), testResponse(t, "s", 2)},
			testBody(t, "s", PhaseResponse, "abc"), ErrBodyLengthMismatch},
		{"response short end", []Frame{testRequest(t, "s", 0), testResponse(t, "s", 2),
			testBody(t, "s", PhaseResponse, "a")}, testEnd(t, "s", PhaseResponse), ErrBodyLengthMismatch},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := NewStreamTracker()
			for _, f := range tc.setup {
				if err := tr.Observe(f); err != nil {
					t.Fatalf("setup: %v", err)
				}
			}
			if err := tr.Observe(tc.bad); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestTrackerTerminalFrames(t *testing.T) {
	tr := NewStreamTracker()
	if err := tr.Observe(testRequest(t, "err", 0)); err != nil {
		t.Fatalf("request: %v", err)
	}
	if err := tr.Observe(mustError(t, "err", ErrorMeta{Code: "upstream_unavailable"})); err != nil {
		t.Fatalf("error frame: %v", err)
	}
	if tr.Active("err") {
		t.Fatal("ERROR did not remove the stream")
	}
	unknownErr := mustError(t, "ghost", ErrorMeta{Code: "x"})
	if err := tr.Observe(unknownErr); !errors.Is(err, ErrUnknownStream) {
		t.Fatalf("ERROR for unknown stream = %v, want ErrUnknownStream", err)
	}
}

func TestTrackerCancelIsIdempotent(t *testing.T) {
	tr := NewStreamTracker()
	cancel := mustCancel(t, "cancel")
	if err := tr.Observe(testRequest(t, "cancel", 10)); err != nil {
		t.Fatalf("request: %v", err)
	}
	for i := 0; i < 3; i++ {
		if err := tr.Observe(cancel); err != nil {
			t.Fatalf("cancel %d: %v", i, err)
		}
	}
	if tr.Len() != 0 {
		t.Fatalf("tracked %d streams after CANCEL, want 0", tr.Len())
	}
}

func TestTrackerRejectsInvalidFrame(t *testing.T) {
	tr := NewStreamTracker()
	if _, err := RequestFrame("", RequestMeta{Method: "GET", Path: "/v1/health"}); !errors.Is(err, ErrInvalidStreamID) {
		t.Fatalf("empty id builder error = %v, want ErrInvalidStreamID", err)
	}
	bad := Frame{Type: TypeRequest, StreamID: "bad/id", Payload: []byte(`{}`)}
	if err := tr.Observe(bad); !errors.Is(err, ErrInvalidStreamID) {
		t.Fatalf("Observe invalid frame error = %v, want ErrInvalidStreamID", err)
	}
}
