// Database server management. JSON in, JSON out; errors carry a stable code so
// the page can show the right state.
//
// Every call here speaks the agent's v1 contract (/api/v1/database/...):
//   - the four read-only registry calls — listDatabaseServers,
//     getDatabaseServer, listServerDatabases and listServerDatabaseBackups;
//   - the six write calls — adoptDatabaseServer, unregisterDatabaseServer,
//     createServerDatabase, deleteServerDatabase, createServerDatabaseBackup
//     and deleteServerDatabaseBackup;
//   - the two byte routes — restore is
//     POST /api/v1/database/backups/{id}/restore (202 {job_id}) and download
//     is GET /api/v1/database/backups/{id}/download (streamed);
//   - accounts, grants and passwords — GET/POST/DELETE .../users,
//     GET/POST/DELETE .../grants and PUT .../password;
//   - the read-only catalogue read — GET .../databases/{id}/schema.
// Every v1 call answers an {ok,data,error} envelope; the single-row reads and
// writes carry an ETag, and the conditional deletes send it back as If-Match.
// callV1 below unwraps the envelope and keeps the response validator.
//
// The page's typed confirmations and server/database names stay client-side:
// v1 addresses rows by id, so the helpers below resolve a name through the
// catalogue before writing. The agent never exposes arbitrary SQL or a DSN.
import { localizeApiMessage } from '../errors'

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
  // The v1 row adds a display name, a concurrency version and the response
  // ETag; a partial row may omit them, so the page treats them as optional.
  name?: string
  resource_version?: number
  etag?: string
  updated_at?: string
}

export interface DatabaseServerList {
  servers: DatabaseServer[]
  count: number
}

/**
 * The adoption form. The v1 create body accepts the DSN once: the agent stores
 * it under state/secrets/databases and answers has_secret only. `confirm` is
 * the operator's own typed confirmation and stays client-side.
 */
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
  // v1 carries a free-form purpose, a concurrency version and an ETag. It has
  // no engine state and no size, so a mapped row keeps `state` empty and
  // `size_bytes` at 0 until an engine read provides them.
  purpose?: string
  resource_version?: number
  etag?: string
  updated_at?: string
}

export interface ServerDatabaseList {
  // A v1 child list does not echo the parent server; the page already holds
  // the selected row. Keep the field optional so the mapped list stays honest.
  server?: DatabaseServer
  databases: ManagedDatabase[]
  // v1 reads the node registry directly, so there is no cached-catalog
  // "stale" state and no warning text to show.
  stale?: boolean
  warning?: string
}

/** One retained logical dump of a server-first database. */
export interface ServerDatabaseBackup {
  server_id?: string
  database_name: string
  backup_name: string
  job_id?: string
  size_bytes: number
  state: string
  error_code?: string
  created_at: string
  updated_at: string
  // The v1 catalogue row is addressed by id and carries the archive path and
  // checksum. They are optional because the legacy list/create answers did not
  // return them.
  id?: string
  path?: string
  sha256?: string
  // M-4: an instance dump has a server id and an empty database name.
  scope?: 'database' | 'instance' | string
}

export interface ServerDatabaseBackupList {
  // Neither parent is echoed by the v1 child list; see ServerDatabaseList.
  server?: DatabaseServer
  database?: string
  backups: ServerDatabaseBackup[]
}

export interface ServerDatabaseBackupResult {
  // v1 queues the dump by inserting a catalogue row; it does not return the
  // panel job id, so that half stays optional.
  job?: { id: string; status: string }
  backup: ServerDatabaseBackup
}

export interface ServerUserList {
  // The v1 child list does not echo the parent server; the page already holds
  // the selected row. Keep the field optional so the mapped list stays honest.
  server?: DatabaseServer
  users: DatabaseUser[]
}

export interface NewServerUser {
  user: string
  host: string
  password: string
  // v1 grants the closed DML set on this schema when it is set; an empty
  // value creates a login without schema privileges.
  database?: string
}

export interface ServerGrantInput {
  host: string
  database: string
  schema?: string
  /** A table name makes the grant table-level; empty means the whole database. */
  table?: string
  privileges: string[]
  confirm?: string
}

export interface ServerGrantList {
  // The v1 child read does not echo the parent server; see ServerUserList.
  server?: DatabaseServer
  user: DatabaseUser
  database?: string
  grants: DatabaseGrant[]
}

export interface DatabaseUser {
  name: string
  host?: string
  plugin?: string
  locked?: boolean
  can_login?: boolean
  super?: boolean
  protected?: boolean
}

