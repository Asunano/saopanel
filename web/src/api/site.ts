// The site endpoints: the model, what nginx says about it, and one probe.
// Same shape as api/cron.ts — JSON in, JSON out, errors carry a code.
import { ApiError, request } from '../api'
import { localizeApiMessage } from '../errors'

export type SiteRuntime = 'static' | 'php' | 'proxy'
export type NginxSiteState = 'managed' | 'unmanaged' | 'missing' | ''

export interface SiteProbe {
  status: number
  ok: boolean
  error?: string
  took_ms: number
}

export interface Site {
  id: string
  name: string
  category?: string
  domains: string[]
  root: string
  runtime: SiteRuntime
  listen: number
  // version is the *configuration* version: the number the history table and
  // the rendered file use (v1 Site.config_version). resource_version is the
  // agent's concurrency counter (v1 Site.version) and is a different number —
  // a view must never compare the two.
  version: number
  config_version?: number
  resource_version?: number
  etag?: string
  template: string
  template_version: number
  php_version?: string
  upstream?: string
  tls?: boolean
  force_https?: boolean
  hsts?: boolean
  config_path?: string
  // What `nginx -T` says: managed means our file is loaded, unmanaged means
  // another file claims the domain, missing means nothing does.
  in_nginx: boolean
  nginx_file?: string
  nginx_state?: NginxSiteState
  conflict?: string
  probe?: SiteProbe
  created_at: string
  updated_at: string
}

export interface NginxState {
  ok: boolean
  code?: string
  msg?: string
  bin?: string
}

// SiteExtra is the list's per-site aggregate: the row itself does not carry
// either value, because neither is a property of the rendered file.
export interface SiteExtra {
  backup_count: number
  // Unix seconds. Absent or 0 means the site has no certificate; the list says
  // "无" rather than showing an expiry in 1970.
  cert_not_after?: number
}

export interface SiteList {
  sites: Site[]
  count: number
  nginx: NginxState
  // Keyed by site id. A site missing from here has no known answer (the panel
  // was built without a database, or the aggregate failed), which the list
  // shows as "—" instead of claiming zero.
  extras?: Record<string, SiteExtra>
  conf_dir: string
  // The tree a new root defaults to. The form shows it instead of deriving it
  // from conf_dir: they are different parents, and a wrong placeholder is a
  // promise the form cannot keep.
  web_root: string
}

export type SiteVersionStatus =
  | 'pending'
  | 'current'
  | 'superseded'
  | 'rolled_back'
  | 'trashed'
  | 'missing'
  | 'failed'

export interface SiteVersionMeta {
  site_id: string
  version: number
  status: SiteVersionStatus
  template: string
  template_version: number
  sha256: string
  base_version: number
  actor: string
  tool: string
  approval_id?: string
  note?: string
  created_at: string
  committed_at?: string
}

export interface SiteVersion extends SiteVersionMeta {
  conf: string
}

export interface SiteVersionList {
  versions: SiteVersionMeta[]
  current: number
}

export interface SiteTrashMeta {
  id: string
  site_id: string
  version: number
  sha256: string
  deleted_at: string
  expires_at: string
  restored_at?: string
  actor?: string
  tool?: string
}

export interface SiteTrashList {
  trash: SiteTrashMeta[]
}

export interface RestoreVersionResult {
  site: Site
  versions: SiteVersionMeta[]
}

export interface RestoreTrashResult {
  site: Site
  trash: SiteTrashMeta
  bindings_restored?: number
  binding_warnings?: string[]
}

export type CertificateStatus = 'absent' | 'pending' | 'valid' | 'expired' | 'error'

export interface SiteCertificate {
  site_id: string
  primary_domain: string
  domains: string[]
  status: CertificateStatus
  not_before?: string
  not_after?: string
  serial?: string
  fingerprint_sha256?: string
  last_error?: string
  issued_at?: string
  renewed_at?: string
  updated_at: string
  renew_in_days: number
}

export type SiteBackupState = 'creating' | 'ready' | 'failed' | 'deleted'

export interface SiteBackupDatabase {
  server_id: string
  database_name: string
  engine: string
  tool?: string
  charset?: string
  size_bytes: number
  sha256: string
  created_at: string
}

export interface SiteBackupRestoreDatabase {
  server_id: string
  database: string
  ok: boolean
  state: string
  job_id?: string
  message?: string
  backup_name?: string
}

