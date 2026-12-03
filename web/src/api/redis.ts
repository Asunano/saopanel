// Redis status, keyspace, key detail and backup endpoints. Every response is
// JSON except the RDB download; the download URL is used by an anchor so the
// browser streams the file through the HttpOnly session cookie.
import { localizeApiMessage } from '../errors'

export interface RedisConfig {
  maxmemory: string
  maxmemory_policy: string
  appendonly: string
  save: string
}

export interface RedisStatus {
  version: string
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
  config: RedisConfig
  slowlog_len: number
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

async function read<T>(response: Response): Promise<T> {
  if (!response.ok) {
    let code = `http_${response.status}`
    let message = response.statusText
    try {
      const body = (await response.json()) as {
        error?: { code?: string; message?: string }
      }
      if (body.error?.code) code = body.error.code
      if (body.error?.message) message = body.error.message
    } catch {
      // A proxy may answer with HTML; the HTTP status remains the useful part.
    }
    throw new RedisApiError(response.status, code, message)
  }
  return (await response.json()) as T
}

export async function getRedisStatus(): Promise<RedisStatus> {
  return read<RedisStatus>(await fetch('/api/redis/status', { credentials: 'same-origin' }))
}

export async function scanRedisKeys(match: string, cursor: string): Promise<RedisScanResult> {
  const query = new URLSearchParams()
  if (match) query.set('match', match)
  if (cursor) query.set('cursor', cursor)
  const suffix = query.toString() ? `?${query}` : ''
  return read<RedisScanResult>(
    await fetch(`/api/redis/keys${suffix}`, { credentials: 'same-origin' }),
  )
}

export async function getRedisKey(key: string): Promise<RedisValue> {
  return read<RedisValue>(
    await fetch(`/api/redis/key?key=${encodeURIComponent(key)}`, {
      credentials: 'same-origin',
    }),
  )
}

export async function deleteRedisKey(key: string, confirm: string): Promise<{ deleted: boolean }> {
  return read<{ deleted: boolean }>(
    await fetch('/api/redis/key', {
      method: 'DELETE',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ key, confirm }),
    }),
  )
}

export async function createRedisBackup(): Promise<RedisBackup> {
  const body = await read<{ backup: RedisBackup }>(
    await fetch('/api/redis/backups', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: '{}',
    }),
  )
  return body.backup
}

export async function listRedisBackups(): Promise<RedisBackupList> {
  return read<RedisBackupList>(
    await fetch('/api/redis/backups', { credentials: 'same-origin' }),
  )
}

export function redisBackupDownloadURL(name: string): string {
  return `/api/redis/backups/${encodeURIComponent(name)}`
}
