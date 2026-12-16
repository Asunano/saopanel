package agentapi

// DomainSecurity is the host security domain in Capabilities.Domains — the
// firewall manager and the SSH hardening manager (agent-api §9.11). It lands
// with the P4a-9 endpoints, so the name lives here with the rest of the later
// domains instead of in the P1 list in types.go.
//
// The payloads are protocol.FirewallRequest/FirewallResult and
// protocol.SSHHardenRequest/SSHHardenResult: the agent already owns those wire
// shapes for the fixed sec.firewall and sec.ssh.harden tools, and the HTTP layer
// reuses them instead of copying a second DTO that could drift.
const DomainSecurity = "security"
