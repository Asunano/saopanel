package bff

// The chunked-upload data plane over the tunnel: a live reader, not BodyBytes,
// must cross as BODY frames with an unknown declared length. This is the case
// that makes a GB upload possible without a loopback address.

import (
	"bytes"
	"context"
	"net/http"
	"testing"
	"time"

	"saopanel/internal/tunnel"
)

// TestTunnelWireChunkStreaming drives one chunk PUT through the real tunnel
// endpoint with a 3 MiB reader. The request declares UnknownBodyLen because the
// handler never buffers the browser body to learn its size.
func TestTunnelWireChunkStreaming(t *testing.T) {
	f := newTunnelWire(t)
	body := bytes.Repeat([]byte("z"), 3<<20)
	path := "/v1/files/uploads/0123456789abcdef0123456789abcdef/chunks/3"
	done := make(chan wireResult, 1)
	go func() {
		resp, err := f.client.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
			Method: http.MethodPut, NodeID: "node-1", Path: path,
			Body: bytes.NewReader(body), Timeout: 30 * time.Second,
		})
		done <- wireResult{resp: resp, err: err}
	}()

	req := readAgentFrame(t, f.agent)
	meta, err := req.ParseRequest()
	if err != nil {
		t.Fatalf("parse REQUEST: %v", err)
	}
	if meta.Method != http.MethodPut || meta.Path != path {
		t.Fatalf("REQUEST = %s %s", meta.Method, meta.Path)
	}
	if meta.BodyLen != tunnel.UnknownBodyLen {
		t.Fatalf("BodyLen = %d, want UnknownBodyLen for a streamed chunk", meta.BodyLen)
	}
	if got := headerMap(meta.Headers)["X-Approval-Token"]; got != "" {
		t.Fatalf("chunk carried an approval header: %q", got)
	}

	var got []byte
	frames := 0
	for {
		frame := readAgentFrame(t, f.agent)
		if frame.Type == tunnel.TypeEnd {
			break
		}
		if frame.Type != tunnel.TypeBody || frame.Flags != tunnel.FlagRequestBody {
			t.Fatalf("frame = %+v, want request BODY", frame)
		}
		got = append(got, frame.Payload...)
		frames++
	}
	if frames < 2 || !bytes.Equal(got, body) {
		t.Fatalf("streamed %d bytes in %d frames, want %d in >=2", len(got), frames, len(body))
	}

	payload := []byte(`{"ok":true,"data":{"received_bytes":3145728}}`)
	writeAgentFrame(t, f.agent, responseFrame(t, req.StreamID, tunnel.ResponseMeta{
		Status: http.StatusOK, BodyLen: int64(len(payload)),
	}))
	writeAgentFrame(t, f.agent, bodyFrame(t, req.StreamID, tunnel.PhaseResponse, payload))
	writeAgentFrame(t, f.agent, endFrame(t, req.StreamID, tunnel.PhaseResponse))

	res := <-done
	if res.err != nil || res.resp.Status != http.StatusOK || !bytes.Equal(res.resp.Body, payload) {
		t.Fatalf("response = %+v, %v", res.resp, res.err)
	}
}
