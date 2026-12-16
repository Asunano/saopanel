package api

// P2b-4: the upload body is the file, so the BFF's 4 MiB small-write reader
// cannot serve it. This file owns the one larger bound and the generic bounded
// reader; the write proxy keeps its 4 MiB default and calls the dispatcher
// with the agent path it already rebuilt.

import (
	"errors"
	"io"
	"net/http"
)

const (
	// agentFileUploadPath is the agent upload endpoint. It travels through the
	// existing write proxy: the same approval minting and status passthrough,
	// only the body bound changes.
	agentFileUploadPath = "/v1/files/upload"
	// agentUploadBodyMax is the P2 synchronous upload bound. The reader takes
	// one byte more so a body exactly at the limit passes.
	agentUploadBodyMax = 64 << 20
)

// readAgentWriteBodyFor picks the body bound for one proxied mutation. Upload
// is the only larger one; every other write keeps the 4 MiB limit.
func readAgentWriteBodyFor(w http.ResponseWriter, r *http.Request, agentPath string) ([]byte, bool) {
	if agentPath == agentFileUploadPath {
		return readBoundedBody(w, r, agentUploadBodyMax, "the request body exceeds 64 MiB")
	}
	return readAgentWriteBody(w, r)
}

// readBoundedBody buffers at most limit bytes and turns anything wider into the
// same 413 the small-write reader answers. The extra byte distinguishes
// "exactly at the limit" from "over it".
func readBoundedBody(w http.ResponseWriter, r *http.Request, limit int64, tooLarge string) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit+1))
	if err == nil && int64(len(body)) <= limit {
		return body, true
	}
	var maxErr *http.MaxBytesError
	if err != nil && !errors.As(err, &maxErr) {
		writeError(w, http.StatusBadRequest, "invalid_request", "cannot read the request body")
		return nil, false
	}
	writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", tooLarge)
	return nil, false
}