export interface SiteBackupMeta {
  id: string
  site_id: string
  node: string
  state: SiteBackupState
  size_bytes: number
  sha256: string
  config_sha256: string
  files_sha256: string
  files_count: number
  db_included: boolean
  database_bytes?: number
  databases?: SiteBackupDatabase[]
  job_id?: string
  message?: string
  actor: string
  tool: string
  approval_id?: string
  created_at: string
  finished_at?: string
  deleted_at?: string
}

export interface SiteBackupList {
  backups: SiteBackupMeta[]
}

export interface SiteBackupResult {
  backup: SiteBackupMeta
}

export interface SiteBackupRestoreResult {
  site: Site
  // V1's restore and clone answer the site only, so the backup half is the two
  // ids the call already knew: the catalogue row is not re-read.
  backup?: SiteBackupMeta
  state?: 'restored' | 'cloned' | 'partial' | 'cloned_files_only' | string
  databases?: SiteBackupRestoreDatabase[]
  warnings?: string[]
  error?: string
}

export interface SiteCloneInput {
  id: string
  name?: string
  domains: string[]
  root?: string
}

// SiteDatabaseBinding is the tab's row. A v1 binding is the link itself: the
// site, the database, the server, the per-site purpose and the bind time. The
// schema facts below (name, charset, engine, listen, management mode) used to
// be joined in from sp_databases/sp_database_servers by the panel; the agent's
// link row does not carry them, so they are optional and stay unset rather than
// being guessed from the database id.
export interface SiteDatabaseBinding {
  site_id: string
  server_id: string
  database_id: string
  database_name?: string
  charset?: string
  engine?: string
  server_listen?: string
  management_mode?: 'managed' | 'adopted' | 'readonly'
  purpose?: string
  created_at: string
}

// SiteDatabaseList keeps the panel's wrapper. v1 answers {items} only; site_id
// and count are filled from the request, which names the site being read.
export interface SiteDatabaseList {
  site_id: string
  databases: SiteDatabaseBinding[]
  count: number
}

// BindSiteDatabaseInput is exactly the v1 bind body (pkg/agentapi
// SiteDatabaseBind). server_id is required because the agent copies it onto the
// link instead of resolving a database it was not told about; purpose is the
// optional per-site note.
export interface BindSiteDatabaseInput {
  server_id: string
  database_id: string
  purpose?: string
}


export class SiteError extends Error {
  readonly rawMessage: string

  constructor(
    readonly code: string,
    message: string,
  ) {
    super(localizeApiMessage(code, message))
    this.rawMessage = message
  }
}

// --- P3d-1: the site surface is the node's v1 API -------------------------
//
// /api/v1/sites is the agent's contract: an {ok,data,error} envelope, an ETag
// on every single read, and a precondition on every write. The views still
// speak the row shape they spoke before, so this file is the one translation
// layer: it maps v1 Site -> Site (version stays the configuration version,
// because that is the number the history and the rendered file use), marks
// every row as agent-owned nginx state, and keeps a write body down to the
// writable subset so an agent-owned field is never echoed back.
//
// The certificate and backup catalogue is v1 too: GET/POST/DELETE
// /v1/sites/{id}/certificates, PUT .../certificates/settings and
// GET/POST/DELETE /v1/sites/{id}/backups all read the agent's own rows.
//
// Restore and clone are v1 too: POST /v1/sites/{id}/backups/{backup_id}/restore
// and .../clone take the parent site in the path, so a backup id from another
// site is a 404 rather than a cross-site write.
//
// Database bindings are v1 as well (P4d-6): GET/POST /v1/sites/{id}/databases
// and DELETE .../databases/{database_id}?confirm=<database_id>. The binding is
// the link row; the schema's name, charset and engine live in the database
// registry, so the mapped row leaves those panel-side columns unset. The delete
// answers 204 with no body, which is why it cannot use callV1's envelope path.
// No site sub-resource is left on a legacy /api/site route.

interface V1Error {
  code: string
  message: string
  details?: Record<string, unknown>
  request_id?: string
}

interface V1Envelope<T> {
  ok: boolean
  data: T
  error?: V1Error | null
  request_id?: string
}

// V1Site mirrors pkg/agentapi/sites.go Site: `version` is the resource
// (concurrency) version and `config_version` is what the panel calls version.
interface V1Site {
  id: string
  name: string
  domains: string[]
  root: string
  runtime: string
  listen: number
  version: number
  config_version: number
  etag: string
  template: string
  template_version: number
  tls: boolean
  force_https: boolean
  hsts: boolean
  php_version: string
  upstream: string
  category: string
  created_at: string
  updated_at: string
}

