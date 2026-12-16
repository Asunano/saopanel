package tunnel

// Metadata carried by REQUEST, RESPONSE and ERROR. The schema is JSON on the
// wire and deliberately independent of internal/bff and internal/api: Header
// is an ordered name/values pair, not net/http.Header, and the adapter in a
// later slice is the only place that knows both.
//
// Header order and repeated names are preserved. A sender that wants
// net/http's canonical spelling must canonicalize before it builds the frame;
// this layer never rewrites a name.

import (
	"encoding/json"
	"fmt"
	"time"
)

// Metadata bounds. MaxMetadataBytes caps the whole encoded JSON object; these
// caps keep one header line or one method from consuming that budget alone.
const (
	MaxHeaderCount       = 128
	MaxHeaderNameBytes   = 256
	MaxHeaderValueBytes  = 8 << 10
	MaxMethodBytes       = 16
	MaxPathBytes         = 8 << 10
	MaxQueryBytes        = 8 << 10
	MaxErrorCodeBytes    = 64
	MaxErrorMessageBytes = 4 << 10
)

// MaxIdleTimeout is the ceiling of RequestMeta.IdleTimeoutMS: four hours, the
// same total budget one tunnel stream may live for. A longer idle window would
// only let a stuck peer hold a stream slot past the total budget.
const MaxIdleTimeout = 4 * time.Hour

// MaxIdleTimeoutMS is MaxIdleTimeout in the wire unit.
const MaxIdleTimeoutMS = int64(MaxIdleTimeout / time.Millisecond)

// IdleWindow resolves the idle window of one stream: the REQUEST's override
// when it carries a positive value, otherwise the receiver's default. The
// override is capped at MaxIdleTimeout so neither end waits longer than a
// stream may live.
func IdleWindow(def time.Duration, overrideMS int64) time.Duration {
	switch {
	case overrideMS <= 0:
		return def
	case overrideMS >= MaxIdleTimeoutMS:
		return MaxIdleTimeout
	default:
		return time.Duration(overrideMS) * time.Millisecond
	}
}

// Header is one header line. Values keeps repeated values for one name in
// order, so a protocol layer never has to join and re-split them.
type Header struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

// RequestMeta is the payload of a REQUEST frame. Path is the agent path (with
// no query), Query is the raw query without a leading '?', and BodyLen is the
// exact request body length or UnknownBodyLen when it streams.
type RequestMeta struct {
	Method  string   `json:"method"`
	Path    string   `json:"path"`
	Query   string   `json:"query,omitempty"`
	Headers []Header `json:"headers,omitempty"`
	BodyLen int64    `json:"body_len"`
	// IdleTimeoutMS overrides the receiver's default stream idle window for
	// this one stream, in milliseconds. 0 or an absent field keeps the default;
	// a negative value or one above MaxIdleTimeoutMS is invalid metadata.
	IdleTimeoutMS int64 `json:"idle_timeout_ms,omitempty"`
}

// ResponseMeta is the payload of a RESPONSE frame. BodyLen follows the same
// convention as RequestMeta.BodyLen.
type ResponseMeta struct {
	Status  int      `json:"status"`
	Headers []Header `json:"headers,omitempty"`
	BodyLen int64    `json:"body_len"`
}

// ErrorMeta is the payload of an ERROR frame. Code is a stable machine token;
// Message is diagnostic text and must not carry a credential.
type ErrorMeta struct {
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
}

// ParseRequest decodes and validates the metadata of a REQUEST frame.
func (f Frame) ParseRequest() (RequestMeta, error) {
	var m RequestMeta
	if f.Type != TypeRequest {
		return m, fmt.Errorf("%w: %s is not REQUEST", ErrUnexpectedType, f.Type)
	}
	if err := decodeMeta(f.Payload, &m); err != nil {
		return m, err
	}
	if err := m.validate(); err != nil {
		return m, err
	}
	return m, nil
}

// ParseResponse decodes and validates the metadata of a RESPONSE frame.
func (f Frame) ParseResponse() (ResponseMeta, error) {
	var m ResponseMeta
	if f.Type != TypeResponse {
		return m, fmt.Errorf("%w: %s is not RESPONSE", ErrUnexpectedType, f.Type)
	}
	if err := decodeMeta(f.Payload, &m); err != nil {
		return m, err
	}
	if err := m.validate(); err != nil {
		return m, err
	}
	return m, nil
}

// ParseError decodes and validates the metadata of an ERROR frame.
func (f Frame) ParseError() (ErrorMeta, error) {
	var m ErrorMeta
	if f.Type != TypeError {
		return m, fmt.Errorf("%w: %s is not ERROR", ErrUnexpectedType, f.Type)
	}
	if err := decodeMeta(f.Payload, &m); err != nil {
		return m, err
	}
	if err := m.validate(); err != nil {
		return m, err
	}
	return m, nil
}

