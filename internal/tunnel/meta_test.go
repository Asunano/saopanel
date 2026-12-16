package tunnel

// RequestMeta.IdleTimeoutMS: the wire bounds and the IdleWindow resolution.

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

func TestRequestIdleTimeoutBounds(t *testing.T) {
	cases := []struct {
		name string
		ms   int64
		ok   bool
	}{
		{"absent", 0, true},
		{"one second", 1000, true},
		{"max", MaxIdleTimeoutMS, true},
		{"over max", MaxIdleTimeoutMS + 1, false},
		{"negative", -1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frame, err := RequestFrame("idle", RequestMeta{
				Method: "GET", Path: "/v1/health", BodyLen: 0, IdleTimeoutMS: tc.ms,
			})
			if !tc.ok {
				if !errors.Is(err, ErrInvalidMetadata) {
					t.Fatalf("error = %v, want ErrInvalidMetadata", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("RequestFrame: %v", err)
			}
			meta, err := frame.ParseRequest()
			if err != nil || meta.IdleTimeoutMS != tc.ms {
				t.Fatalf("round trip = %d, %v; want %d", meta.IdleTimeoutMS, err, tc.ms)
			}
		})
	}
}

func TestRequestIdleTimeoutOmittedWhenZero(t *testing.T) {
	frame := mustRequest(t, "idle", RequestMeta{Method: "GET", Path: "/v1/health"})
	if bytes.Contains(frame.Payload, []byte("idle_timeout_ms")) {
		t.Fatalf("a zero override was encoded: %s", frame.Payload)
	}
}

func TestIdleWindow(t *testing.T) {
	const def = 2 * time.Minute
	cases := []struct {
		name string
		ms   int64
		want time.Duration
	}{
		{"absent keeps the default", 0, def},
		{"negative keeps the default", -5, def},
		{"override", 1500, 1500 * time.Millisecond},
		{"at the ceiling", MaxIdleTimeoutMS, MaxIdleTimeout},
		{"above the ceiling", MaxIdleTimeoutMS + 1, MaxIdleTimeout},
		{"huge value cannot overflow", 1 << 62, MaxIdleTimeout},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IdleWindow(def, tc.ms); got != tc.want {
				t.Fatalf("IdleWindow(%s, %d) = %s, want %s", def, tc.ms, got, tc.want)
			}
		})
	}
}
