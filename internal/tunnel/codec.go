package tunnel

// Byte-level frame codec. Encoder and Decoder are deliberately stateless and
// unbuffered: one call writes or reads exactly one frame, and a body is never
// held beyond the current chunk. The concurrency contract is in doc.go —
// one writer per Encoder, one reader per Decoder.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Encoder writes frames to w. It is not safe for concurrent use: callers
// serialize frames from all streams through one Encoder so a frame is never
// interleaved with another frame's header.
type Encoder struct {
	w io.Writer
}

// NewEncoder returns an Encoder writing to w. A nil w fails on the first
// WriteFrame instead of panicking later.
func NewEncoder(w io.Writer) *Encoder {
	return &Encoder{w: w}
}

// WriteFrame validates f and writes header, stream ID and payload in that
// order. It does not flush a buffered writer and does not retain f.Payload.
// A partial write leaves the byte stream unusable: the caller must close the
// connection rather than try to continue at the next frame boundary.
func (e *Encoder) WriteFrame(f Frame) error {
	if e == nil || e.w == nil {
		return ErrNilIO
	}
	if err := f.Validate(); err != nil {
		return err
	}
	var hdr [HeaderSize]byte
	hdr[0] = Version
	hdr[1] = byte(f.Type)
	hdr[2] = byte(f.Flags)
	hdr[3] = byte(len(f.StreamID))
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(f.Payload)))

	if err := writeAll(e.w, hdr[:]); err != nil {
		return fmt.Errorf("tunnel: write header: %w", err)
	}
	if err := writeAll(e.w, []byte(f.StreamID)); err != nil {
		return fmt.Errorf("tunnel: write stream id: %w", err)
	}
	if len(f.Payload) > 0 {
		if err := writeAll(e.w, f.Payload); err != nil {
			return fmt.Errorf("tunnel: write payload: %w", err)
		}
	}
	return nil
}

// Decoder reads frames from r. It is not safe for concurrent use: one reader
// owns the stream, and the returned Frame is the only buffer retained.
type Decoder struct {
	r io.Reader
}

// NewDecoder returns a Decoder reading from r.
func NewDecoder(r io.Reader) *Decoder {
	return &Decoder{r: r}
}

// frameHeader is the parsed fixed header plus the length fields needed to read
// the variable part.
type frameHeader struct {
	typ        FrameType
	flags      Flags
	idLen      int
	payloadLen int
}

// ReadFrame reads and validates exactly one frame. It returns io.EOF when the
// reader ends cleanly between frames, and an error wrapping ErrTruncatedFrame
// when it ends inside a header, stream ID or payload.
func (d *Decoder) ReadFrame() (Frame, error) {
	if d == nil || d.r == nil {
		return Frame{}, ErrNilIO
	}
	h, err := d.readHeader()
	if err != nil {
		return Frame{}, err
	}
	id, err := readStreamID(d.r, h.idLen)
	if err != nil {
		return Frame{}, err
	}
	payload, err := readPayload(d.r, h.payloadLen)
	if err != nil {
		return Frame{}, err
	}
	f := Frame{Type: h.typ, Flags: h.flags, StreamID: id, Payload: payload}
	if err := f.Validate(); err != nil {
		return Frame{}, err
	}
	return f, nil
}

