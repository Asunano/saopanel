package agentapi

// DomainSystem is the host service and process domain in Capabilities.Domains
// (agent-api §9.8). It lands with the P4a-5 endpoints, so the name lives here
// with the rest of the later domains instead of in the P1 list in types.go.
//
// The payloads are protocol.SystemServicesResult, protocol.SystemService,
// protocol.SystemServiceResult, protocol.SystemProcessesResult and
// protocol.SystemProcessKillResult: the agent already owns those wire shapes
// for the fixed system.* tools, and the HTTP layer reuses them instead of
// copying a second DTO that could drift.
const DomainSystem = "system"
