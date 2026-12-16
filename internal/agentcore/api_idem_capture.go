package agentcore

// The response capture of an idempotent write. It lives beside api_idem.go
// rather than inside it: the table half of that file is at the 400-line
// architecture budget, and the capture is the "types" half that grows with the
// ResponseController seam (Unwrap) a long write needs to raise its deadline.

import (
	"bytes"
	"net/http"
)

// idemCapture buffers a handler response so the table can be updated before
// the client sees the status. It enforces the 4 MiB response bound.
type idemCapture struct {
	// base is the real writer when the caller passed one. Unwrap exposes it to
	// http.ResponseController so a handler can still extend its write deadline
	// while the response is captured. Nil (the callers that pass nothing) makes
	// Unwrap answer nil, which the controller reports as unsupported.
	base     http.ResponseWriter
	header   http.Header
	status   int
	body     bytes.Buffer
	overflow bool
}

// newIdemCapture builds the capture. The optional base is the ResponseWriter
// the handler would have written to without idempotency.
func newIdemCapture(base ...http.ResponseWriter) *idemCapture {
	c := &idemCapture{header: make(http.Header)}
	if len(base) > 0 {
		c.base = base[0]
	}
	return c
}

func (c *idemCapture) Header() http.Header { return c.header }

// Unwrap returns the real writer for http.ResponseController. Only the
// deadline controls may reach it: a handler under a capture writes one
// buffered JSON envelope through Write and never flushes.
func (c *idemCapture) Unwrap() http.ResponseWriter { return c.base }

func (c *idemCapture) WriteHeader(status int) {
	if c.status == 0 {
		c.status = status
	}
}

func (c *idemCapture) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	if c.overflow {
		return len(p), nil
	}
	if c.body.Len()+len(p) > idemResponseLimit {
		if room := idemResponseLimit - c.body.Len(); room > 0 {
			_, _ = c.body.Write(p[:room])
		}
		c.overflow = true
		return len(p), nil
	}
	_, _ = c.body.Write(p)
	return len(p), nil
}

func (c *idemCapture) statusCode() int {
	if c.status == 0 {
		return http.StatusOK
	}
	return c.status
}

// flush sends the captured response to the real writer after the idempotency
// row has been settled.
func (c *idemCapture) flush(w http.ResponseWriter) {
	for name, values := range c.header {
		w.Header()[name] = values
	}
	status := c.statusCode()
	w.WriteHeader(status)
	if c.body.Len() == 0 || status == http.StatusNoContent || status == http.StatusNotModified {
		return
	}
	_, _ = w.Write(c.body.Bytes())
}
