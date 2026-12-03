// Database server management plus the legacy read-only inventory. JSON in,
// JSON out; errors carry a stable code so the page can show the right state.
import { localizeApiMessage } from '../errors'

export interface DatabaseSource {
  id: string
  engine: string
  display_name: string
  database?: string
  sqlite_path?: string
  dsn_redacted?: string
  query_enabled: boolean
  read_only: boolean
  has_secret: boolean
  management_enabled: boolean
  has_admin_secret: boolean
  created_at: string
  updated_at: string
  last_ok_at?: string
  last_error_code?: string
  managed_at?: string
}

export interface DatabaseList {
  sources: DatabaseSource[]
  count: number
  sqlite_enabled: boolean
  allow_dirs?: string[]
}

export interface DatabaseServer {
  id: string
  node_id: string
  engine: string
  version?: string
  listen: string
  management_mode: 'managed' | 'adopted' | 'readonly'
  app_id?: string
  auth_mode: 'socket' | 'secret'
  capabilities: string[]
  state: string
  has_admin_secret: boolean
  created_at: string
  last_ok_at?: string
}

export interface DatabaseServerList {
  servers: DatabaseServer[]
  count: number
}

/** The panel records removed and the database assets deliberately retained. */
export interface UnregisterDatabaseServerResult {
  unregistered: string
  engine: string
  management_mode: string
  catalog_databases: number
  backup_records: number
  backup_files_retained: number
  site_bindings: number
  secret_removed: boolean
  warnings: string[]
}

export interface AdoptDatabaseServerInput {
  id: string
  engine: 'mysql' | 'postgres'
  dsn: string
  management_mode: 'adopted' | 'readonly'
  confirm: string
}

export interface ManagedDatabase {
  id: string
  server_id: string
  name: string
  charset?: string
  state: string
  size_bytes: number
  created_at: string
}

export interface ServerDatabaseList {
  server: DatabaseServer
  databases: ManagedDatabase[]
  stale?: boolean
  warning?: string
}

/** One retained logical dump of a server-first database. */
export interface ServerDatabaseBackup {
  server_id: string
  database_name: string
  backup_name: string
  job_id?: string
  size_bytes: number
  state: string
  error_code?: string
  created_at: string
  updated_at: string
}

export interface ServerDatabaseBackupList {
  server: DatabaseServer
  database: string
  backups: ServerDatabaseBackup[]
}

export interface ServerDatabaseBackupResult {
  job: { id: string; status: string }
  backup: ServerDatabaseBackup
}

export interface ServerUserList {
  server: DatabaseServer
  users: DatabaseUser[]
}

export interface NewServerUser {
  user: string
  host: string
  password: string
}

export interface ServerGrantInput {
  host: string
  database: string
  schema?: string
  table?: string
  privileges: string[]
  confirm?: string
}

export interface ServerGrantList {
  server: DatabaseServer
  user: DatabaseUser
  database?: string
  grants: DatabaseGrant[]
}

export interface DatabaseColumn {
  name: string
  type?: string
  not_null?: boolean
  pk?: boolean
}

export interface DatabaseIndex {
  name: string
  unique: boolean
  columns: string[]
}

export interface DatabaseTable {
  name: string
  kind: string
  columns: DatabaseColumn[]
  indexes?: DatabaseIndex[]
  rows_estimate: number
}

export interface DatabaseSchema {
  source: DatabaseSource
  tables: DatabaseTable[]
  truncated: boolean
}

export interface DatabaseResult {
  columns: string[]
  rows: Record<string, unknown>[]
  returned_rows: number
  returned_bytes: number
  truncated: boolean
  redacted_columns?: string[]
  duration_ms: number
}

export interface RegisterDatabaseInput {
  id: string
  engine: string
  display_name: string
  sqlite_path?: string
  dsn?: string
}

export interface DatabaseManagement {
  source: DatabaseSource
  admin_credential_required: boolean
  supported: boolean
}

