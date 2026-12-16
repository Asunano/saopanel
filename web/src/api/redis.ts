// Redis status, keyspace, key detail and management endpoints. Redis is a
// node action module: every call is the agent's v1 surface, proxied by the BFF
// under /api/v1/redis, so the envelope is unwrapped here. Reads accept an
// optional remote connection id (`conn`); an empty value means the local
// Redis runtime. Writes send the frozen confirm phrases in the body and never
// carry secrets back: connection passwords are write-only.
import { localizeApiMessage } from '../errors'

const API = '/api/v1/redis'

/** RedisDB is one keyspace row from INFO's dbN section. */
export interface RedisDB {
  index: number
  keys: number
  expires: number
  avg_ttl?: number
}

export interface RedisStatus {
  version: string
  /** INFO tcp_port; 0 when Redis only listens on the unix socket. */
  port: number
  /** Local unix socket path reported by the agent. */
  socket: string
  uptime_seconds: number
  connected_clients: number
  used_memory: number
  used_memory_human: string
  maxmemory: number
  maxmemory_policy: string
  keyspace_hits: number
  keyspace_misses: number
  rdb_last_save_time: number
  aof_enabled: boolean
  dbsize: number
  dbs: RedisDB[]
}

export interface RedisScanResult {
  cursor: string
  keys: string[]
  count: number
  skipped?: number
}

export interface RedisFieldValue {
  field: string
  value: string
}

export interface RedisScoredMember {
  member: string
  score: string
}

export interface RedisStreamEntry {
  id: string
  fields: RedisFieldValue[]
}

export interface RedisStream {
  entries?: RedisStreamEntry[]
}

export interface RedisValue {
  key: string
  type: string
  ttl: number
  memory_usage: number
  length: number
  value?: string
  hash?: RedisFieldValue[]
  list?: string[]
  set?: string[]
  zset?: RedisScoredMember[]
  stream?: RedisStream
  truncated: boolean
}

export type RedisKeyType = 'string' | 'hash' | 'list' | 'set' | 'zset'

/** Body of POST/PUT /keys (the full replacement for an edit). */
export interface RedisKeyInput {
  key: string
  type: RedisKeyType
  ttl_seconds: number
  value?: string
  hash?: RedisFieldValue[]
  list?: string[]
  set?: string[]
  zset?: { member: string; score: number }[]
}

export interface RedisKeyWriteResult {
  key: string
  type: string
  ttl_seconds: number
}

export interface RedisDeleteResult {
  deleted: number
  missing: number
}

export interface RedisExpireResult {
  updated: number
  missing: number
}

export interface RedisFlushResult {
  flushed: boolean
  db: number
}

export interface RedisBackup {
  name: string
  size: number
  sha256?: string
  created_at: string
}

export interface RedisBackupList {
  backups: RedisBackup[]
  count: number
}

export interface RedisBackupCreateResult {
  backup: RedisBackup
}

export interface RedisBackupDeleteResult {
  deleted: boolean
}

export interface RedisConnection {
  id: string
  name: string
  host: string
  port: number
  has_password: boolean
}

export interface RedisConnectionList {
  connections: RedisConnection[]
}

export interface RedisConnectionInput {
  id: string
  name: string
  host: string
  port: number
  password?: string
}

export interface RedisConnectionResult {
  id: string
  name: string
  host: string
  port: number
  has_password: boolean
}

export interface RedisConnectionDeleteResult {
  deleted: boolean
}

interface V1Error {
  code?: string
  message?: string
}

interface V1Envelope<T> {
  ok?: boolean
  data?: T
  error?: V1Error | null
}

export class RedisApiError extends Error {
  readonly rawMessage: string

  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(localizeApiMessage(code, message))
    this.rawMessage = message
  }
}

// read keeps the old RedisApiError contract over the agent's v1 envelope: the
// HTTP status still names a transport/proxy failure, while a 200 that carries
// ok:false becomes the agent's code and message. A 204/empty body is accepted
// for the write routes whose result the UI does not need.
async function read<T>(response: Response): Promise<T> {
  if (!response.ok) {
    let code = `http_${response.status}`
    let message = response.statusText
    try {
      const body = (await response.json()) as V1Envelope<T>
      if (body.error?.code) code = body.error.code
      if (body.error?.message) message = body.error.message
    } catch {
      // A proxy may answer with HTML; the HTTP status remains the useful part.
    }
    throw new RedisApiError(response.status, code, message)
  }
  if (response.status === 204) return undefined as T
  const text = await response.text()
  if (!text.trim()) return undefined as T
  let body: V1Envelope<T>
  try {
    body = JSON.parse(text) as V1Envelope<T>
  } catch {
    throw new RedisApiError(response.status, 'invalid_response', 'Redis 响应不是有效的 JSON')
  }
  if (!body || body.ok !== true || body.data === undefined) {
    throw new RedisApiError(
      response.status,
      body?.error?.code ?? 'internal',
      body?.error?.message ?? 'Redis 请求失败',
    )
  }
  return body.data
}

