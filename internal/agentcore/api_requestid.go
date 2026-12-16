package agentcore

// Request correlation ids live apart from the router so api_server.go stays
// inside the architecture budget.

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// requestID echoes a caller-supplied id when it is short and safe, else mints
// one; it is never used as a filename or a log field separator.
func requestID(r *http.Request) string {
	if v := strings.TrimSpace(r.Header.Get("X-Request-Id")); isAPIRequestID(v) {
		return v
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("req_%d", time.Now().UnixNano())
	}
	return "req_" + hex.EncodeToString(b[:])
}

// isAPIRequestID accepts 8–128 characters of a conservative alphabet; anything
// else is replaced because the value ends up in logs.
func isAPIRequestID(v string) bool {
	if len(v) < 8 || len(v) > 128 {
		return false
	}
	for _, c := range v {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '-', c == '_', c == '.', c == ':':
		default:
			return false
		}
	}
	return true
}