// readHeader reads the fixed part, then rejects every bound violation before a
// payload buffer is allocated.
func (d *Decoder) readHeader() (frameHeader, error) {
	var buf [HeaderSize]byte
	n, err := io.ReadFull(d.r, buf[:])
	if err != nil {
		if n == 0 && errors.Is(err, io.EOF) {
			return frameHeader{}, io.EOF
		}
		return frameHeader{}, fmt.Errorf("%w: header: %v", ErrTruncatedFrame, err)
	}
	h := frameHeader{
		typ:        FrameType(buf[1]),
		flags:      Flags(buf[2]),
		idLen:      int(buf[3]),
		payloadLen: int(binary.BigEndian.Uint32(buf[4:])),
	}
	if buf[0] != Version {
		return frameHeader{}, fmt.Errorf("%w: got %d, want %d", ErrUnknownVersion, buf[0], Version)
	}
	if !h.typ.Valid() {
		return frameHeader{}, fmt.Errorf("%w: 0x%02x", ErrUnknownType, uint8(h.typ))
	}
	if err := h.flags.validate(); err != nil {
		return frameHeader{}, err
	}
	if h.idLen == 0 || h.idLen > MaxStreamIDBytes {
		return frameHeader{}, fmt.Errorf("%w: %d bytes, want 1..%d",
			ErrInvalidStreamID, h.idLen, MaxStreamIDBytes)
	}
	if h.payloadLen > MaxFramePayload {
		return frameHeader{}, fmt.Errorf("%w: %d bytes exceeds %d",
			ErrFrameTooLarge, h.payloadLen, MaxFramePayload)
	}
	if err := h.checkShape(); err != nil {
		return frameHeader{}, err
	}
	return h, nil
}

// checkShape rejects a type/flag/length combination before the variable part
// is read. Metadata JSON is parsed later by Frame.Validate.
func (h frameHeader) checkShape() error {
	switch h.typ {
	case TypeBody, TypeEnd:
		if h.flags != FlagRequestBody && h.flags != FlagResponseBody {
			return fmt.Errorf("%w: %s needs exactly one body flag, got 0x%02x",
				ErrInvalidFlags, h.typ, uint8(h.flags))
		}
	case TypeRequest, TypeResponse, TypeError:
		if h.flags != 0 {
			return fmt.Errorf("%w: %s must not carry flags, got 0x%02x",
				ErrInvalidFlags, h.typ, uint8(h.flags))
		}
	default:
		if h.flags != 0 {
			return fmt.Errorf("%w: %s must not carry flags, got 0x%02x",
				ErrInvalidFlags, h.typ, uint8(h.flags))
		}
	}
	switch h.typ {
	case TypeBody:
		if h.payloadLen == 0 {
			return fmt.Errorf("%w: BODY payload is empty", ErrInvalidMetadata)
		}
	case TypeEnd, TypeCancel:
		if h.payloadLen != 0 {
			return fmt.Errorf("%w: %s must have an empty payload, got %d bytes",
				ErrInvalidMetadata, h.typ, h.payloadLen)
		}
	case TypeRequest, TypeResponse, TypeError:
		if h.payloadLen == 0 {
			return fmt.Errorf("%w: %s payload is empty", ErrInvalidMetadata, h.typ)
		}
		if h.payloadLen > MaxMetadataBytes {
			return fmt.Errorf("%w: %s payload %d bytes exceeds %d",
				ErrMetadataTooLarge, h.typ, h.payloadLen, MaxMetadataBytes)
		}
	}
	return nil
}

// readStreamID reads exactly idLen bytes and applies the stream ID alphabet.
func readStreamID(r io.Reader, idLen int) (StreamID, error) {
	buf := make([]byte, idLen)
	if err := readFull(r, "stream id", buf); err != nil {
		return "", err
	}
	id := StreamID(buf)
	if err := id.Validate(); err != nil {
		return "", err
	}
	return id, nil
}

// readPayload reads exactly n payload bytes. Allocation happens only after the
// header has been checked against MaxFramePayload.
func readPayload(r io.Reader, n int) ([]byte, error) {
	if n == 0 {
		return nil, nil
	}
	buf := make([]byte, n)
	if err := readFull(r, "payload", buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// readFull maps every short read to ErrTruncatedFrame, keeping the reader's
// own error text for diagnosis.
func readFull(r io.Reader, what string, buf []byte) error {
	if _, err := io.ReadFull(r, buf); err != nil {
		return fmt.Errorf("%w: %s: %v", ErrTruncatedFrame, what, err)
	}
	return nil
}

// writeAll drains p even when the writer returns a short count with no error.
// A zero-length write is a violation of io.Writer's contract, not progress.
func writeAll(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if err != nil {
			return err
		}
		if n <= 0 || n > len(p) {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}
