package agentcore

// P2b-2: idempotency for the agent-side file writes. The order is method,
// idempotency, approval, handler: a same-key retry replays the stored response
// without spending the approval token, while a missing key keeps the old path.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// apiIdemHeader is the only idempotency header (docs/design/agent-api.md
	// §6.1). The scope keeps the key local to one client, method and target.
	apiIdemHeader = "Idempotency-Key"
	// apiIdemReplayedHeader marks a response that came from the table rather
	// than from a handler.
	apiIdemReplayedHeader = "Idempotent-Replayed"
	// idemTTL is §6.1's replay window. Expired rows are not swept in P2b-2;
	// they can no longer be replayed after the caller changes the key.
	idemTTL = 24 * time.Hour
	// idemMaxKeyBytes bounds the header before it reaches SQLite.
	idemMaxKeyBytes = 128
	// idemResponseLimit is the §2.6 JSON response bound. A larger handler
	// response is an explicit failure, never an un-replayable silent success.
	idemResponseLimit = maxJSONResponseBytes
)

// Stable idempotency codes. The client maps them to user text.
const (
	codeIdemConflict    = "idempotency_conflict"
	codeIdemInProgress  = "idempotency_in_progress"
	codeIdemUnavailable = "idempotency_unavailable"
	codeIdemTooLarge    = "idempotency_response_too_large"
)

// writeToolMethod is the one HTTP method each routed write tool accepts.
var writeToolMethod = map[string]string{
	apiToolFilesDelete:       http.MethodDelete,
	apiToolFilesWrite:        http.MethodPut,
	apiToolFilesUpload:       http.MethodPost,
	apiToolFilesMkdir:        http.MethodPost,
	apiToolFilesRename:       http.MethodPost,
	apiToolFilesCopy:         http.MethodPost,
	apiToolFilesChmod:        http.MethodPost,
	apiToolFilesChown:        http.MethodPost,
	apiToolFilesTrashRestore: http.MethodPost,
	apiToolFilesTrashPurge:   http.MethodPost,
}

// idemPending is the scope of one in-flight write; it is also the delete/update
// key after the handler returns.
type idemPending struct {
	key, method, target, bodySHA, requestID string
}

// idemStored is one completed row, ready to replay.
type idemStored struct {
	status    int
	body      []byte
	bodySHA   string
	requestID string
}

// requireWriteMethod is the method gate runWrite owns. The route switch has
// already narrowed the path; this keeps a known path from accepting another
// method and reports the one it does accept.
func requireWriteMethod(w http.ResponseWriter, r *http.Request, method, rid string) bool {
	if method != "" && r.Method == method {
		return true
	}
	if method == "" {
		method = http.MethodPost
	}
	writeMethodNotAllowed(w, rid, method)
	return false
}

// beginIdempotent returns pending=nil when the request carries no key (the old
// path) and handled=false when it has already written the response (a replay,
// a conflict, an in-progress row or a validation/DB failure).
func (s *APIServer) beginIdempotent(w http.ResponseWriter, r *http.Request, rid string) (*idemPending, bool) {
	key, present, ok := idemRequestKey(w, r, rid)
	if !ok {
		return nil, false
	}
	if !present {
		return nil, true
	}
	if s.db == nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeIdemUnavailable,
			"idempotency is not configured on this node", rid)
		return nil, false
	}
	body, ok := readIdemBody(w, r, rid)
	if !ok {
		return nil, false
	}
	p := &idemPending{
		key: key, method: r.Method, target: r.URL.RequestURI(),
		bodySHA: idemBodyHash(body), requestID: rid,
	}
	inserted, err := s.insertIdemRow(r.Context(), p)
	if err != nil {
		s.log.Error("agent api: begin idempotency row", "err", err, "request_id", rid)
		writeAPIError(w, http.StatusServiceUnavailable, codeIdemUnavailable,
			"cannot record the idempotency key", rid)
		return nil, false
	}
	if inserted {
		return p, true
	}
	// Another request won the unique-key race. Its row is the first response;
	// this one is a replay, a body conflict or still in progress.
	s.replayIdempotent(w, r, p, rid)
	return nil, false
}

