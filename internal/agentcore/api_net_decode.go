package agentcore

// Shared strict JSON decoding for the net and cmd surfaces. Unknown fields,
// trailing JSON values and an empty body are refused with 422 args_invalid;
// an oversized body keeps the existing 413 payload_too_large shape.

import (
	"bytes"
	"io"
	"net/http"
)

func decodeStrictBody(w http.ResponseWriter, r *http.Request, rid string, limit int64, v any) bool {
	if r.Body == nil {
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid, "request body is required", rid)
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid, "cannot read request body", rid)
		return false
	}
	if int64(len(raw)) > limit {
		writePayloadTooLarge(w, rid, "request body exceeds the JSON endpoint limit")
		return false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid, "request body is required", rid)
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	if err := decodeStrict(raw, v); err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
			"request body is not valid JSON", rid)
		return false
	}
	return true
}