export interface DatabaseGrant {
  scope: string
  object?: string
  privilege?: string
  raw?: string
}

// --- the v1 registry wire shapes (pkg/agentapi/database.go) ----------------
//
// The agent names engines after the product; the page still names the protocol
// family (mysql/postgres). Everything else maps field-for-field, so the view
// models keep the shape they already render.

interface V1Error {
  code?: string
  message?: string
}

interface V1Envelope<T> {
  ok?: boolean
  data?: T
  error?: V1Error | null
}

interface V1DatabaseServer {
  id: string
  engine: string
  name: string
  listen: string
  management_mode: string
  version: string
  resource_version: number
  has_secret: boolean
  created_at: string
  updated_at: string
}

interface V1Database {
  id: string
  server_id: string
  name: string
  charset: string
  purpose: string
  resource_version: number
  etag: string
  // The repository stores these two, but the v1 database DTO does not publish
  // them yet; treat them as optional and fall back to the empty string.
  created_at?: string
  updated_at?: string
}

interface V1DatabaseBackup {
  id: string
  server_id?: string
  database_id: string
  name: string
  path: string
  size_bytes: number
  sha256: string
  state: string
  scope?: string
  created_at: string
}

interface V1List<T> {
  items: T[]
}

// The account row the agent answers: `user` is the legacy page's `name`, host
// is empty on PostgreSQL, and role is an engine hint ("superuser" / "login" /
// "role"), not a grant. A created row has the same shape.
interface V1DatabaseUser {
  user: string
  host?: string
  role?: string
}

// The grant/revoke request. `confirm` is read only by a revoke, where it must
// repeat "user@database"; a create password uses the user name instead.
interface V1GrantChange {
  user: string
  host?: string
  database: string
  /** Set only for a table-level grant; the agent builds "db"."table". */
  table?: string
  privileges: string[]
  confirm?: string
}

/**
 * DatabaseProgram is one app-store installed MariaDB/PostgreSQL, the database
 * page's primary card (P9-2 §3.1.1). It is not a registry row: the app ledger
 * owns install state and the registry supplies the management connection when
 * one is linked. server_id is therefore optional; an unlinked program can still
 * be started, stopped or uninstalled, but core management needs a server.
 */
export interface DatabaseProgram {
  id: string
  name: string
  engine: 'mariadb' | 'postgresql' | string
  version: string
  state: string
  unit: string
  message: string
  ports: number[]
  listen: string
  socket: string
  data_dir: string
  data_size_bytes: number
  uptime_seconds: number
  backup_count: number
  server_id?: string
  /** ready: a stored admin DSN exists; required: linked but no usable DSN. */
  admin_connection?: 'ready' | 'required' | ''
  updated_at: string
}

export interface DatabaseProgramList {
  items: DatabaseProgram[]
}

/** The panel-owned reveal response; the only payload that carries a password. */
export interface DatabasePasswordReveal {
  password: string
  source: string
  updated_at: string
}