export interface DatabaseBackup {
  name: string
  kind: string
  size: number
  created_at: string
}

export interface DatabaseBackups {
  source: DatabaseSource
  backups: DatabaseBackup[]
}

/** One soft-deleted registration; purge_at is deleted_at + 30 days. */
export interface DatabaseTrashEntry {
  id: string
  engine: string
  display_name: string
  deleted_at: string
  purge_at: string
}

export interface DatabaseTrash {
  items: DatabaseTrashEntry[]
}

/** One account of the managed server. PostgreSQL has no host and no plugin. */
export interface DatabaseUser {
  name: string
  host?: string
  plugin?: string
  locked?: boolean
  can_login?: boolean
  super?: boolean
  protected?: boolean
}

export interface DatabaseUsers {
  source: DatabaseSource
  users: DatabaseUser[]
}

/**
 * The account list spells the account `name`; the management contract calls the
 * same field `user`. Both are accepted so the page keeps working whichever one
 * the server sends, and everything below this line reads `name`.
 */
type UserWire = Omit<DatabaseUser, 'name'> & { name?: string; user?: string }

function toUser(wire: UserWire): DatabaseUser {
  const { user, ...rest } = wire
  return { ...rest, name: wire.name ?? user ?? '' }
}

export interface NewDatabaseUser {
  user: string
  host: string
  password: string
}

/**
 * The approval payload for a new account. The password travels with it because
 * a server may validate it before minting a nonce (a typo should not cost an
 * approval); a server that only reads user/host/confirm ignores the extra field.
 */
export interface NewDatabaseUserApproval extends NewDatabaseUser {
  confirm: string
}

/** The account a create or drop reports back: user@host, never the password. */
export interface DatabaseAccount {
  user: string
  host: string
}

export interface DatabaseGrant {
  scope: string
  object?: string
  privilege?: string
  raw?: string
}

export interface DatabaseGrants {
  user: DatabaseUser
  grants: DatabaseGrant[]
}

export interface DatabaseCatalogEntry {
  name: string
  size_bytes: number
  current: boolean
}

export interface DatabaseCatalog {
  source: DatabaseSource
  databases: DatabaseCatalogEntry[]
}


export class DatabaseError extends Error {
  readonly rawMessage: string

  constructor(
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
      const body = (await response.json()) as { error?: { code?: string; message?: string } }
      if (body.error?.code) code = body.error.code
      if (body.error?.message) message = body.error.message
    } catch {
      // A proxy answered with HTML; the status is all we have.
    }
    throw new DatabaseError(code, message)
  }
  return (await response.json()) as T
}

export async function listDatabases(): Promise<DatabaseList> {
  return read<DatabaseList>(await fetch('/api/database/databases'))
}

export async function listDatabaseServers(): Promise<DatabaseServerList> {
  return read<DatabaseServerList>(await fetch('/api/database/servers'))
}

export async function adoptDatabaseServer(
  input: AdoptDatabaseServerInput,
): Promise<DatabaseServer> {
  const body = await read<{ server: DatabaseServer }>(
    await fetch('/api/database/servers', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
  )
  return body.server
}

export async function getDatabaseServer(id: string): Promise<DatabaseServer> {
  const body = await read<{ server: DatabaseServer }>(
    await fetch(`/api/database/servers/${encodeURIComponent(id)}`),
  )
  return body.server
}

export async function unregisterDatabaseServer(
  id: string,
  confirm: string,
): Promise<UnregisterDatabaseServerResult> {
  const q = `?confirm=${encodeURIComponent(confirm)}`
  return read<UnregisterDatabaseServerResult>(
    await fetch(`/api/database/servers/${encodeURIComponent(id)}${q}`, { method: 'DELETE' }),
  )
}

export async function listServerDatabases(id: string): Promise<ServerDatabaseList> {
  return read<ServerDatabaseList>(
    await fetch(`/api/database/servers/${encodeURIComponent(id)}/databases`),
  )
}

export async function createServerDatabase(
  id: string,
  name: string,
  confirm: string,
): Promise<ManagedDatabase> {
  const body = await read<{ database: ManagedDatabase }>(
    await fetch(`/api/database/servers/${encodeURIComponent(id)}/databases`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name, confirm }),
    }),
  )
  return body.database
}