interface V1SiteNginx {
  ok?: boolean
  code?: string
  msg?: string
  bin?: string
}

interface V1SiteList {
  items: V1Site[]
  has_more: boolean
  web_root: string
  conf_dir: string
  nginx?: V1SiteNginx
}

interface V1Version {
  site_id: string
  version: number
  status: string
  template: string
  template_version: number
  conf?: string
  sha256: string
  base_version: number
  actor: string
  tool: string
  approval_id?: string
  note?: string
  created_at: string
  committed_at?: string | null
  etag?: string
}

interface V1VersionList {
  items: V1Version[]
  has_more: boolean
  current: number
}

interface V1Trash {
  id: string
  site_id: string
  version: number
  sha256: string
  deleted_at: string
  expires_at: string
  restored_at?: string | null
  actor?: string
  tool?: string
  etag?: string
}

interface V1TrashList {
  items: V1Trash[]
  has_more: boolean
}

interface V1TrashRestore {
  site: V1Site
  trash_id: string
}

// V1Certificate mirrors pkg/agentapi/sites.go SiteCertificate. Times are
// RFC3339 strings, which is the same wire shape the panel's own certificate
// view already carried; the row has an ETag but no version, because updated_at
// is its only mutable fact.
interface V1Certificate {
  site_id: string
  primary_domain: string
  domains: string[]
  status: string
  not_before?: string
  not_after?: string
  serial?: string
  fingerprint_sha256?: string
  last_error?: string
  issued_at?: string
  renewed_at?: string
  updated_at: string
  etag?: string
}

// V1CertificateIssue is the POST answer: the certificate is wrapped so a later
// field (a job id, a renewed flag) can be added without changing the root shape.
interface V1CertificateIssue {
  certificate: V1Certificate
}

// V1Backup mirrors pkg/agentapi/sites.go SiteBackup. The archive path is an
// agent-side fact, and the row never carries the panel's per-database list or
// job id; those were panel columns that v1 has no endpoint for.
interface V1Backup {
  id: string
  site_id: string
  state: string
  path?: string
  size_bytes: number
  sha256: string
  config_sha256: string
  files_sha256: string
  files_count: number
  db_included: boolean
  message?: string
  actor: string
  tool: string
  created_at: string
  finished_at?: string
  deleted_at?: string
  etag?: string
}

interface V1BackupList {
  items: V1Backup[]
  has_more: boolean
}

interface V1BackupCreate {
  backup: V1Backup
}

// V1SiteDatabase mirrors pkg/agentapi/site_databases.go SiteDatabase: a binding
// is the link row. It repeats the database's server at bind time so a reader can
// render the link without resolving the schema, but it carries no name, charset
// or engine: those are facts of the database registry, not of the link.
interface V1SiteDatabase {
  site_id: string
  database_id: string
  server_id: string
  purpose: string
  created_at: string
}

// V1SiteDatabaseList is the GET answer. Items is always an array and there is
// no cursor: a site's binding set is small.
interface V1SiteDatabaseList {
  items: V1SiteDatabase[]
}

// V1Removed is the answer of the two child deletes (certificate and backup):
// the row is retired, and the files under state/certs or state/backups are the
// agent's business, not proof this call destroyed them.
interface V1Removed {
  removed: boolean
}

function toSiteError(e: unknown, fallback: string): SiteError {
  if (e instanceof SiteError) return e
  if (e instanceof ApiError) return new SiteError(e.code, e.rawMessage || fallback)
  if (e instanceof Error && e.message) return new SiteError('internal', e.message)
  return new SiteError('internal', fallback)
}

// callV1 folds a 200 that still carries ok:false into the same SiteError path
// as a 4xx/5xx, so a caller reads one error shape either way.
async function callV1<T>(path: string, fallback: string, init: RequestInit = {}): Promise<T> {
  let body: V1Envelope<T> | null = null
  try {
    body = await request<V1Envelope<T>>(path, init)
  } catch (e) {
    throw toSiteError(e, fallback)
  }
  if (!body || body.ok !== true) {
    throw new SiteError(body?.error?.code ?? 'internal', body?.error?.message ?? fallback)
  }
  return body.data
}

