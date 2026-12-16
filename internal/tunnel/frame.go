package tunnel

// Frame types, flags and the frame envelope. Metadata layout lives in meta.go
// and the byte-level reader/writer in codec.go.

import "fmt"

// Protocol version and wire bounds. MaxFramePayload is the P8-2 default of
// 1 MiB per frame: it bounds memory per connection independently of the
// stream size, which may be many GiB.
const (
	Version          = 1
	HeaderSize       = 8
	MaxFramePayload  = 1 << 20
	MaxMetadataBytes = 64 << 10
	MaxStreamIDBytes = 64
)

// UnknownBodyLen marks a body whose total length is not known in advance
// (chunked upload, SSE, a download without Content-Length).
const UnknownBodyLen int64 = -1

// FrameType is the one-byte frame discriminator.
type FrameType uint8

const (
	TypeRequest  FrameType = 0x01 // panel -> agent: open a stream
	TypeBody     FrameType = 0x02 // either direction: one body chunk
	TypeEnd      FrameType = 0x03 // either direction: body finished
	TypeResponse FrameType = 0x04 // agent -> panel: response metadata
	TypeError    FrameType = 0x05 // either direction: terminal failure
	TypeCancel   FrameType = 0x06 // either direction: abandon the stream
)

// Valid reports whether t is a frame type defined by this version.
func (t FrameType) Valid() bool {
	switch t {
	case TypeRequest, TypeBody, TypeEnd, TypeResponse, TypeError, TypeCancel:
		return true
	default:
		return false
	}
}

// String returns the plan-level frame name, for errors and tests.
func (t FrameType) String() string {
	switch t {
	case TypeRequest:
		return "REQUEST"
	case TypeBody:
		return "BODY"
	case TypeEnd:
		return "END"
	case TypeResponse:
		return "RESPONSE"
	case TypeError:
		return "ERROR"
	case TypeCancel:
		return "CANCEL"
	default:
		return fmt.Sprintf("FrameType(0x%02x)", uint8(t))
	}
}

// Flags is the one-byte frame flag set. Only BODY and END use flags in this
// version; every other type must send zero. Unknown bits are rejected rather
// than ignored so a future flag cannot be silently misread.
type Flags uint8

const (
	// FlagRequestBody says a BODY/END belongs to the request body.
	FlagRequestBody Flags = 1 << 0
	// FlagResponseBody says a BODY/END belongs to the response body.
	FlagResponseBody Flags = 1 << 1

	knownFlags = FlagRequestBody | FlagResponseBody
)

// BodyPhase names which side of a stream a BODY/END frame carries.
type BodyPhase uint8

const (
	PhaseRequest BodyPhase = iota + 1
	PhaseResponse
)

// String returns "request" or "response".
func (p BodyPhase) String() string {
	switch p {
	case PhaseRequest:
		return "request"
	case PhaseResponse:
		return "response"
	default:
		return fmt.Sprintf("BodyPhase(%d)", uint8(p))
	}
}

// flags returns the single flag bit that encodes p.
func (p BodyPhase) flags() (Flags, error) {
	switch p {
	case PhaseRequest:
		return FlagRequestBody, nil
	case PhaseResponse:
		return FlagResponseBody, nil
	default:
		return 0, fmt.Errorf("%w: unknown body phase %d", ErrInvalidFlags, uint8(p))
	}
}

// StreamID identifies one multiplexed request/response exchange. It is ASCII,
// non-empty, at most MaxStreamIDBytes, and limited to letters, digits, '-',
// '_', '.' and ':'; that keeps it log-safe and JSON-safe without escaping.
type StreamID string

// Validate reports whether id satisfies the stream ID alphabet and length.
func (id StreamID) Validate() error {
	s := string(id)
	if s == "" {
		return fmt.Errorf("%w: empty stream id", ErrInvalidStreamID)
	}
	if len(s) > MaxStreamIDBytes {
		return fmt.Errorf("%w: %d bytes exceeds %d", ErrInvalidStreamID, len(s), MaxStreamIDBytes)
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !validStreamIDByte(c) {
			return fmt.Errorf("%w: byte 0x%02x at %d is not allowed", ErrInvalidStreamID, c, i)
		}
	}
	return nil
}

