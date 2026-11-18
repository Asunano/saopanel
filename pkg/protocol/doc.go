// Package protocol is the only contract shared by the control plane and the
// agent: handshake frames, heartbeat, tool execution requests and metric
// payloads.
//
// Neither side may import the other's packages — api ↔ agentcore communicate
// exclusively through these types (`make lint-arch` enforces it from M0-2).
// Frames land in M0-3.
package protocol

// Version is the wire protocol version. Bump on any breaking change to the
// frames in this package; the agent reports it during handshake so the panel
// can flag stale agents (01 §4.9).
const Version = 1