function mapSite(s: V1Site): Site {

  return {
    id: s.id,
    name: s.name,
    category: s.category || undefined,
    domains: s.domains ?? [],
    root: s.root,
    runtime: s.runtime as SiteRuntime,
    listen: s.listen,
    // The UI's version is the configuration version the history table shows.
    version: s.config_version,
    config_version: s.config_version,
    resource_version: s.version,
    etag: s.etag,
    template: s.template,
    template_version: s.template_version,
    tls: s.tls,
    force_https: s.force_https,
    hsts: s.hsts,
    php_version: s.php_version || undefined,
    upstream: s.upstream || undefined,
    // The agent owns the rendered configuration, so a listed site is always
    // the managed one: an unmanaged file on the host is no longer a row.
    in_nginx: true,
    nginx_state: 'managed',
    created_at: s.created_at,
    updated_at: s.updated_at,
  }
}

// mapVersion keeps the panel's version row. conf is only returned by the
// single-version read; a list row maps with an empty conf, exactly as before.
function mapVersion(v: V1Version): SiteVersion {
  return {
    site_id: v.site_id,
    version: v.version,
    status: v.status as SiteVersionStatus,
    template: v.template,
    template_version: v.template_version,
    sha256: v.sha256,
    base_version: v.base_version,
    actor: v.actor,
    tool: v.tool,
    approval_id: v.approval_id || undefined,
    note: v.note || undefined,
    created_at: v.created_at,
    committed_at: v.committed_at || undefined,
    conf: v.conf ?? '',
  }
}

function mapTrash(t: V1Trash): SiteTrashMeta {
  return {
    id: t.id,
    site_id: t.site_id,
    version: t.version,
    sha256: t.sha256,
    deleted_at: t.deleted_at,
    expires_at: t.expires_at,
    restored_at: t.restored_at || undefined,
    actor: t.actor || undefined,
    tool: t.tool || undefined,
  }
}

const DAY_MS = 86_400_000

// certificateStatus keeps the tab's five states. The agent's ACME state adds
// two words the view model has no branch for: "issued" (what a successful
// issue writes) is "valid" to an operator, and "expiring" is still a usable
// certificate, shown by the days-left fact instead of a state of its own.
// "failed" is the tab's "error". An unknown state is passed through so a new
// agent state shows up in the tag rather than being silently renamed.
function certificateStatus(status: string): CertificateStatus {
  switch (status) {
    case 'absent':
    case 'pending':
    case 'valid':
    case 'expired':
    case 'error':
      return status
    case 'issued':
    case 'expiring':
      return 'valid'
    case 'failed':
      return 'error'
    default:
      return status as CertificateStatus
  }
}

// renewInDays derives the count the tab shows. V1 carries the stamps, not the
// precomputed number, so it is computed at read time; six hours left still
// reads "1 天" because the tab rounds up, and an expired certificate is 0
// rather than a negative count.
function renewInDays(notAfter?: string): number {
  if (!notAfter) return 0
  const due = Date.parse(notAfter)
  if (Number.isNaN(due)) return 0
  return Math.max(0, Math.ceil((due - Date.now()) / DAY_MS))
}

function mapCertificate(c: V1Certificate): SiteCertificate {
  return {
    site_id: c.site_id,
    primary_domain: c.primary_domain ?? '',
    domains: c.domains ?? [],
    status: certificateStatus(c.status),
    not_before: c.not_before || undefined,
    not_after: c.not_after || undefined,
    serial: c.serial || undefined,
    fingerprint_sha256: c.fingerprint_sha256 || undefined,
    last_error: c.last_error || undefined,
    issued_at: c.issued_at || undefined,
    renewed_at: c.renewed_at || undefined,
    updated_at: c.updated_at ?? '',
    renew_in_days: renewInDays(c.not_after),
  }
}

// backupState maps the agent's job state onto the tab's four words. The agent
// calls a failed backup "error"; the table has always called it "failed".
function backupState(state: string): SiteBackupState {
  switch (state) {
    case 'creating':
    case 'ready':
    case 'failed':
    case 'deleted':
      return state
    case 'error':
      return 'failed'
    default:
      return state as SiteBackupState
  }
}

// mapBackup fills the panel row from the agent's row. A v1 backup has no node
// column (the panel is talking to one node), no per-database list and no job
// id: those were panel bookkeeping. Absent counters are 0 so the table's
// arithmetic never sees undefined, and the hashes are kept verbatim because
// they are what an operator compares with sha256sum.
function mapBackup(b: V1Backup): SiteBackupMeta {
  return {
    id: b.id,
    site_id: b.site_id,
    node: '',
    state: backupState(b.state),
    size_bytes: b.size_bytes ?? 0,
    sha256: b.sha256 ?? '',
    config_sha256: b.config_sha256 ?? '',
    files_sha256: b.files_sha256 ?? '',
    files_count: b.files_count ?? 0,
    db_included: !!b.db_included,
    database_bytes: 0,
    databases: undefined,
    job_id: undefined,
    message: b.message || undefined,
    actor: b.actor ?? '',
    tool: b.tool ?? '',
    created_at: b.created_at ?? '',
    finished_at: b.finished_at || undefined,
    deleted_at: b.deleted_at || undefined,
  }
}