export async function deleteServerDatabase(
  id: string,
  name: string,
  confirm: string,
): Promise<void> {
  const q = `?confirm=${encodeURIComponent(confirm)}`
  await read<unknown>(
    await fetch(
      `/api/database/servers/${encodeURIComponent(id)}/databases/${encodeURIComponent(name)}${q}`,
      { method: 'DELETE' },
    ),
  )
}

export async function listServerDatabaseBackups(
  id: string,
  database: string,
): Promise<ServerDatabaseBackupList> {
  return read<ServerDatabaseBackupList>(
    await fetch(
      `/api/database/servers/${encodeURIComponent(id)}/databases/${encodeURIComponent(database)}/backups`,
    ),
  )
}

export async function createServerDatabaseBackup(
  id: string,
  database: string,
  name = '',
): Promise<ServerDatabaseBackupResult> {
  return read<ServerDatabaseBackupResult>(
    await fetch(
      `/api/database/servers/${encodeURIComponent(id)}/databases/${encodeURIComponent(database)}/backups`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(name ? { name } : {}),
      },
    ),
  )
}

export async function deleteServerDatabaseBackup(
  id: string,
  database: string,
  backup: string,
  confirm: string,
): Promise<void> {
  await read<unknown>(
    await fetch(
      `/api/database/servers/${encodeURIComponent(id)}/databases/${encodeURIComponent(database)}/backups/${encodeURIComponent(backup)}`,
      {
        method: 'DELETE',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ confirm }),
      },
    ),
  )
}

export async function restoreServerDatabaseBackup(
  id: string,
  database: string,
  backup: string,
  confirm: string,
): Promise<{ job: { id: string; status: string } }> {
  return read<{ job: { id: string; status: string } }>(
    await fetch(
      `/api/database/servers/${encodeURIComponent(id)}/databases/${encodeURIComponent(database)}/backups/${encodeURIComponent(backup)}/restore`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ confirm }),
      },
    ),
  )
}

/**
 * serverDatabaseBackupDownloadURL is a same-origin URL. A plain anchor click
 * carries the HttpOnly session cookie, and the browser streams the dump to
 * disk instead of buffering the whole file in JavaScript.
 */
export function serverDatabaseBackupDownloadURL(
  id: string,
  database: string,
  backup: string,
): string {
  return `/api/database/servers/${encodeURIComponent(id)}/databases/${encodeURIComponent(database)}/backups/${encodeURIComponent(backup)}/download`
}

export async function listServerUsers(id: string): Promise<ServerUserList> {
  const body = await read<{ server: DatabaseServer; users?: UserWire[] }>(
    await fetch(`/api/database/servers/${encodeURIComponent(id)}/users`),
  )
  return { server: body.server, users: (body.users ?? []).map(toUser) }
}

export async function createServerUser(
  id: string,
  input: NewServerUser,
): Promise<DatabaseUser> {
  const body = await read<{ user: DatabaseUser }>(
    await fetch(`/api/database/servers/${encodeURIComponent(id)}/users`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
  )
  return body.user
}

export async function deleteServerUser(
  id: string,
  user: string,
  host: string,
  confirm: string,
): Promise<DatabaseUser> {
  const q = `?host=${encodeURIComponent(host)}&confirm=${encodeURIComponent(confirm)}`
  const body = await read<{ user: DatabaseUser }>(
    await fetch(
      `/api/database/servers/${encodeURIComponent(id)}/users/${encodeURIComponent(user)}${q}`,
      { method: 'DELETE' },
    ),
  )
  return body.user
}

export async function listServerUserGrants(
  id: string,
  user: string,
  host: string,
  database = '',
): Promise<ServerGrantList> {
  const q = new URLSearchParams({ host })
  if (database) q.set('database', database)
  return read<ServerGrantList>(
    await fetch(
      `/api/database/servers/${encodeURIComponent(id)}/users/${encodeURIComponent(user)}/grants?${q}`,
    ),
  )
}

export async function grantServerUser(
  id: string,
  user: string,
  input: ServerGrantInput,
): Promise<void> {
  await read<unknown>(
    await fetch(
      `/api/database/servers/${encodeURIComponent(id)}/users/${encodeURIComponent(user)}/grants`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(input),
      },
    ),
  )
}

