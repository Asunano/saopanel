package agentapi

// DomainDocker is the container domain in Capabilities.Domains
// (agent-api §9.9). It lands with the P4a-7 endpoints, so the name lives here
// instead of in the P1 list in types.go.
//
// The payloads are protocol.DockerRuntimeStatus, protocol.DockerContainerList,
// protocol.DockerContainerDetail, protocol.DockerLogs, protocol.DockerStats,
// protocol.DockerContainerAction, protocol.DockerRenameResult and
// protocol.DockerRemoveResult: the agent already owns those wire shapes for the
// fixed docker.manage tool, and the HTTP layer reuses them instead of copying a
// second DTO that could drift.
const DomainDocker = "docker"