// mapSiteDatabase keeps the tab's binding row and fills only what the link
// carries. database_name, charset, engine, server_listen and management_mode
// were panel-side joins; the v1 binding has no source for them, so they stay
// unset and the tab renders the ids it was given. Deriving a name from the id
// would turn a link into a claim about a schema the agent did not read.
function mapSiteDatabase(b: V1SiteDatabase): SiteDatabaseBinding {
  return {
    site_id: b.site_id,
    server_id: b.server_id,
    database_id: b.database_id,
    purpose: b.purpose || undefined,
    created_at: b.created_at,
  }
}

// siteCreateBody is the writable subset (pkg/agentapi/sites.go SiteCreate).
// Undefined fields are omitted; an empty string is kept, because an update is
// a full replace and `php_version: ''` is how the form clears a value.
function siteCreateBody(site: Partial<Site>): Record<string, unknown> {
  const body: Record<string, unknown> = { id: site.id ?? '' }
  if (site.name !== undefined) body.name = site.name
  if (site.domains !== undefined) body.domains = site.domains
  if (site.root !== undefined) body.root = site.root
  if (site.runtime !== undefined) body.runtime = site.runtime
  if (site.listen !== undefined) body.listen = site.listen
  if (site.template !== undefined) body.template = site.template
  if (site.template_version !== undefined) body.template_version = site.template_version
  if (site.tls !== undefined) body.tls = site.tls
  if (site.force_https !== undefined) body.force_https = site.force_https
  if (site.hsts !== undefined) body.hsts = site.hsts
  if (site.php_version !== undefined) body.php_version = site.php_version
  if (site.upstream !== undefined) body.upstream = site.upstream
  if (site.category !== undefined) body.category = site.category
  return body
}

function ifMatch(etag: string): Record<string, string> {
  return etag ? { 'If-Match': etag } : {}
}

// readSiteEtag is the precondition read a write needs when the row it was
// built from did not come from a create/restore answer. A site GET carries the
// ETag in the header and in the row; request() hands back only the row.
async function readSiteEtag(id: string): Promise<string> {
  const site = await callV1<V1Site>(`/api/v1/sites/${encodeURIComponent(id)}`, '读取站点失败')
  return site.etag ?? ''
}

export async function listSites(): Promise<SiteList> {
  const data = await callV1<V1SiteList>('/api/v1/sites', '读取站点列表失败')
  const sites = (data.items ?? []).map(mapSite)
  return {
    sites,
    count: sites.length,
    // Readiness comes from the agent's binary resolution (store nginx or
    // OpenResty, then PATH), never a UI-invented ready state.
    nginx: {
      ok: data.nginx?.ok === true,
      code: data.nginx?.code || undefined,
      msg: data.nginx?.msg || undefined,
      bin: data.nginx?.bin || undefined,
    },
    // Backup count and certificate expiry were panel aggregates over the
    // panel's own tables; the v1 list carries no per-site extras.
    extras: {},
    conf_dir: data.conf_dir ?? '',
    web_root: data.web_root ?? '',
  }
}

// saveSite posts a new site and puts an existing one. The distinction is
// created_at, not the id: a create that reused an existing id would otherwise
// silently overwrite that site instead of saying it is taken. A create names
// its precondition with If-None-Match: *; an update is conditioned on the row's
// etag, and a Partial that lost the etag is read back first.
export async function saveSite(
  site: Partial<Site>,
): Promise<{ site: Site; warnings: string[] }> {
  const existing = !!site.created_at
  const id = site.id ?? ''
  const body = siteCreateBody(site)
  if (!existing) {
    const created = await callV1<V1Site>('/api/v1/sites', '创建站点失败', {
      method: 'POST',
      headers: { 'If-None-Match': '*' },
      body: JSON.stringify(body),
    })
    return { site: mapSite(created), warnings: [] }
  }
  const etag = site.etag || (await readSiteEtag(id))
  const updated = await callV1<V1Site>(`/api/v1/sites/${encodeURIComponent(id)}`, '保存站点失败', {
    method: 'PUT',
    headers: ifMatch(etag),
    body: JSON.stringify(body),
  })
  return { site: mapSite(updated), warnings: [] }
}