export async function revokeServerUser(
  id: string,
  user: string,
  input: ServerGrantInput,
): Promise<void> {
  await read<unknown>(
    await fetch(
      `/api/database/servers/${encodeURIComponent(id)}/users/${encodeURIComponent(user)}/grants`,
      {
        method: 'DELETE',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(input),
      },
    ),
  )
}

export async function setServerUserPassword(
  id: string,
  user: string,
  host: string,
  password: string,
  confirm: string,
): Promise<void> {
  await read<unknown>(
    await fetch(
      `/api/database/servers/${encodeURIComponent(id)}/users/${encodeURIComponent(user)}/password`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ host, password, confirm }),
      },
    ),
  )
}

export interface RemoteDSNParts {
  engine: string
  host: string
  port: string
  user: string
  password: string
  database: string
}

/**
 * composeRemoteDSN builds the URL form sent as `dsn`. Credentials and the
 * database name are percent-encoded: the URL is a transport shape, not the
 * password, and an unescaped @ or # would move the host boundary. The server
 * decodes exactly once (MySQL in parseRemoteDSN, Postgres in pgx).
 */
export function composeRemoteDSN(parts: RemoteDSNParts): string {
  const host = parts.host.trim()
  const database = parts.database.trim()
  if (!host || !database) return ''
  const postgres = parts.engine === 'postgres'
  const port = parts.port.trim() || (postgres ? '5432' : '3306')
  const scheme = postgres ? 'postgres' : 'mysql'
  const user = parts.user.trim()
  const credentials = user || parts.password
    ? `${encodeURIComponent(user)}:${encodeURIComponent(parts.password)}@`
    : ''
  // An IPv6 literal is the one host shape that needs brackets in a URL.
  const address = host.includes(':') && !host.startsWith('[') ? `[${host}]` : host
  return `${scheme}://${credentials}${address}:${port}/${encodeURIComponent(database)}`
}

/**
 * remoteDSNHost pulls the host out of a redacted dsn, or "" when the shape is
 * not a URL. MySQL comes from go-sql-driver (`user:***@tcp(host:port)/db`), so
 * it has no scheme and does not parse as a URL; PostgreSQL is a real URL.
 */
export function remoteDSNHost(dsn: string | undefined): string {
  const raw = (dsn ?? '').trim()
  if (!raw) return ''
  const tcp = /@tcp\((\[[^\]]+\]|[^:)]+)(?::\d+)?\)/.exec(raw)
  if (tcp) return tcp[1].replace(/^\[|\]$/g, '')
  try {
    return new URL(raw).hostname.replace(/^\[|\]$/g, '')
  } catch {
    return ''
  }
}

export async function registerDatabase(input: RegisterDatabaseInput): Promise<DatabaseSource> {
  const body = await read<{ source: DatabaseSource }>(
    await fetch('/api/database/databases', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
  )
  return body.source
}

export async function unregisterDatabase(id: string): Promise<void> {
  await read<unknown>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  )
}

export async function listDatabaseTrash(): Promise<DatabaseTrash> {
  return read<DatabaseTrash>(await fetch('/api/database/trash'))
}

export async function restoreDatabase(id: string): Promise<DatabaseSource> {
  const body = await read<{ source: DatabaseSource }>(
    await fetch(`/api/database/trash/${encodeURIComponent(id)}/restore`, { method: 'POST' }),
  )
  return body.source
}