// validStreamIDByte accepts ASCII letters, digits and the four separators the
// protocol allows.
func validStreamIDByte(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z':
		return true
	case c >= 'A' && c <= 'Z':
		return true
	case c >= '0' && c <= '9':
		return true
	case c == '-', c == '_', c == '.', c == ':':
		return true
	default:
		return false
	}
}

// Frame is one decoded frame. Payload is the raw payload: BODY bytes, empty
// for END/CANCEL, or JSON metadata for REQUEST/RESPONSE/ERROR.
type Frame struct {
	Type     FrameType
	Flags    Flags
	StreamID StreamID
	Payload  []byte
}

// Validate checks everything the codec can know about one frame: known type,
// valid stream ID, allow-listed flags, payload shape and metadata semantics.
func (f Frame) Validate() error {
	if !f.Type.Valid() {
		return fmt.Errorf("%w: 0x%02x", ErrUnknownType, uint8(f.Type))
	}
	if err := f.StreamID.Validate(); err != nil {
		return err
	}
	if len(f.Payload) > MaxFramePayload {
		return fmt.Errorf("%w: %d bytes exceeds %d", ErrFrameTooLarge, len(f.Payload), MaxFramePayload)
	}
	if err := f.Flags.validate(); err != nil {
		return err
	}
	if err := f.validateShape(); err != nil {
		return err
	}
	return f.validateMeta()
}

// validate rejects unknown flag bits and non-body frames that set any bit.
func (fl Flags) validate() error {
	if fl&^knownFlags != 0 {
		return fmt.Errorf("%w: unknown bits 0x%02x", ErrInvalidFlags, uint8(fl&^knownFlags))
	}
	return nil
}

// validateShape enforces the type/flag combination and the payload size class
// before metadata is parsed.
func (f Frame) validateShape() error {
	switch f.Type {
	case TypeBody, TypeEnd:
		if f.Flags != FlagRequestBody && f.Flags != FlagResponseBody {
			return fmt.Errorf("%w: %s needs exactly one body flag, got 0x%02x",
				ErrInvalidFlags, f.Type, uint8(f.Flags))
		}
	case TypeRequest, TypeResponse, TypeError:
		if f.Flags != 0 {
			return fmt.Errorf("%w: %s must not carry flags, got 0x%02x",
				ErrInvalidFlags, f.Type, uint8(f.Flags))
		}
	default:
		if f.Flags != 0 {
			return fmt.Errorf("%w: %s must not carry flags, got 0x%02x",
				ErrInvalidFlags, f.Type, uint8(f.Flags))
		}
	}
	switch f.Type {
	case TypeBody:
		if len(f.Payload) == 0 {
			return fmt.Errorf("%w: BODY payload is empty", ErrInvalidMetadata)
		}
	case TypeEnd, TypeCancel:
		if len(f.Payload) != 0 {
			return fmt.Errorf("%w: %s must have an empty payload, got %d bytes",
				ErrInvalidMetadata, f.Type, len(f.Payload))
		}
	case TypeRequest, TypeResponse, TypeError:
		if len(f.Payload) == 0 {
			return fmt.Errorf("%w: %s payload is empty", ErrInvalidMetadata, f.Type)
		}
		if len(f.Payload) > MaxMetadataBytes {
			return fmt.Errorf("%w: %s payload %d bytes exceeds %d",
				ErrMetadataTooLarge, f.Type, len(f.Payload), MaxMetadataBytes)
		}
	}
	return nil
}

// validateMeta parses the JSON metadata of a metadata-bearing frame, so a
// frame that only passes the shape check cannot reach a caller as "valid".
func (f Frame) validateMeta() error {
	switch f.Type {
	case TypeRequest:
		_, err := f.ParseRequest()
		return err
	case TypeResponse:
		_, err := f.ParseResponse()
		return err
	case TypeError:
		_, err := f.ParseError()
		return err
	default:
		return nil
	}
}