// The confirmation is a boundary rule. The caller must pass the id the
// operator typed; there is no default that could make the check a formality.
// The delete is conditioned on the row being deleted, not on one already read
// for a form, so its etag is read here rather than trusted from a stale list.
export async function deleteSite(id: string, confirm: string): Promise<void> {
  const etag = await readSiteEtag(id)
  await callV1<unknown>(`/api/v1/sites/${encodeURIComponent(id)}`, '删除站点失败', {
    method: 'DELETE',
    headers: ifMatch(etag),
    body: JSON.stringify({ confirm }),
  })
}

// probeSite asks the node agent to fetch the site over loopback with the site's
// primary domain as Host. The call is a POST because it makes a request, but it
// is a read: no approval, no version bump. A site the agent cannot reach is a
// 200 with ok:false and the error, so this only rejects when the agent itself
// refused the call (unknown site, no store, bad auth).
export async function probeSite(id: string): Promise<SiteProbe> {
  return callV1<SiteProbe>(
    `/api/v1/sites/${encodeURIComponent(id)}/probe`,
    '探测站点失败',
    { method: 'POST', body: JSON.stringify({}) },
  )
}

// previewSite renders the file the save would write, without touching the host.
// The agent renders it from the same model and templates the save uses; the
// response is wrapped in the v1 envelope like every other agent answer.
export async function previewSite(site: Partial<Site>): Promise<string> {
  const data = await callV1<{ conf: string }>('/api/v1/sites/preview', '生成预览失败', {
    method: 'POST',
    body: JSON.stringify(siteCreateBody(site)),
  })
  return data.conf
}

export async function listSiteVersions(id: string): Promise<SiteVersionList> {
  const data = await callV1<V1VersionList>(
    `/api/v1/sites/${encodeURIComponent(id)}/versions`,
    '读取版本历史失败',
  )
  return { versions: (data.items ?? []).map(mapVersion), current: data.current ?? 0 }
}

export async function getSiteVersion(id: string, version: number): Promise<SiteVersion> {
  return mapVersion(
    await callV1<V1Version>(
      `/api/v1/sites/${encodeURIComponent(id)}/versions/${version}`,
      '读取版本失败',
    ),
  )
}

export async function restoreSiteVersion(
  id: string,
  version: number,
): Promise<RestoreVersionResult> {
  // The restore is conditioned on the parent site, never on the version being
  // restored: a version row is immutable and cannot be the site's validator.
  const etag = await readSiteEtag(id)
  const site = await callV1<V1Site>(
    `/api/v1/sites/${encodeURIComponent(id)}/versions/${version}/restore`,
    '恢复版本失败',
    { method: 'POST', headers: ifMatch(etag), body: JSON.stringify({}) },
  )
  // The v1 answer is the restored site only; callers re-list the history
  // themselves, so the field stays empty rather than carrying a stale list.
  return { site: mapSite(site), versions: [] }
}

export async function listSiteTrash(): Promise<SiteTrashList> {
  const data = await callV1<V1TrashList>('/api/v1/sites/trash', '读取回收站失败')
  return { trash: (data.items ?? []).map(mapTrash) }
}

export async function restoreSiteTrash(id: string): Promise<RestoreTrashResult> {
  // The v1 restore answers the restored site and the trash id; the entry's
  // metadata lives on the shelf, which the restore empties, so read it first.
  const shelf = await listSiteTrash()
  const entry = shelf.trash.find((row) => row.id === id)
  const data = await callV1<V1TrashRestore>(
    `/api/v1/sites/trash/${encodeURIComponent(id)}/restore`,
    '恢复站点失败',
    { method: 'POST', body: JSON.stringify({}) },
  )
  const site = mapSite(data.site)
  return {
    site,
    trash: entry ?? {
      // The entry vanished between the two reads. The site is the only
      // authoritative row left, so nothing else is claimed about the trash
      // record itself.
      id: data.trash_id || id,
      site_id: site.id,
      version: site.version,
      sha256: '',
      deleted_at: '',
      expires_at: '',
    },
  }
}

export async function purgeSiteTrash(id: string): Promise<void> {
  await callV1<unknown>(`/api/v1/sites/trash/${encodeURIComponent(id)}`, '彻底删除失败', {
    method: 'DELETE',
    body: JSON.stringify({ confirm: id }),
  })
}

