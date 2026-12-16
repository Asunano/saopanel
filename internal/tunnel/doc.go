// Package tunnel defines the binary frame protocol shared by a panel and a
// node agent over the P8-2 multiplexed tunnel. It is transport-neutral: it
// reads and writes frames on an io.Reader/io.Writer and performs no file,
// network or WebSocket I/O of its own.
//
// # Wire format
//
// Every frame starts with this fixed 8-byte header, followed by the stream ID
// and then the payload:
//
//	offset  size  field
//	0       1     version (currently 1)
//	1       1     frame type (see TypeRequest .. TypeCancel)
//	2       1     flags (see FlagRequestBody, FlagResponseBody)
//	3       1     stream ID length in bytes (1..MaxStreamIDBytes)
//	4       4     payload length in bytes, big-endian (0..MaxFramePayload)
//	8       N     stream ID, ASCII
//	8+N     M     payload
//
// The payload is raw bytes for BODY and empty for END/CANCEL. REQUEST,
// RESPONSE and ERROR carry a UTF-8 JSON object (RequestMeta, ResponseMeta or
// ErrorMeta), so metadata stays self-describing without depending on
// internal/bff or internal/api types.
//
// # Frame lifecycle
//
// A panel opens a stream with REQUEST. Request bytes follow as one or more
// BODY frames with FlagRequestBody, then END with the same flag; END is
// required even when the request has no body. The agent answers with one
// RESPONSE, zero or more response BODY frames and a response END. Either side
// may send ERROR to finish a stream with a failure, and CANCEL to abandon it.
// ERROR and CANCEL are terminal. CANCEL is idempotent: receiving one for a
// stream that is already gone is not an error, because a cancel can race with
// a normal finish.
//
// REQUEST, RESPONSE and ERROR metadata carry BodyLen. Zero means "no body",
// -1 (UnknownBodyLen) means a streaming body whose length is not known up
// front. A known length is enforced by StreamTracker, not by the codec: the
// codec only sees one frame at a time and never buffers a whole stream.
//
// # Bounds
//
// One frame payload is at most MaxFramePayload (1 MiB), and a BODY chunk may be
// any non-zero size below that, so a multi-gigabyte backup is forwarded chunk
// by chunk. REQUEST/RESPONSE/ERROR metadata is at most MaxMetadataBytes.
// Stream IDs are at most MaxStreamIDBytes. Header name/value count and sizes
// have their own limits in meta.go. All limits are checked before a payload is
// allocated, so a hostile length prefix cannot force a large buffer.
//
// # Concurrency
//
// Encoder and Decoder own no state and put no lock around the underlying
// reader or writer: one Encoder has exactly one writer and one Decoder has
// exactly one reader at a time. A frame is written and read as one sequence;
// concurrent use of the same Encoder or Decoder corrupts the byte stream.
// StreamTracker is the exception: it is safe for concurrent use and may be
// fed by both directions of one connection.
//
// P8-2 only freezes this protocol and its codec. The WebSocket route, the
// panel-side transport, the agent proxy and cancellation plumbing are later
// slices; nothing here imports them.
package tunnel
