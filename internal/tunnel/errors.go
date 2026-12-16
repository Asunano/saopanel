package tunnel

import "errors"

// Wire and state errors. Every validation failure in this package wraps one of
// these, so a caller can distinguish "this peer is broken, close the
// connection" from an I/O failure without matching error strings.
var (
	// ErrTruncatedFrame means the reader ended inside a header, stream ID or
	// payload. A clean end between frames is io.EOF, not this error.
	ErrTruncatedFrame = errors.New("tunnel: truncated frame")
	// ErrUnknownVersion means the peer sent a version this build cannot read.
	ErrUnknownVersion = errors.New("tunnel: unknown protocol version")
	// ErrUnknownType means the type byte is outside the frozen frame set.
	ErrUnknownType = errors.New("tunnel: unknown frame type")
	// ErrInvalidFlags means unknown flag bits or a flag on the wrong frame type.
	ErrInvalidFlags = errors.New("tunnel: invalid frame flags")
	// ErrInvalidStreamID means an empty, overlong or non-ASCII stream ID.
	ErrInvalidStreamID = errors.New("tunnel: invalid stream id")
	// ErrFrameTooLarge means the declared or actual payload exceeds
	// MaxFramePayload. The decoder rejects the length before allocating it.
	ErrFrameTooLarge = errors.New("tunnel: frame payload too large")
	// ErrMetadataTooLarge means REQUEST/RESPONSE/ERROR JSON exceeds
	// MaxMetadataBytes.
	ErrMetadataTooLarge = errors.New("tunnel: metadata too large")
	// ErrInvalidMetadata means malformed JSON or a metadata field outside its
	// contract (method, path, status, header, error code).
	ErrInvalidMetadata = errors.New("tunnel: invalid metadata")
	// ErrUnexpectedType means the frame type is not valid for the requested
	// operation, for example BodyPhase on a REQUEST.
	ErrUnexpectedType = errors.New("tunnel: unexpected frame type")

	// ErrNilIO means an Encoder or Decoder was built without a reader/writer.
	ErrNilIO = errors.New("tunnel: nil reader or writer")

	// ErrDuplicateStream means REQUEST reuses an ID that is still active.
	ErrDuplicateStream = errors.New("tunnel: duplicate stream")
	// ErrUnknownStream means a frame names a stream the tracker never saw.
	ErrUnknownStream = errors.New("tunnel: unknown stream")
	// ErrStreamClosed means a body frame arrived after that side's END.
	ErrStreamClosed = errors.New("tunnel: stream body already closed")
	// ErrBodyLengthMismatch means BODY bytes disagree with the BodyLen declared
	// on REQUEST/RESPONSE, or END arrived before that length was reached.
	ErrBodyLengthMismatch = errors.New("tunnel: body length mismatch")
	// ErrDuplicateResponse means a second RESPONSE arrived for one stream.
	ErrDuplicateResponse = errors.New("tunnel: duplicate response")
)