// encodeMeta marshals one metadata object and enforces the encoded bound, not
// just the sum of field sizes: JSON escaping counts against the same budget.
func encodeMeta(v any) ([]byte, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("%w: marshal: %v", ErrInvalidMetadata, err)
	}
	if len(payload) > MaxMetadataBytes {
		return nil, fmt.Errorf("%w: %d bytes exceeds %d", ErrMetadataTooLarge, len(payload), MaxMetadataBytes)
	}
	return payload, nil
}

// decodeMeta checks the size before unmarshalling, so a decoder never parses a
// metadata object larger than the same bound the encoder enforced.
func decodeMeta(payload []byte, v any) error {
	if len(payload) == 0 {
		return fmt.Errorf("%w: empty metadata payload", ErrInvalidMetadata)
	}
	if len(payload) > MaxMetadataBytes {
		return fmt.Errorf("%w: %d bytes exceeds %d", ErrMetadataTooLarge, len(payload), MaxMetadataBytes)
	}
	if err := json.Unmarshal(payload, v); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidMetadata, err)
	}
	return nil
}

// validate checks every REQUEST field except the wire bounds already covered
// by the payload limit.
func (m RequestMeta) validate() error {
	if err := validateMethod(m.Method); err != nil {
		return err
	}
	if err := validatePath(m.Path); err != nil {
		return err
	}
	if err := validateQuery(m.Query); err != nil {
		return err
	}
	if err := validateHeaders(m.Headers); err != nil {
		return err
	}
	if m.IdleTimeoutMS < 0 || m.IdleTimeoutMS > MaxIdleTimeoutMS {
		return fmt.Errorf("%w: request idle_timeout_ms %d is outside 0..%d",
			ErrInvalidMetadata, m.IdleTimeoutMS, MaxIdleTimeoutMS)
	}
	return validateBodyLen("request", m.BodyLen)
}

// validate checks the RESPONSE fields.
func (m ResponseMeta) validate() error {
	if m.Status < 100 || m.Status > 599 {
		return fmt.Errorf("%w: response status %d is outside 100..599", ErrInvalidMetadata, m.Status)
	}
	if err := validateHeaders(m.Headers); err != nil {
		return err
	}
	return validateBodyLen("response", m.BodyLen)
}

// validate checks the ERROR fields.
func (m ErrorMeta) validate() error {
	if m.Code == "" {
		return fmt.Errorf("%w: error code is empty", ErrInvalidMetadata)
	}
	if len(m.Code) > MaxErrorCodeBytes {
		return fmt.Errorf("%w: error code %d bytes exceeds %d", ErrInvalidMetadata, len(m.Code), MaxErrorCodeBytes)
	}
	for i := 0; i < len(m.Code); i++ {
		if !validCodeByte(m.Code[i]) {
			return fmt.Errorf("%w: error code byte 0x%02x at %d", ErrInvalidMetadata, m.Code[i], i)
		}
	}
	if len(m.Message) > MaxErrorMessageBytes {
		return fmt.Errorf("%w: error message %d bytes exceeds %d", ErrInvalidMetadata, len(m.Message), MaxErrorMessageBytes)
	}
	return rejectNUL("error message", m.Message)
}

// validateBodyLen accepts "no body" (0), a positive length, or the explicit
// unknown marker. Negative values other than -1 are a sender bug.
func validateBodyLen(what string, n int64) error {
	if n < UnknownBodyLen {
		return fmt.Errorf("%w: %s body_len %d is below -1", ErrInvalidMetadata, what, n)
	}
	return nil
}

// validateMethod keeps a method to an HTTP token and a small fixed budget.
func validateMethod(method string) error {
	if method == "" {
		return fmt.Errorf("%w: method is empty", ErrInvalidMetadata)
	}
	if len(method) > MaxMethodBytes {
		return fmt.Errorf("%w: method %d bytes exceeds %d", ErrInvalidMetadata, len(method), MaxMethodBytes)
	}
	for i := 0; i < len(method); i++ {
		if !isTokenByte(method[i]) {
			return fmt.Errorf("%w: method byte 0x%02x at %d is not a token", ErrInvalidMetadata, method[i], i)
		}
	}
	return nil
}