// BodyPhase returns the body phase of a BODY or END frame.
func (f Frame) BodyPhase() (BodyPhase, error) {
	if f.Type != TypeBody && f.Type != TypeEnd {
		return 0, fmt.Errorf("%w: %s has no body phase", ErrUnexpectedType, f.Type)
	}
	switch f.Flags {
	case FlagRequestBody:
		return PhaseRequest, nil
	case FlagResponseBody:
		return PhaseResponse, nil
	default:
		return 0, fmt.Errorf("%w: %s has flags 0x%02x", ErrInvalidFlags, f.Type, uint8(f.Flags))
	}
}

// RequestFrame builds a REQUEST frame from validated metadata.
func RequestFrame(id StreamID, meta RequestMeta) (Frame, error) {
	if err := meta.validate(); err != nil {
		return Frame{}, err
	}
	payload, err := encodeMeta(meta)
	if err != nil {
		return Frame{}, err
	}
	f := Frame{Type: TypeRequest, StreamID: id, Payload: payload}
	if err := f.Validate(); err != nil {
		return Frame{}, err
	}
	return f, nil
}

// BodyFrame builds a BODY frame, copying chunk so the caller may reuse its
// buffer after the call.
func BodyFrame(id StreamID, phase BodyPhase, chunk []byte) (Frame, error) {
	if len(chunk) == 0 {
		return Frame{}, fmt.Errorf("%w: BODY chunk is empty", ErrInvalidMetadata)
	}
	if len(chunk) > MaxFramePayload {
		return Frame{}, fmt.Errorf("%w: BODY chunk %d bytes exceeds %d",
			ErrFrameTooLarge, len(chunk), MaxFramePayload)
	}
	fl, err := phase.flags()
	if err != nil {
		return Frame{}, err
	}
	f := Frame{Type: TypeBody, Flags: fl, StreamID: id, Payload: append([]byte(nil), chunk...)}
	if err := f.Validate(); err != nil {
		return Frame{}, err
	}
	return f, nil
}

// EndFrame builds the END frame that closes one side of a stream body.
func EndFrame(id StreamID, phase BodyPhase) (Frame, error) {
	fl, err := phase.flags()
	if err != nil {
		return Frame{}, err
	}
	f := Frame{Type: TypeEnd, Flags: fl, StreamID: id}
	if err := f.Validate(); err != nil {
		return Frame{}, err
	}
	return f, nil
}

// ResponseFrame builds a RESPONSE frame from validated metadata.
func ResponseFrame(id StreamID, meta ResponseMeta) (Frame, error) {
	if err := meta.validate(); err != nil {
		return Frame{}, err
	}
	payload, err := encodeMeta(meta)
	if err != nil {
		return Frame{}, err
	}
	f := Frame{Type: TypeResponse, StreamID: id, Payload: payload}
	if err := f.Validate(); err != nil {
		return Frame{}, err
	}
	return f, nil
}

// ErrorFrame builds a terminal ERROR frame.
func ErrorFrame(id StreamID, meta ErrorMeta) (Frame, error) {
	if err := meta.validate(); err != nil {
		return Frame{}, err
	}
	payload, err := encodeMeta(meta)
	if err != nil {
		return Frame{}, err
	}
	f := Frame{Type: TypeError, StreamID: id, Payload: payload}
	if err := f.Validate(); err != nil {
		return Frame{}, err
	}
	return f, nil
}

// CancelFrame builds a terminal CANCEL frame. Its payload is empty by design:
// a cancel needs no reason on the wire, and the receiver may answer its own
// ERROR with a diagnostic if it wants one.
func CancelFrame(id StreamID) (Frame, error) {
	f := Frame{Type: TypeCancel, StreamID: id}
	if err := f.Validate(); err != nil {
		return Frame{}, err
	}
	return f, nil
}
