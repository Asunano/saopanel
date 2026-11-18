// Package agentcore is the agent side of the link: dial out to the control
// plane, authenticate with the node token, run the heartbeat, execute tool
// argv and collect host metrics by reading /proc (never forking).
//
// M0-1 only reserves the package; the handshake, 10s heartbeat and exponential
// backoff reconnect land in M0-3. The only contract shared with the panel is
// pkg/protocol — agentcore and api never import each other.
package agentcore