export interface DatabaseRootPasswordResult {
  account: string
  host: string
  dsn_updated: boolean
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

async function errorFromResponse(response: Response): Promise<DatabaseError> {
  let code = `http_${response.status}`
  let message = response.statusText
  try {
    const body = (await response.json()) as { error?: { code?: string; message?: string } }
    if (body.error?.code) code = body.error.code
    if (body.error?.message) message = body.error.message
  } catch {
    // A proxy answered with HTML; the status is all we have.
  }
  return new DatabaseError(code, message)
}

async function read<T>(response: Response): Promise<T> {
  if (!response.ok) throw await errorFromResponse(response)
  return (await response.json()) as T
}

// callV1 unwraps the agent's {ok,data,error} envelope. A 200 that still
// carries ok:false takes the same error path as a 4xx; a 204 (the two deletes)
// has no body, and the ETag header is returned so a conditional write can
// reuse this read's validator.
async function callV1<T>(
  path: string,
  init: RequestInit = {},
): Promise<{ data: T; etag: string }> {
  const response = await fetch(path, { credentials: 'same-origin', ...init })
  if (!response.ok) throw await errorFromResponse(response)
  const etag = response.headers.get('ETag') ?? ''
  if (response.status === 204) return { data: undefined as unknown as T, etag }
  let body: V1Envelope<T> | null = null
  try {
    body = (await response.json()) as V1Envelope<T>
  } catch {
    body = null
  }
  if (!body || body.ok !== true || body.data === undefined) {
    throw new DatabaseError(
      body?.error?.code ?? 'internal',
      body?.error?.message ?? '响应缺少 v1 envelope',
    )
  }
  return { data: body.data, etag }
}

// callV1Write is callV1 with a method and the JSON body a v1 write expects.
// A DELETE passes no body; its confirm travels in the query, where the BFF's
// approval hash still covers the whole request target.
async function callV1Write<T>(
  path: string,
  method: string,
  body?: unknown,
  headers: Record<string, string> = {},
): Promise<{ data: T; etag: string }> {
  const init: RequestInit = { method, headers: { ...headers } }
  if (body !== undefined) {
    init.headers = { ...headers, 'Content-Type': 'application/json' }
    init.body = JSON.stringify(body)
  }
  return callV1<T>(path, init)
}

/**
 * legacyEngine maps a v1 engine name onto the protocol family the page uses:
 * the agent stores `mariadb` and `postgresql`, while the panel has always
 * spoken `mysql` and `postgres`.
 */
function legacyEngine(engine: string): string {
  if (engine === 'mariadb') return 'mysql'
  if (engine === 'postgresql') return 'postgres'
  return engine
}

/**
 * v1Engine is the inverse mapping for a write: the page's protocol-family name
 * becomes the product name the agent's registry validates (mysql -> mariadb,
 * postgres -> postgresql).
 */
function v1Engine(engine: string): string {
  if (engine === 'mysql') return 'mariadb'
  if (engine === 'postgres') return 'postgresql'
  return engine
}

/** The fields a row read from v1 already carries a precondition in. */
type ServerValidator = Pick<DatabaseServer, 'id'> &
  Partial<Pick<DatabaseServer, 'etag' | 'resource_version'>>

/**
 * serverETag builds the strong server validator `"db:<id>:<resource_version>"`
 * from a row that has only the counter. A row read through v1 carries the ETag
 * header itself and keeps it verbatim.
 */
function serverETag(server: ServerValidator): string {
  const etag = (server.etag ?? '').trim()
  if (etag) return etag
  const version = server.resource_version ?? 0
  return version > 0 ? `"db:${server.id}:${version}"` : ''
}

/**
 * serverPrecondition is the If-Match of a server write. The selected row's
 * validator is used when the caller has it; otherwise the row is read once
 * before the write instead of guessing a version.
 */
async function serverPrecondition(id: string, server?: ServerValidator): Promise<string> {
  const known = server && server.id === id ? serverETag(server) : ''
  if (known) return known
  const etag = serverETag(await getDatabaseServer(id))
  if (!etag) {
    throw new DatabaseError('precondition_required', `服务器 ${id} 没有可用的 ETag，无法安全写入`)
  }
  return etag
}

function mapDatabaseServer(server: V1DatabaseServer, etag = ''): DatabaseServer {
  return {
    id: server.id,
    // The row belongs to the node that answered; this read does not expose the
    // node id, so the legacy field stays empty instead of guessing "local".
    node_id: '',
    engine: legacyEngine(server.engine),
    version: server.version || undefined,
    listen: server.listen,
    management_mode: server.management_mode as DatabaseServer['management_mode'],
    // v1 publishes has_secret, not the panel's auth_mode. A server without a
    // stored secret is reached through its local socket account; a server with
    // one uses the secret. app_id, capabilities, state and last_ok_at describe
    // the panel's own probe loop and are left empty rather than invented.
    auth_mode: server.has_secret ? 'secret' : 'socket',
    capabilities: [],
    state: '',
    has_admin_secret: server.has_secret,
    created_at: server.created_at,
    name: server.name,
    resource_version: server.resource_version,
    etag: etag || undefined,
    updated_at: server.updated_at,
  }
}

function mapServerDatabase(row: V1Database): ManagedDatabase {
  return {
    id: row.id,
    server_id: row.server_id,
    name: row.name,
    charset: row.charset || undefined,
    // A v1 row is the registry entry: it has no engine state and no size, so
    // the page renders these two columns as unknown.
    state: '',
    size_bytes: 0,
    created_at: row.created_at ?? '',
    purpose: row.purpose || undefined,
    resource_version: row.resource_version,
    etag: row.etag || undefined,
    updated_at: row.updated_at,
  }
}

/**
 * mapServerDatabaseBackup keeps the legacy row shape for the page (it labels the
 * row by `backup_name`) and adds the v1 id that restore and download address.
 * The parent ids were part of the request, not the v1 row, and stay empty.
 */
function mapServerDatabaseBackup(row: V1DatabaseBackup): ServerDatabaseBackup {
  return {
    id: row.id,
    server_id: row.server_id || undefined,
    database_name: '',
    backup_name: row.name,
    size_bytes: row.size_bytes,
    state: row.state,
    created_at: row.created_at,
    // The catalogue row has one timestamp; the legacy row had two.
    updated_at: row.created_at,
    path: row.path || undefined,
    sha256: row.sha256 || undefined,
    scope: row.scope || undefined,
  }
}

/**
 * findServerDatabase resolves the v1 id of a schema from the legacy name the
 * page carries. v1 writes address the row by id; a name that is not in the
 * server's catalogue is reported as a stable, explicit error rather than
 * sending a name-shaped path the agent would 404.
 */
async function findServerDatabase(serverId: string, name: string): Promise<ManagedDatabase> {
  const { data } = await callV1<V1List<V1Database>>(
    `/api/v1/database/servers/${encodeURIComponent(serverId)}/databases`,
  )
  const row = (data.items ?? []).find((item) => item.name === name)
  if (!row) {
    throw new DatabaseError(
      'database_not_found',
      `服务器 ${serverId} 的目录里没有名为 ${name} 的数据库`,
    )
  }
  return mapServerDatabase(row)
}

/** The same name -> id resolution for one schema's backup catalogue. */
async function findServerDatabaseBackup(
  databaseId: string,
  name: string,
): Promise<V1DatabaseBackup> {
  const { data } = await callV1<V1List<V1DatabaseBackup>>(
    `/api/v1/database/databases/${encodeURIComponent(databaseId)}/backups`,
  )
  const row = (data.items ?? []).find((item) => item.name === name)
  if (!row) {
    throw new DatabaseError(
      'database_backup_not_found',
      `数据库 ${databaseId} 的备份目录里没有名为 ${name} 的备份`,
    )
  }
  return row
}

export async function listDatabaseServers(): Promise<DatabaseServerList> {
  const { data } = await callV1<V1List<V1DatabaseServer>>('/api/v1/database/servers')
  const servers = (data.items ?? []).map((server) => mapDatabaseServer(server))
  return { servers, count: servers.length }
}

// The six registry writes below are v1. Adopting registers the server row and
// sends the DSN once; the agent stores it and never echoes it back.
export async function adoptDatabaseServer(
  input: AdoptDatabaseServerInput,
): Promise<DatabaseServer> {
  const { data, etag } = await callV1Write<V1DatabaseServer>(
    '/api/v1/database/servers',
    'POST',
    {
      id: input.id,
      engine: v1Engine(input.engine),
      // v1 requires a display name and the adoption form has no separate one.
      name: input.id,
      listen: '',
      management_mode: input.management_mode,
      version: '',
      dsn: input.dsn,
    },
  )
  return mapDatabaseServer(data, etag)
}

export async function getDatabaseServer(id: string): Promise<DatabaseServer> {
  const { data, etag } = await callV1<V1DatabaseServer>(
    `/api/v1/database/servers/${encodeURIComponent(id)}`,
  )
  return mapDatabaseServer(data, etag)
}

// unregisterDatabaseServer is the versioned v1 delete: If-Match is mandatory
// and the route's confirm must repeat the server id. v1 answers 204 without the
// legacy "what was retained" summary, so the caller only learns it succeeded.
export async function unregisterDatabaseServer(
  id: string,
  confirm: string,
  server?: ServerValidator,
): Promise<void> {
  const etag = await serverPrecondition(id, server)
  const query = new URLSearchParams({ confirm })
  await callV1<unknown>(
    `/api/v1/database/servers/${encodeURIComponent(id)}?${query.toString()}`,
    { method: 'DELETE', headers: { 'If-Match': etag } },
  )
}

export async function listServerDatabases(id: string): Promise<ServerDatabaseList> {
  const { data } = await callV1<V1List<V1Database>>(
    `/api/v1/database/servers/${encodeURIComponent(id)}/databases`,
  )
  return { databases: (data.items ?? []).map(mapServerDatabase) }
}

// createServerDatabase keeps the legacy two-name form for its caller; v1
// needs only the schema name and answers 201 with the new row. The typed
// confirmation is a client-side check, not a wire field on a create.
export async function createServerDatabase(
  id: string,
  name: string,
  confirm: string,
): Promise<ManagedDatabase> {
  void confirm
  const { data } = await callV1Write<V1Database>(
    `/api/v1/database/servers/${encodeURIComponent(id)}/databases`,
    'POST',
    { name },
  )
  return mapServerDatabase(data)
}

// deleteServerDatabase resolves the schema id from the legacy name, then sends
// the parent server's If-Match (a schema's own ETag is display-only). v1's
// confirm is the schema id, not the typed name.
export async function deleteServerDatabase(
  id: string,
  name: string,
  confirm: string,
  server?: ServerValidator,
  database?: Pick<ManagedDatabase, 'id' | 'name'>,
): Promise<void> {
  void confirm
  const row = database && database.name === name ? database : await findServerDatabase(id, name)
  const databaseId = row.id ?? ''
  if (!databaseId) {
    throw new DatabaseError('database_not_found', `数据库 ${name} 没有 v1 id，无法删除`)
  }
  const etag = await serverPrecondition(id, server)
  const query = new URLSearchParams({ confirm: databaseId })
  await callV1<unknown>(
    `/api/v1/database/databases/${encodeURIComponent(databaseId)}?${query.toString()}`,
    { method: 'DELETE', headers: { 'If-Match': etag } },
  )
}

/**
 * listServerDatabaseBackups reads the v1 catalogue of one schema. v1 addresses
 * the schema by id, not by the name the legacy read used, so the caller passes
 * the ManagedDatabase id.
 */
export async function listServerDatabaseBackups(
  databaseId: string,
): Promise<ServerDatabaseBackupList> {
  const { data } = await callV1<V1List<V1DatabaseBackup>>(
    `/api/v1/database/databases/${encodeURIComponent(databaseId)}/backups`,
  )
  return { backups: (data.items ?? []).map(mapServerDatabaseBackup) }
}

// Backup create/delete are v1; restore and download below are too. All four
// address the catalogue row by its v1 id, so the legacy names the page carries
// are resolved here rather than sent as a path shape the agent does not serve.
export async function createServerDatabaseBackup(
  id: string,
  database: string,
  name = '',
  databaseRow?: Pick<ManagedDatabase, 'id' | 'name'>,
): Promise<ServerDatabaseBackupResult> {
  const row =
    databaseRow && databaseRow.name === database
      ? databaseRow
      : await findServerDatabase(id, database)
  const databaseId = row.id ?? ''
  if (!databaseId) {
    throw new DatabaseError('database_not_found', `数据库 ${database} 没有 v1 id，无法创建备份`)
  }
  const { data } = await callV1Write<V1DatabaseBackup>(
    `/api/v1/database/databases/${encodeURIComponent(databaseId)}/backups`,
    'POST',
    name ? { name } : {},
  )
  return { backup: mapServerDatabaseBackup(data) }
}

// deleteServerDatabaseBackup resolves both names to v1 ids; the backup's own
// id is the route target and its confirm. v1 needs no If-Match here: a backup
// row has no resource_version.
export async function deleteServerDatabaseBackup(
  id: string,
  database: string,
  backup: string,
  confirm: string,
  databaseRow?: Pick<ManagedDatabase, 'id' | 'name'>,
  backupRow?: Pick<ServerDatabaseBackup, 'id' | 'backup_name'>,
): Promise<void> {
  void confirm
  const row =
    databaseRow && databaseRow.name === database
      ? databaseRow
      : await findServerDatabase(id, database)
  const databaseId = row.id ?? ''
  if (!databaseId) {
    throw new DatabaseError('database_not_found', `数据库 ${database} 没有 v1 id，无法删除备份`)
  }
  const backupId =
    backupRow && backupRow.backup_name === backup
      ? backupRow.id
      : (await findServerDatabaseBackup(databaseId, backup)).id
  if (!backupId) {
    throw new DatabaseError('database_backup_not_found', `备份 ${backup} 没有 v1 id，无法删除`)
  }
  const query = new URLSearchParams({ confirm: backupId })
  await callV1<unknown>(
    `/api/v1/database/backups/${encodeURIComponent(backupId)}?${query.toString()}`,
    { method: 'DELETE' },
  )
}

/**
 * restoreServerDatabaseBackup queues the v1 restore. The old arguments stay
 * because that is the shape every caller has, but the route addresses the
 * catalogue row by id: the schema and the archive are resolved through the
 * catalogue when the caller does not already hold the rows. v1 answers 202 with
 * only {job_id}, so the panel's legacy `job` field reports it as queued.
 */
export async function restoreServerDatabaseBackup(
  id: string,
  database: string,
  backup: string,
  confirm: string,
  databaseRow?: Pick<ManagedDatabase, 'id' | 'name'>,
  backupRow?: Pick<ServerDatabaseBackup, 'id' | 'backup_name'>,
): Promise<{ job: { id: string; status: string } }> {
  // The typed confirmation is the client-side guard the page renders; v1's
  // confirm repeats the backup id, which is what the approval hash binds.
  void confirm
  const databaseId =
    databaseRow && databaseRow.name === database
      ? databaseRow.id
      : (await findServerDatabase(id, database)).id
  if (!databaseId) {
    throw new DatabaseError('database_not_found', `数据库 ${database} 没有 v1 id，无法恢复备份`)
  }
  const backupId =
    backupRow && backupRow.backup_name === backup
      ? backupRow.id
      : (await findServerDatabaseBackup(databaseId, backup)).id
  if (!backupId) {
    throw new DatabaseError('database_backup_not_found', `备份 ${backup} 没有 v1 id，无法恢复`)
  }
  const { data } = await callV1Write<{ job_id: string }>(
    `/api/v1/database/backups/${encodeURIComponent(backupId)}/restore`,
    'POST',
    { confirm: backupId },
  )
  if (!data?.job_id) {
    throw new DatabaseError('internal', 'v1 恢复响应缺少 job_id')
  }
  return { job: { id: data.job_id, status: 'queued' } }
}

/**
 * serverDatabaseBackupDownloadURL is the same-origin v1 download URL: the
 * archive is addressed by its catalogue id and the agent streams it, so a plain
 * anchor carries the HttpOnly session cookie and the browser writes the dump to
 * disk instead of buffering it in JavaScript.
 */
export function serverDatabaseBackupDownloadURL(backupId: string): string {
  return `/api/v1/database/backups/${encodeURIComponent(backupId)}/download`
}

// Accounts, grants and passwords are v1. The registry itself has no user rows
// (accounts are engine objects); the agent opens the server's stored admin
// session and the BFF proxies the call. v1 publishes no plugin/lock/protected
// flags, so those legacy fields stay undefined rather than invented.
function mapDatabaseUser(row: V1DatabaseUser): DatabaseUser {
  const role = (row.role ?? '').toLowerCase()
  return {
    name: row.user,
    host: row.host || undefined,
    super: role === 'superuser',
    // PostgreSQL reports "role" for an account that cannot log in; "login"
    // and "superuser" can. MariaDB leaves the hint empty, so the page keeps
    // reporting the account as normal instead of guessing.
    can_login: role === 'role' ? false : role ? true : undefined,
  }
}

// grantChange is the v1 request body. A grant is database-wide when table is
// absent and one table of that database when it is present; neither carries a
// parsed permission model or a row selector.
function grantChange(user: string, input: ServerGrantInput): V1GrantChange {
  const body: V1GrantChange = {
    user,
    host: input.host,
    database: input.database,
    privileges: input.privileges,
  }
  const table = (input.table ?? '').trim()
  if (table) body.table = table
  return body
}

// The v1 list takes an optional database, but both engines list accounts
// server-wide; the page calls it without one and the query stays absent.
export async function listServerUsers(
  id: string,
  database = '',
): Promise<ServerUserList> {
  const query = new URLSearchParams()
  if (database) query.set('database', database)
  const suffix = query.toString() ? `?${query.toString()}` : ''
  const { data } = await callV1<V1List<V1DatabaseUser>>(
    `/api/v1/database/servers/${encodeURIComponent(id)}/users${suffix}`,
  )
  return { users: (data.items ?? []).map(mapDatabaseUser) }
}

export async function createServerUser(
  id: string,
  input: NewServerUser,
): Promise<DatabaseUser> {
  const body: Record<string, string> = {
    user: input.user,
    host: input.host,
    password: input.password,
  }
  if (input.database) body.database = input.database
  const { data } = await callV1Write<V1DatabaseUser>(
    `/api/v1/database/servers/${encodeURIComponent(id)}/users`,
    'POST',
    body,
  )
  return mapDatabaseUser(data)
}

// deleteServerUser is a v1 204: the account is gone and there is no row to
// report back. confirm repeats the user name and host addresses the account.
export async function deleteServerUser(
  id: string,
  user: string,
  host: string,
  confirm: string,
): Promise<void> {
  const query = new URLSearchParams({ host, confirm })
  await callV1<unknown>(
    `/api/v1/database/servers/${encodeURIComponent(id)}/users/${encodeURIComponent(user)}?${query.toString()}`,
    { method: 'DELETE' },
  )
}

// The v1 grant list is the engine's own text (SHOW GRANTS / role attributes),
// not a parsed permission model; it maps onto the page's `raw` field only.
export async function listServerUserGrants(
  id: string,
  user: string,
  host: string,
  database = '',
): Promise<ServerGrantList> {
  const query = new URLSearchParams()
  if (host) query.set('host', host)
  if (database) query.set('database', database)
  const suffix = query.toString() ? `?${query.toString()}` : ''
  const { data } = await callV1<V1List<string>>(
    `/api/v1/database/servers/${encodeURIComponent(id)}/users/${encodeURIComponent(user)}/grants${suffix}`,
  )
  return {
    user: { name: user, host: host || undefined },
    // A v1 item is raw engine text with no parsed scope/object/privilege; the
    // page's describe() renders `raw` when it is present.
    grants: (data.items ?? []).map((raw) => ({ scope: '', raw })),
  }
}

export async function grantServerUser(
  id: string,
  user: string,
  input: ServerGrantInput,
): Promise<void> {
  await callV1Write<unknown>(
    `/api/v1/database/servers/${encodeURIComponent(id)}/users/${encodeURIComponent(user)}/grants`,
    'POST',
    grantChange(user, input),
  )
}

// A v1 revoke repeats "user@database" as confirm, not the bare account name
// the page asks the operator to type; the typed value is the client-side gate
// and stays here.
export async function revokeServerUser(
  id: string,
  user: string,
  input: ServerGrantInput,
): Promise<void> {
  const typed = (input.confirm ?? '').trim()
  const confirm = typed.includes('@') ? typed : `${user}@${input.database}`
  await callV1Write<unknown>(
    `/api/v1/database/servers/${encodeURIComponent(id)}/users/${encodeURIComponent(user)}/grants`,
    'DELETE',
    { ...grantChange(user, input), confirm },
  )
}

// setServerUserPassword is the one v1 PUT of this surface; 204 means the new
// password is live and is never echoed back.
export async function setServerUserPassword(
  id: string,
  user: string,
  host: string,
  password: string,
  confirm: string,
): Promise<void> {
  await callV1Write<unknown>(
    `/api/v1/database/servers/${encodeURIComponent(id)}/users/${encodeURIComponent(user)}/password`,
    'PUT',
    { host, password, confirm },
  )
}

// --- P9-2: programs, reveals and the root reset ---------------------------
//
// Programs are the app-store installs of MariaDB/PostgreSQL, read from the
// agent's join of its ledger and registry. The page renders them before any
// registry instance picker; a program with a server_id opens the same core
// management panels a registered server does.
export async function listDatabasePrograms(): Promise<DatabaseProgramList> {
  const { data } = await callV1<DatabaseProgramList>('/api/v1/database/programs')
  return { items: data.items ?? [] }
}

export async function getDatabaseProgram(id: string): Promise<DatabaseProgram> {
  const { data } = await callV1<DatabaseProgram>(
    `/api/v1/database/programs/${encodeURIComponent(id)}`,
  )
  return data
}

/**
 * DatabaseProgramAdminConnection is the request of
 * POST /api/v1/database/programs/{id}/admin-connection. Supply either a
 * complete `dsn` or `user`/`password` with `socket` (a unix socket path) or
 * `host`/`port`. `confirm` must repeat the program id: the action replaces the
 * credential the server's management session depends on, so it is destructive.
 */
export interface DatabaseProgramAdminConnection {
  dsn?: string
  user?: string
  password?: string
  socket?: string
  host?: string
  port?: number
  confirm: string
}

export interface DatabaseProgramAdminResult {
  id: string
  server_id: string
  admin_connection: string
  listen: string
}

/**
 * initializeDatabaseProgramAdminConnection verifies the supplied credential by
 * logging in, stores it as the agent's 0600 admin DSN and links the program's
 * registry row. The panel never sees the stored value afterwards: the response
 * is the link state only.
 */
export async function initializeDatabaseProgramAdminConnection(
  id: string,
  payload: DatabaseProgramAdminConnection,
): Promise<DatabaseProgramAdminResult> {
  const { data } = await callV1Write<DatabaseProgramAdminResult>(
    `/api/v1/database/programs/${encodeURIComponent(id)}/admin-connection`,
    'POST',
    payload,
  )
  return data
}

/**
 * revealDatabasePassword is the panel-owned read, not a v1 agent call: the
 * password was stored by the panel (AES-GCM) after it created or changed it.
 * The response is raw JSON, so it does not go through callV1's envelope.
 * Repeating the call is allowed by design; the panel requires no second auth.
 */
export async function revealDatabasePassword(
  serverId: string,
  user: string,
  host = '',
): Promise<DatabasePasswordReveal> {
  const query = host ? `?host=${encodeURIComponent(host)}` : ''
  const response = await fetch(
    `/api/v1/database/passwords/${encodeURIComponent(serverId)}/${encodeURIComponent(user)}${query}`,
    { credentials: 'same-origin' },
  )
  return read<DatabasePasswordReveal>(response)
}

/**
 * resetServerRootPassword changes the engine's superuser. The confirm is the
 * account name the engine owns (root/postgres), and the agent answers whether
 * it also rewrote the stored admin DSN.
 */
export async function resetServerRootPassword(
  id: string,
  account: string,
  password: string,
): Promise<DatabaseRootPasswordResult> {
  const { data } = await callV1Write<DatabaseRootPasswordResult>(
    `/api/v1/database/servers/${encodeURIComponent(id)}/root-password`,
    'POST',
    { password, confirm: account },
  )
  return data
}

// --- P9-2 M-4: export, instance export and uploaded import -----------------
//
// Export queues the same dump the backups collection does and answers the
// catalogue id plus the agent download address. An instance export covers every
// schema (mysqldump --all-databases / pg_dumpall). Import is a two-step flow:
// the browser uploads the SQL file into the agent's import directory through the
// normal streaming file transport, then this surface queues the destructive
// apply with the database id as confirm.

export interface DatabaseExportResult {
  job_id: string
  backup_id: string
  download_path: string
}

export interface DatabaseImportResult {
  job_id: string
}

export interface DatabaseJob {
  id: string
  status: string
  progress: number
  message?: string
  exit_code?: number
}

interface V1Job {
  id: string
  status: string
  progress: number
  message?: string
  exit_code?: number
}

/** exportServerDatabase queues one schema's SQL export and returns its ids. */
export async function exportServerDatabase(
  databaseId: string,
  name = '',
): Promise<DatabaseExportResult> {
  const { data } = await callV1Write<DatabaseExportResult>(
    `/api/v1/database/databases/${encodeURIComponent(databaseId)}/export`,
    'POST',
    name ? { name } : {},
  )
  return data
}

/** exportServerInstance queues a whole MariaDB/PostgreSQL instance dump. */
export async function exportServerInstance(
  serverId: string,
  name = '',
): Promise<DatabaseExportResult> {
  const { data } = await callV1Write<DatabaseExportResult>(
    `/api/v1/database/servers/${encodeURIComponent(serverId)}/export`,
    'POST',
    name ? { name } : {},
  )
  return data
}

/** listServerInstanceBackups reads one server's full-instance catalogue. */
export async function listServerInstanceBackups(
  serverId: string,
): Promise<ServerDatabaseBackupList> {
  const { data } = await callV1<V1List<V1DatabaseBackup>>(
    `/api/v1/database/servers/${encodeURIComponent(serverId)}/backups`,
  )
  return { backups: (data.items ?? []).map(mapServerDatabaseBackup) }
}

/** databaseImportDir is where the browser stages an SQL file before import. */
export async function databaseImportDir(): Promise<string> {
  const { data } = await callV1<{ dir: string }>('/api/v1/database/imports')
  if (!data?.dir) {
    throw new DatabaseError('internal', 'v1 导入目录响应缺少 dir')
  }
  return data.dir
}

/**
 * importServerDatabase queues one uploaded file into the schema. The path must
 * be inside databaseImportDir(); confirm repeats the database id, which the
 * agent's destructive approval checks before it spends the token.
 */
export async function importServerDatabase(
  databaseId: string,
  path: string,
  confirm: string,
  name = '',
): Promise<DatabaseImportResult> {
  const { data } = await callV1Write<DatabaseImportResult>(
    `/api/v1/database/databases/${encodeURIComponent(databaseId)}/import`,
    'POST',
    name ? { path, confirm, name } : { path, confirm },
  )
  if (!data?.job_id) {
    throw new DatabaseError('internal', 'v1 导入响应缺少 job_id')
  }
  return data
}

/** deleteDatabaseBackup retires one catalogue row (schema or instance). */
export async function deleteDatabaseBackup(backupId: string, confirm: string): Promise<void> {
  const query = new URLSearchParams({ confirm })
  await callV1<unknown>(
    `/api/v1/database/backups/${encodeURIComponent(backupId)}?${query.toString()}`,
    { method: 'DELETE' },
  )
}

/** getDatabaseJob follows one queued dump/import job for progress. */
export async function getDatabaseJob(id: string): Promise<DatabaseJob> {
  const { data } = await callV1<V1Job>(`/api/v1/jobs/${encodeURIComponent(id)}`)
  return data
}
