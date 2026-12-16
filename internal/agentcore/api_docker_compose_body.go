package agentcore

// The bounded JSON reader shared by every compose write. It lives here so the
// route file stays inside the architecture budget.

import (
	"bytes"
	"io"
	"net/http"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// readComposeJSON reads the optional JSON body of a compose write. An absent or
// blank body is valid; unknown fields and trailing values are rejected. The
// bound follows the approval stage, since this file's routes are writes.
func readComposeJSON(w http.ResponseWriter, r *http.Request, rid string, v any) bool {
	if r.Body == nil {
		return true
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, composeBodyMaxBytes+1))
	if err != nil {
		writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"cannot read request body"))
		return false
	}
	if len(raw) > composeBodyMaxBytes {
		writePayloadTooLarge(w, rid, "request body exceeds the compose endpoint limit")
		return false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return true
	}
	if err := decodeStrict(raw, v); err != nil {
		writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerRequestInvalid,
			"request body is not valid JSON"))
		return false
	}
	return true
}