// validatePath requires an absolute path with no control bytes, query or
// fragment: the query travels in Query so the agent never has to split one
// string back apart.
func validatePath(p string) error {
	if p == "" {
		return fmt.Errorf("%w: path is empty", ErrInvalidMetadata)
	}
	if len(p) > MaxPathBytes {
		return fmt.Errorf("%w: path %d bytes exceeds %d", ErrInvalidMetadata, len(p), MaxPathBytes)
	}
	if p[0] != '/' {
		return fmt.Errorf("%w: path %q is not absolute", ErrInvalidMetadata, p)
	}
	if err := rejectControl("path", p); err != nil {
		return err
	}
	if hasAny(p, "?#") {
		return fmt.Errorf("%w: path must not carry a query or fragment", ErrInvalidMetadata)
	}
	return nil
}

// validateQuery accepts the raw query without its leading '?'. It is opaque
// except for control bytes and a fragment marker.
func validateQuery(q string) error {
	if q == "" {
		return nil
	}
	if len(q) > MaxQueryBytes {
		return fmt.Errorf("%w: query %d bytes exceeds %d", ErrInvalidMetadata, len(q), MaxQueryBytes)
	}
	if q[0] == '?' {
		return fmt.Errorf("%w: query must not start with '?'", ErrInvalidMetadata)
	}
	if err := rejectControl("query", q); err != nil {
		return err
	}
	if hasAny(q, "#") {
		return fmt.Errorf("%w: query must not carry a fragment", ErrInvalidMetadata)
	}
	return nil
}

// validateHeaders enforces count and per-line bounds. Duplicate names are
// allowed on purpose: HTTP permits them and flattening would lose semantics.
func validateHeaders(headers []Header) error {
	if len(headers) > MaxHeaderCount {
		return fmt.Errorf("%w: %d headers exceeds %d", ErrInvalidMetadata, len(headers), MaxHeaderCount)
	}
	for i, h := range headers {
		if err := validateHeader(h); err != nil {
			return fmt.Errorf("%w: header %d: %v", ErrInvalidMetadata, i, err)
		}
	}
	return nil
}

// validateHeader checks one header line, keeping validateHeaders shallow
// enough for the structure budget.
func validateHeader(h Header) error {
	if err := validateHeaderName(h.Name); err != nil {
		return err
	}
	if len(h.Values) == 0 {
		return fmt.Errorf("%w: header %q has no values", ErrInvalidMetadata, h.Name)
	}
	for i, v := range h.Values {
		if len(v) > MaxHeaderValueBytes {
			return fmt.Errorf("%w: header %q value %d is %d bytes, exceeds %d",
				ErrInvalidMetadata, h.Name, i, len(v), MaxHeaderValueBytes)
		}
		if err := rejectHeaderValue(h.Name, v); err != nil {
			return err
		}
	}
	return nil
}

// validateHeaderName keeps one header name to a non-empty HTTP token.
func validateHeaderName(name string) error {
	if name == "" {
		return fmt.Errorf("%w: header name is empty", ErrInvalidMetadata)
	}
	if len(name) > MaxHeaderNameBytes {
		return fmt.Errorf("%w: header name %d bytes exceeds %d", ErrInvalidMetadata, len(name), MaxHeaderNameBytes)
	}
	for i := 0; i < len(name); i++ {
		if !isTokenByte(name[i]) {
			return fmt.Errorf("%w: header name byte 0x%02x at %d", ErrInvalidMetadata, name[i], i)
		}
	}
	return nil
}

// rejectHeaderValue refuses CR/LF/NUL, the bytes that turn a value into a
// second header line, but otherwise leaves the value opaque.
func rejectHeaderValue(name, value string) error {
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case 0, '\r', '\n':
			return fmt.Errorf("%w: header %q value %d carries byte 0x%02x",
				ErrInvalidMetadata, name, i, value[i])
		}
	}
	return nil
}

// rejectControl refuses bytes below SP and DEL; metadata is text or JSON.
func rejectControl(what, s string) error {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return fmt.Errorf("%w: %s carries control byte 0x%02x at %d", ErrInvalidMetadata, what, s[i], i)
		}
	}
	return nil
}

// rejectNUL is rejectControl's narrower sibling for diagnostic text where a
// tab or newline is harmless but a NUL would truncate a C consumer.
func rejectNUL(what, s string) error {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			return fmt.Errorf("%w: %s carries NUL at %d", ErrInvalidMetadata, what, i)
		}
	}
	return nil
}

// hasAny reports whether s contains one of the bytes in set.
func hasAny(s, set string) bool {
	for i := 0; i < len(s); i++ {
		for j := 0; j < len(set); j++ {
			if s[i] == set[j] {
				return true
			}
		}
	}
	return false
}

// isTokenByte is RFC 9110's tchar set.
func isTokenByte(c byte) bool {
	switch c {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	}
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// validCodeByte keeps an error code to letters, digits and '_', '-', '.', ':'
// so it is safe in logs and as a metric label.
func validCodeByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		c == '_' || c == '-' || c == '.' || c == ':'
}