export async function purgeDatabase(id: string, confirm: string): Promise<void> {
  const q = `?confirm=${encodeURIComponent(confirm)}`
  await read<unknown>(
    await fetch(`/api/database/trash/${encodeURIComponent(id)}${q}`, { method: 'DELETE' }),
  )
}

export async function databaseSchema(id: string): Promise<DatabaseSchema> {
  return read<DatabaseSchema>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/schema`),
  )
}

export async function previewTable(id: string, table: string, limit = 20): Promise<DatabaseResult> {
  return read<DatabaseResult>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/preview`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ table, limit }),
    }),
  )
}

export async function queryDatabase(id: string, sql: string): Promise<DatabaseResult> {
  return read<DatabaseResult>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/query`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ sql }),
    }),
  )
}

export async function setQueryEnabled(id: string, enabled: boolean): Promise<DatabaseSource> {
  const body = await read<{ source: DatabaseSource }>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/query-enabled`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ enabled }),
    }),
  )
  return body.source
}

export async function databaseManagement(id: string): Promise<DatabaseManagement> {
  return read<DatabaseManagement>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/management`),
  )
}

export async function enableDatabaseManagement(
  id: string,
  adminDsn: string,
  confirm: string,
): Promise<DatabaseSource> {
  const body = await read<{ source: DatabaseSource }>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/management/enable`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ admin_dsn: adminDsn, confirm }),
    }),
  )
  return body.source
}

/**
 * enableManagementAuto stores the credential of the engine installed on this
 * host: the server finds the socket / 127.0.0.1 account itself, so nothing is
 * typed. `confirm` still carries the id, because the same endpoint validates it
 * for the manual path and must keep accepting the field.
 */
export async function enableManagementAuto(
  id: string,
  confirm: string,
): Promise<DatabaseSource> {
  const body = await read<{ source: DatabaseSource }>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/management/enable`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ auto: true, confirm }),
    }),
  )
  return body.source
}

export async function disableDatabaseManagement(id: string): Promise<DatabaseSource> {
  const body = await read<{ source: DatabaseSource }>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/management/disable`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: '{}',
    }),
  )
  return body.source
}

export async function listDatabaseBackups(id: string): Promise<DatabaseBackups> {
  return read<DatabaseBackups>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/backups`),
  )
}

export async function createDatabaseBackup(id: string, kind = 'backup'): Promise<void> {
  await read<unknown>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/backups`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ kind }),
    }),
  )
}

export async function approveDatabaseRestore(
  id: string,
  name: string,
  confirm: string,
): Promise<string> {
  const body = await read<{ nonce: string }>(
    await fetch(
      `/api/database/databases/${encodeURIComponent(id)}/backups/${encodeURIComponent(name)}/approval`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ confirm }),
      },
    ),
  )
  return body.nonce
}

export async function restoreDatabaseBackup(id: string, name: string, approval: string): Promise<void> {
  await read<unknown>(
    await fetch(
      `/api/database/databases/${encodeURIComponent(id)}/backups/${encodeURIComponent(name)}/restore`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ approval }),
      },
    ),
  )
}

export async function deleteDatabaseBackup(id: string, name: string, confirm: string): Promise<void> {
  await read<unknown>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/backups/${encodeURIComponent(name)}`, {
      method: 'DELETE',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ confirm }),
    }),
  )
}

export async function approveDatabaseClone(
  id: string,
  name: string,
  target: string,
  confirm: string,
): Promise<string> {
  const body = await read<{ nonce: string }>(
    await fetch(
      `/api/database/databases/${encodeURIComponent(id)}/backups/${encodeURIComponent(name)}/clone/approval`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ target, confirm }),
      },
    ),
  )
  return body.nonce
}

export async function cloneDatabaseBackup(
  id: string,
  name: string,
  target: string,
  approval: string,
): Promise<void> {
  await read<unknown>(
    await fetch(
      `/api/database/databases/${encodeURIComponent(id)}/backups/${encodeURIComponent(name)}/clone`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ target, approval }),
      },
    ),
  )
}

export async function approveDatabaseImport(
  id: string,
  filename: string,
  confirm: string,
): Promise<string> {
  const body = await read<{ nonce: string }>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/import/approval`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ filename, confirm }),
    }),
  )
  return body.nonce
}