// getSiteCertificate reads the one certificate row a site may have. A site
// that never had one answers 404 certificate_not_found, which is the tab's
// "未签发" state rather than an error: the old panel route returned that state
// as a row, and an empty row keeps every branch of the tab unchanged. Any
// other 404 (unknown site) still rejects.
export async function getSiteCertificate(id: string): Promise<SiteCertificate> {
  try {
    const cert = await callV1<V1Certificate>(
      `/api/v1/sites/${encodeURIComponent(id)}/certificates`,
      '读取证书失败',
    )
    return mapCertificate(cert)
  } catch (e) {
    if (e instanceof SiteError && e.code === 'certificate_not_found') {
      return {
        site_id: id,
        primary_domain: '',
        domains: [],
        status: 'absent',
        updated_at: '',
        renew_in_days: 0,
      }
    }
    throw e
  }
}

// The agent's certificate route takes the ACME account contact in the body: it
// registers or reuses that account for the issuance and never stores the
// address in a site column, so the tab has to send it on every issue. An empty
// one is refused by the agent (acme_email_required) before any ACME call.
// directory is left out so the agent's configured directory applies; a test CA
// is an operator setting, not a per-click choice.
export async function issueSiteCertificate(
  id: string,
  email = '',
): Promise<SiteCertificate> {
  const body = await callV1<V1CertificateIssue>(
    `/api/v1/sites/${encodeURIComponent(id)}/certificates`,
    '签发证书失败',
    { method: 'POST', body: JSON.stringify({ email }) },
  )
  return mapCertificate(body.certificate)
}

// V1 has one certificate POST: it issues when the site has no certificate and
// renews when it has one, so a renewal is the same call. The agent only touches
// the site row when a site without TLS has to be switched on; a renewal on a
// TLS site leaves the configuration version alone.
export async function renewSiteCertificate(
  id: string,
  email = '',
): Promise<SiteCertificate> {
  return issueSiteCertificate(id, email)
}

// saveSiteCertificateSettings sets force_https/hsts. The route is a site
// update, not a certificate write: the flags are sp_sites columns, so it
// answers the updated Site (and a fresh ETag) and is conditioned on the site's
// resource version. The certificate row's updated_at deliberately does not
// move, which is why nothing here re-reads the certificate.
//
// The etag defaults to a fresh read of the site, the same precondition pattern
// every other write uses; a caller holding the row it displayed passes its
// etag instead.
export async function saveSiteCertificateSettings(
  id: string,
  forceHTTPS: boolean,
  hsts: boolean,
  etag = '',
): Promise<Site> {
  const match = etag || (await readSiteEtag(id))
  const updated = await callV1<V1Site>(
    `/api/v1/sites/${encodeURIComponent(id)}/certificates/settings`,
    '保存 HTTPS 设置失败',
    {
      method: 'PUT',
      headers: ifMatch(match),
      body: JSON.stringify({ force_https: forceHTTPS, hsts }),
    },
  )
  return mapSite(updated)
}

// deleteSiteCertificate forgets the certificate row. The certificate and the
// private key under state/certs/ are never touched: this is metadata, not key
// destruction. The route takes no If-Match and no confirm.
export async function deleteSiteCertificate(id: string): Promise<void> {
  await callV1<V1Removed>(
    `/api/v1/sites/${encodeURIComponent(id)}/certificates`,
    '删除证书记录失败',
    { method: 'DELETE' },
  )
}

export async function listSiteBackups(id: string): Promise<SiteBackupList> {
  const data = await callV1<V1BackupList>(
    `/api/v1/sites/${encodeURIComponent(id)}/backups`,
    '读取备份失败',
  )
  return { backups: (data.items ?? []).map(mapBackup) }
}

// createSiteBackup builds one archive on the agent. include_db asks the agent
// to dump every database bound to the site and add it under databases/; the
// returned row's db_included is the fact, not the requested flag.
export async function createSiteBackup(
  id: string,
  includeDB = false,
): Promise<SiteBackupResult> {
  const body = await callV1<V1BackupCreate>(
    `/api/v1/sites/${encodeURIComponent(id)}/backups`,
    '创建备份失败',
    { method: 'POST', body: JSON.stringify({ include_db: includeDB }) },
  )
  return { backup: mapBackup(body.backup) }
}