// idemRequestKey trims and validates the header. present=false means the old
// path; ok=false means the request was answered with 422.
func idemRequestKey(w http.ResponseWriter, r *http.Request, rid string) (key string, present, ok bool) {
	key = strings.TrimSpace(r.Header.Get(apiIdemHeader))
	if key == "" {
		return "", false, true
	}
	if len(key) > idemMaxKeyBytes {
		writeAPIFieldError(w, rid, apiIdemHeader,
			"Idempotency-Key is longer than 128 bytes")
		return "", true, false
	}
	if !validIdemKey(key) {
		writeAPIFieldError(w, rid, apiIdemHeader,
			"Idempotency-Key contains characters outside [A-Za-z0-9._:-]")
		return "", true, false
	}
	return key, true, true
}

// validIdemKey is §6.1's alphabet. The 8-character minimum is not enforced:
// the agent treats any non-empty trimmed key as a deliberate client key, and a
// short key is still a stable scope.
func validIdemKey(key string) bool {
	for i := 0; i < len(key); i++ {
		c := key[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '-', c == '_', c == '.', c == ':':
		default:
			return false
		}
	}
	return true
}

// readIdemBody buffers the raw body once for body_sha256 and restores it for
// approval and the handler. The limit follows the route; the extra byte tells
// "exactly at the limit" from "over it".
func readIdemBody(w http.ResponseWriter, r *http.Request, rid string) ([]byte, bool) {
	if r.Body == nil {
		return nil, true
	}
	limit := requestBodyLimit(r)
	if r.ContentLength > limit {
		writePayloadTooLarge(w, rid, "request body exceeds the endpoint limit")
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot read request body", rid)
		return nil, false
	}
	if int64(len(body)) > limit {
		writePayloadTooLarge(w, rid, "request body exceeds the endpoint limit")
		return nil, false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	return body, true
}

// idemBodyHash is the stored body fingerprint: "sha256:" plus lowercase hex.
func idemBodyHash(body []byte) string {
	sum := sha256.Sum256(body)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// insertIdemRow reserves the scope. ON CONFLICT DO NOTHING makes the unique
// index the race arbiter: exactly one request gets rows == 1.
func (s *APIServer) insertIdemRow(ctx context.Context, p *idemPending) (bool, error) {
	now := s.now()
	res, err := s.db.SQL().ExecContext(ctx, `INSERT INTO idempotency_keys
		(node_id, client_id, method, request_target, idempotency_key,
		 body_sha256, request_id, status_code, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, ?)
		ON CONFLICT DO NOTHING`,
		s.agent.NodeID(), apiClientIDLocal, p.method, p.target, p.key,
		p.bodySHA, p.requestID, now.UnixMilli(), now.Add(idemTTL).UnixMilli())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// replayIdempotent handles the three meanings of an existing scope. The
// status is checked before the body hash: status 0 means the first request has
// not finished, so "different body" is not yet a conflict.
func (s *APIServer) replayIdempotent(w http.ResponseWriter, r *http.Request,
	p *idemPending, rid string) {
	stored, found, err := s.lookupIdemRow(r.Context(), p)
	if err != nil {
		s.log.Error("agent api: read idempotency row", "err", err, "request_id", rid)
		writeAPIError(w, http.StatusServiceUnavailable, codeIdemUnavailable,
			"cannot read the idempotency key", rid)
		return
	}
	if !found {
		// The row disappeared between the conflict and the read. There is no
		// first response to replay and retrying the insert could loop.
		writeAPIError(w, http.StatusServiceUnavailable, codeIdemUnavailable,
			"the idempotency row disappeared", rid)
		return
	}
	if stored.status == 0 {
		w.Header().Set("Retry-After", "1")
		writeAPIError(w, http.StatusConflict, codeIdemInProgress,
			"a request with this Idempotency-Key is still running", rid)
		return
	}
	if stored.bodySHA != p.bodySHA {
		writeAPIErrorDetails(w, http.StatusConflict, codeIdemConflict,
			"Idempotency-Key was already used for a different request body", rid,
			map[string]any{"original_request_id": stored.requestID})
		return
	}
	replayIdemResponse(w, stored)
}

// lookupIdemRow reads the completed or in-progress row for this scope. Scanning
// response_body into []byte tolerates the NULL placeholder without importing
// database/sql (rule 10 keeps transport and SQL apart).
func (s *APIServer) lookupIdemRow(ctx context.Context, p *idemPending) (idemStored, bool, error) {
	rows, err := s.db.SQL().QueryContext(ctx, `SELECT status_code, response_body,
		body_sha256, request_id FROM idempotency_keys
		WHERE node_id = ? AND client_id = ? AND method = ?
		  AND request_target = ? AND idempotency_key = ?`,
		s.agent.NodeID(), apiClientIDLocal, p.method, p.target, p.key)
	if err != nil {
		return idemStored{}, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return idemStored{}, false, rows.Err()
	}
	var st idemStored
	if err := rows.Scan(&st.status, &st.body, &st.bodySHA, &st.requestID); err != nil {
		return idemStored{}, false, err
	}
	return st, true, rows.Err()
}

// replayIdemResponse writes the first status and body verbatim, adding the
// header that tells the client this was not a second execution.
func replayIdemResponse(w http.ResponseWriter, stored idemStored) {
	w.Header().Set(apiIdemReplayedHeader, "true")
	if len(stored.body) > 0 {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
	w.WriteHeader(stored.status)
	if len(stored.body) > 0 && stored.status != http.StatusNoContent &&
		stored.status != http.StatusNotModified {
		_, _ = w.Write(stored.body)
	}
}

// idemCapture and its methods live in api_idem_capture.go.

// finishIdempotent settles the placeholder: 2xx stores the status and body,
// every other outcome deletes it so a corrected retry can run. A response over
// the capture bound is an explicit 500 instead of a silently un-replayable
// success.
func (s *APIServer) finishIdempotent(w http.ResponseWriter, cap *idemCapture,
	p *idemPending, rid string) {
	if cap.overflow {
		s.abortIdempotent(context.Background(), p)
		writeAPIError(w, http.StatusInternalServerError, codeIdemTooLarge,
			"the handler response exceeds the 4 MiB idempotency limit", rid)
		return
	}
	status := cap.statusCode()
	if status >= 200 && status < 300 {
		s.completeIdemRow(p, status, cap.body.Bytes())
	} else {
		s.abortIdempotent(context.Background(), p)
	}
	cap.flush(w)
}

// completeIdemRow turns the placeholder into a replayable response. A DB
// failure cannot undo the file write, so it is logged and the placeholder is
// removed; the client still receives the handler's real answer.
func (s *APIServer) completeIdemRow(p *idemPending, status int, body []byte) {
	res, err := s.db.SQL().ExecContext(context.Background(), `UPDATE idempotency_keys
		SET status_code = ?, response_body = ?
		WHERE node_id = ? AND client_id = ? AND method = ?
		  AND request_target = ? AND idempotency_key = ?`,
		status, string(body), s.agent.NodeID(), apiClientIDLocal,
		p.method, p.target, p.key)
	if err != nil {
		s.log.Error("agent api: complete idempotency row", "err", err, "request_id", p.requestID)
		s.abortIdempotent(context.Background(), p)
		return
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		s.log.Warn("agent api: idempotency row vanished before completion",
			"request_id", p.requestID)
	}
}

// abortIdempotent drops a placeholder. The delete is idempotent, so failing
// approval, a non-2xx handler and the panic guard may all call it.
func (s *APIServer) abortIdempotent(ctx context.Context, p *idemPending) {
	if p == nil || s.db == nil {
		return
	}
	_, err := s.db.SQL().ExecContext(ctx, `DELETE FROM idempotency_keys
		WHERE node_id = ? AND client_id = ? AND method = ?
		  AND request_target = ? AND idempotency_key = ?`,
		s.agent.NodeID(), apiClientIDLocal, p.method, p.target, p.key)
	if err != nil {
		s.log.Error("agent api: drop idempotency placeholder", "err", err,
			"request_id", p.requestID)
	}
}
