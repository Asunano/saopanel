package agentapi

// DomainRedis is the read-only Redis domain in Capabilities.Domains
// (agent-api §9.16). It lands with the P4a-6 endpoints, so the name lives here
// with the rest of the later domains instead of in the P1 list in types.go.
//
// P9-2 removed the writes (key delete, RDB backup) and with them the domain's
// approval mode: the payloads are now protocol.RedisStatus,
// protocol.RedisScanResult and protocol.RedisValue only. The agent already owns
// those wire shapes for the fixed redis.manage tool, and the HTTP layer reuses
// them instead of copying a second DTO that could drift.
const DomainRedis = "redis"