// A v1 restore or clone answers the site and nothing else: the archive row is
// not re-read, so the result's backup half is the two ids the caller already
// had. The remaining columns are zeroed rather than invented, for the same
// reason mapBackup zeroes an absent counter: a table that reads this row must
// not see undefined, and no hash or database list is claimed that the route
// never returned. state stays "ready" because the archive itself is untouched.
function backupMetaStub(siteID: string, backupID: string): SiteBackupMeta {
  return {
    id: backupID,
    site_id: siteID,
    node: '',
    state: 'ready',
    size_bytes: 0,
    sha256: '',
    config_sha256: '',
    files_sha256: '',
    files_count: 0,
    db_included: false,
    actor: '',
    tool: '',
    created_at: '',
  }
}

// restoreSiteBackup applies one archive through v1. The parent site is in the
// path and the body repeats the backup id, which the agent compares with the
// route before it reads the archive; there is no If-Match, because a backup row
// is not the site's validator. The route copies the configuration and the site
// root only: it neither dumps nor imports a database, so no database row and no
// "partial" state is claimed here.
export async function restoreSiteBackup(
  siteID: string,
  backupID: string,
  confirm: string,
): Promise<SiteBackupRestoreResult> {
  const site = await callV1<V1Site>(
    `/api/v1/sites/${encodeURIComponent(siteID)}/backups/${encodeURIComponent(backupID)}/restore`,
    '恢复备份失败',
    { method: 'POST', body: JSON.stringify({ confirm }) },
  )
  return { site: mapSite(site), backup: backupMetaStub(siteID, backupID), state: 'restored' }
}

// cloneSiteBackup creates a second site from an archive through v1. The body is
// the new site's identity, not a re-render of the source: id is required, and
// name/domains/root are overrides that the agent fills from the snapshot (or
// the usual default root) when absent. V1 answers the new site, so the result
// carries no backup row and no warning list.
export async function cloneSiteBackup(
  siteID: string,
  backupID: string,
  input: SiteCloneInput,
): Promise<SiteBackupRestoreResult> {
  const site = await callV1<V1Site>(
    `/api/v1/sites/${encodeURIComponent(siteID)}/backups/${encodeURIComponent(backupID)}/clone`,
    '克隆备份失败',
    { method: 'POST', body: JSON.stringify(input) },
  )
  return { site: mapSite(site), state: 'cloned' }
}

// The backup's own delete is v1, and its path names the parent site as well as
// the backup: a backup id from another site is a 404 rather than a cross-site
// delete. confirm names this backup; a mismatch is 422 before anything is read.
export async function deleteSiteBackup(siteID: string, backupID: string): Promise<void> {
  await callV1<V1Removed>(
    `/api/v1/sites/${encodeURIComponent(siteID)}/backups/${encodeURIComponent(backupID)}`,
    '删除备份失败',
    { method: 'DELETE', body: JSON.stringify({ confirm: backupID }) },
  )
}

// The site's database bindings are v1 (P4d-6). A binding is a link row, not a
// database: the list answers the links only, and a bind names both ends so the
// agent never has to resolve a schema it was not told about. The old panel
// routes /api/site/sites/{id}/databases are gone and must not come back.
export async function listSiteDatabases(id: string): Promise<SiteDatabaseList> {
  const data = await callV1<V1SiteDatabaseList>(
    `/api/v1/sites/${encodeURIComponent(id)}/databases`,
    '读取数据库绑定失败',
  )
  const databases = (data.items ?? []).map(mapSiteDatabase)
  return { site_id: id, databases, count: databases.length }
}

// A re-bind of an existing pair is the agent's 409, not a silent update: the
// link has no writable field, so changing a purpose is an unbind plus a bind.
export async function bindSiteDatabase(
  id: string,
  input: BindSiteDatabaseInput,
): Promise<SiteDatabaseBinding> {
  const body = await callV1<V1SiteDatabase>(
    `/api/v1/sites/${encodeURIComponent(id)}/databases`,
    '绑定数据库失败',
    { method: 'POST', body: JSON.stringify(input) },
  )
  return mapSiteDatabase(body)
}

// v1 checks confirm against the database id in the route, so the operator types
// the id the row shows. The answer is 204 with no body, which callV1's envelope
// path cannot read; the error still folds into the same SiteError shape.
export async function unbindSiteDatabase(
  id: string,
  databaseID: string,
  confirm: string,
): Promise<void> {
  const q = `?confirm=${encodeURIComponent(confirm)}`
  try {
    await request<unknown>(
      `/api/v1/sites/${encodeURIComponent(id)}/databases/${encodeURIComponent(databaseID)}${q}`,
      { method: 'DELETE' },
    )
  } catch (e) {
    throw toSiteError(e, '解绑数据库失败')
  }
}