export async function importDatabaseFile(
  id: string,
  file: File,
  approval: string,
): Promise<void> {
  await read<unknown>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/import`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/sql',
        'X-SAOPanel-Filename': file.name,
        'X-SAOPanel-Approval': approval,
      },
      body: file,
    }),
  )
}

export async function listDatabaseUsers(id: string): Promise<DatabaseUsers> {
  const body = await read<{ source: DatabaseSource; users?: UserWire[] }>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/users`),
  )
  return { source: body.source, users: (body.users ?? []).map(toUser) }
}

/** Mint the nonce for creating an account; confirm is the account name. */
export async function approveDatabaseUserCreate(
  id: string,
  input: NewDatabaseUserApproval,
): Promise<string> {
  const body = await read<{ nonce: string }>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/users/approval`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
  )
  return body.nonce
}

export async function createDatabaseUser(
  id: string,
  input: NewDatabaseUser,
  approval: string,
): Promise<DatabaseAccount> {
  const body = await read<{ created: DatabaseAccount }>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/users`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ...input, approval }),
    }),
  )
  return body.created
}

/**
 * dropDatabaseUser is confirmed with the account name, which is already in the
 * path; the nonce is optional so a server that does not gate the delete needs
 * no approval at all.
 */
export async function dropDatabaseUser(
  id: string,
  user: string,
  host: string,
  confirm: string,
  approval = '',
): Promise<DatabaseAccount> {
  const nonce = approval ? `&approval=${encodeURIComponent(approval)}` : ''
  const q = `?host=${encodeURIComponent(host)}&confirm=${encodeURIComponent(confirm)}${nonce}`
  const body = await read<{ dropped: DatabaseAccount }>(
    await fetch(
      `/api/database/databases/${encodeURIComponent(id)}/users/${encodeURIComponent(user)}${q}`,
      { method: 'DELETE' },
    ),
  )
  return body.dropped
}

/** Mint the nonce for dropping an account, for servers that gate the delete. */
export async function approveDatabaseUserDrop(
  id: string,
  user: string,
  host: string,
  confirm: string,
): Promise<string> {
  const body = await read<{ nonce: string }>(
    await fetch(
      `/api/database/databases/${encodeURIComponent(id)}/users/${encodeURIComponent(user)}/drop/approval`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ host, confirm }),
      },
    ),
  )
  return body.nonce
}

export async function listDatabaseGrants(
  id: string,
  user: string,
  host = '',
): Promise<DatabaseGrants> {
  const q = host ? `?host=${encodeURIComponent(host)}` : ''
  return read<DatabaseGrants>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/users/${encodeURIComponent(user)}/grants${q}`),
  )
}

export async function approveDatabasePassword(
  id: string,
  user: string,
  host: string,
  confirm: string,
): Promise<string> {
  const body = await read<{ nonce: string }>(
    await fetch(
      `/api/database/databases/${encodeURIComponent(id)}/users/${encodeURIComponent(user)}/password/approval`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ host, confirm }),
      },
    ),
  )
  return body.nonce
}

export async function changeDatabasePassword(
  id: string,
  user: string,
  host: string,
  password: string,
  approval: string,
): Promise<void> {
  await read<unknown>(
    await fetch(
      `/api/database/databases/${encodeURIComponent(id)}/users/${encodeURIComponent(user)}/password`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ host, password, approval }),
      },
    ),
  )
}

export interface DatabaseGrantInput {
  user: string
  host: string
  scope: string
  privileges: string[]
  confirm: string
}

export async function approveDatabaseGrant(
  id: string,
  input: DatabaseGrantInput,
  revoke: boolean,
): Promise<string> {
  const suffix = revoke ? 'grants/revoke/approval' : 'grants/approval'
  const body = await read<{ nonce: string }>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/${suffix}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
  )
  return body.nonce
}

export async function applyDatabaseGrant(
  id: string,
  input: DatabaseGrantInput,
  approval: string,
  revoke: boolean,
): Promise<void> {
  const suffix = revoke ? 'grants/revoke' : 'grants'
  await read<unknown>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/${suffix}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ...input, approval }),
    }),
  )
}

export async function listDatabaseCatalog(id: string): Promise<DatabaseCatalog> {
  return read<DatabaseCatalog>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/catalog`),
  )
}