function queryString(params: Record<string, string | number | undefined>): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === '') continue
    search.set(key, String(value))
  }
  const text = search.toString()
  return text ? `?${text}` : ''
}

async function send<T>(path: string, method: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {}
  const init: RequestInit = { method, credentials: 'same-origin', headers }
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json'
    init.body = JSON.stringify(body)
  }
  return read<T>(await fetch(`${API}${path}`, init))
}

export async function getRedisStatus(conn = ''): Promise<RedisStatus> {
  return read<RedisStatus>(
    await fetch(`${API}/status${queryString({ conn })}`, { credentials: 'same-origin' }),
  )
}

export async function scanRedisKeys(
  match: string,
  cursor: string,
  db = 0,
  conn = '',
): Promise<RedisScanResult> {
  const suffix = queryString({ db, match, cursor, conn })
  return read<RedisScanResult>(
    await fetch(`${API}/keys${suffix}`, { credentials: 'same-origin' }),
  )
}

export async function getRedisKey(key: string, db = 0, conn = ''): Promise<RedisValue> {
  const suffix = queryString({ db, conn })
  return read<RedisValue>(
    await fetch(`${API}/keys/${encodeURIComponent(key)}${suffix}`, {
      credentials: 'same-origin',
    }),
  )
}

export async function createRedisKey(
  input: RedisKeyInput,
  db = 0,
  conn = '',
): Promise<RedisKeyWriteResult> {
  return send<RedisKeyWriteResult>(`/keys${queryString({ db, conn })}`, 'POST', input)
}

export async function updateRedisKey(
  input: RedisKeyInput,
  db = 0,
  conn = '',
): Promise<RedisKeyWriteResult> {
  return send<RedisKeyWriteResult>(`/keys${queryString({ db, conn })}`, 'PUT', input)
}

export async function deleteRedisKeys(
  keys: string[],
  db = 0,
  conn = '',
): Promise<RedisDeleteResult> {
  return send<RedisDeleteResult>(`/keys/delete${queryString({ db, conn })}`, 'POST', {
    keys,
    confirm: 'DELETE',
  })
}

export async function expireRedisKeys(
  keys: string[],
  ttl_seconds: number,
  db = 0,
  conn = '',
): Promise<RedisExpireResult> {
  return send<RedisExpireResult>(`/keys/expire${queryString({ db, conn })}`, 'POST', {
    keys,
    ttl_seconds,
  })
}

export async function flushRedisDB(db = 0, conn = ''): Promise<RedisFlushResult> {
  return send<RedisFlushResult>(`/flush${queryString({ db, conn })}`, 'POST', {
    confirm: 'FLUSHDB',
  })
}

export async function listRedisBackups(conn = ''): Promise<RedisBackupList> {
  const suffix = queryString({ conn })
  return read<RedisBackupList>(
    await fetch(`${API}/backups${suffix}`, { credentials: 'same-origin' }),
  )
}

/** Create a consistent backup; the request intentionally has no client timeout. */
export async function createRedisBackup(conn = ''): Promise<RedisBackupCreateResult> {
  return send<RedisBackupCreateResult>(`/backups${queryString({ conn })}`, 'POST', {})
}

export async function deleteRedisBackup(
  name: string,
  conn = '',
): Promise<RedisBackupDeleteResult> {
  const suffix = queryString({ conn, confirm: name })
  return send<RedisBackupDeleteResult>(
    `/backups/${encodeURIComponent(name)}${suffix}`,
    'DELETE',
  )
}

export function redisBackupDownloadURL(name: string, conn = ''): string {
  return `${API}/backups/${encodeURIComponent(name)}/download${queryString({ conn })}`
}

export async function listRedisConnections(): Promise<RedisConnectionList> {
  return read<RedisConnectionList>(
    await fetch(`${API}/connections`, { credentials: 'same-origin' }),
  )
}

export async function createRedisConnection(
  input: RedisConnectionInput,
): Promise<RedisConnectionResult> {
  return send<RedisConnectionResult>('/connections', 'POST', input)
}

export async function deleteRedisConnection(
  id: string,
): Promise<RedisConnectionDeleteResult> {
  const suffix = queryString({ confirm: id })
  return send<RedisConnectionDeleteResult>(
    `/connections/${encodeURIComponent(id)}${suffix}`,
    'DELETE',
  )
}