export async function approveCatalogCreate(
  id: string,
  name: string,
  confirm: string,
): Promise<string> {
  const body = await read<{ nonce: string }>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/catalog/approval`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name, confirm }),
    }),
  )
  return body.nonce
}

export async function createCatalog(
  id: string,
  name: string,
  approval: string,
): Promise<void> {
  await read<unknown>(
    await fetch(`/api/database/databases/${encodeURIComponent(id)}/catalog`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name, approval }),
    }),
  )
}

export async function approveCatalogDrop(
  id: string,
  name: string,
  confirm: string,
): Promise<string> {
  const body = await read<{ nonce: string }>(
    await fetch(
      `/api/database/databases/${encodeURIComponent(id)}/catalog/${encodeURIComponent(name)}/approval`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ confirm }),
      },
    ),
  )
  return body.nonce
}

export async function dropCatalog(
  id: string,
  name: string,
  approval: string,
): Promise<void> {
  await read<unknown>(
    await fetch(
      `/api/database/databases/${encodeURIComponent(id)}/catalog/${encodeURIComponent(name)}`,
      {
        method: 'DELETE',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ approval }),
      },
    ),
  )
}

/** What the structured form sends: fields, or a dsn when the operator typed one. */
export interface ProbeInput {
  engine: string
  host?: string
  port?: string
  user?: string
  password?: string
  database?: string
  dsn?: string
}

export interface ProbeResult {
  ok: boolean
  version?: string
  redacted?: string
  code?: string
  message?: string
}

// The server collapses "wrong password", "no such account" and "host not
// allowed" into one code on purpose: telling them apart would make the probe an
// account oracle for anyone with a panel login. These sentences name both
// causes and the next move without guessing which one it was.
const HINTS: Record<string, string> = {
  database_auth_failed:
    '认证被拒绝。核对用户名和密码，并确认该账号允许从本面板所在主机连接（MySQL 的 user@host、PostgreSQL 的 pg_hba.conf）；面板不区分「密码错」和「主机不允许」，以免泄露账号是否存在。',
  database_unreachable: '连不上。检查主机、端口和防火墙；面板必须能主动连接到该地址。',
  database_timeout: '超时。检查网络和数据库负载；连接与语句的超时都是 5 秒。',
  database_permission: '这个账号带写权限或管理权限。换一个只读账号：MySQL 用 SELECT/SHOW，PostgreSQL 用 CONNECT + USAGE + SELECT。',
  database_error: '数据库返回了未分类错误。先确认账号的主机白名单（MySQL 1130）和库名是否存在（1049），再看面板日志。',
}

/** databaseHint returns the next step for a stable error code, or "". */
export function databaseHint(code: string | undefined): string {
  return code ? HINTS[code] ?? '' : ''
}

/**
 * testConnection asks the server to open the connection without registering it.
 * A refused connection is a result, not an exception: the form shows it next to
 * the status dot.
 */
export async function testConnection(input: ProbeInput): Promise<ProbeResult> {
  const body = await read<{ result: ProbeResult }>(
    await fetch('/api/database/databases/probe', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
  )
  return body.result
}
