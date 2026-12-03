// The site endpoints: the model, what nginx says about it, and one probe.
// Same shape as api/cron.ts — JSON in, JSON out, errors carry a code.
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
  version: number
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
  backup: SiteBackupMeta
  state?: 'restored' | 'partial' | 'cloned_files_only' | string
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

export interface SiteDatabaseBinding {
  site_id: string
  server_id: string
  database_id: string
  database_name: string
  charset?: string
  engine: string
  server_listen: string
  management_mode: 'managed' | 'adopted' | 'readonly'
  purpose?: string
  created_at: string
}

export interface SiteDatabaseList {
  site_id: string
  databases: SiteDatabaseBinding[]
  count: number
}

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

async function read<T>(response: Response): Promise<T> {
  if (!response.ok) {
    let code = `http_${response.status}`
    let message = response.statusText
    try {
      const body = (await response.json()) as { error?: { code?: string; message?: string; msg?: string } }
      if (body.error?.code) code = body.error.code
      message = body.error?.message ?? body.error?.msg ?? message
    } catch {
      // A proxy answered with HTML; the status is all we have.
    }
    throw new SiteError(code, message)
  }
  return (await response.json()) as T
}

export async function listSites(): Promise<SiteList> {
  return read<SiteList>(await fetch('/api/site/sites'))
}

// saveSite posts a new site and puts an existing one. The distinction is
// created_at, not the id: a create that reused an existing id would otherwise
// silently overwrite that site instead of saying it is taken.
export async function saveSite(
  site: Partial<Site>,
): Promise<{ site: Site; warnings: string[] }> {
  const existing = !!site.created_at
  const url = existing ? `/api/site/sites/${encodeURIComponent(site.id ?? '')}` : '/api/site/sites'
  return read<{ site: Site; warnings: string[] }>(
    await fetch(url, {
      method: existing ? 'PUT' : 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(site),
    }),
  )
}

// The confirmation is an HTTP-boundary rule. The caller must pass the id the
// operator typed; there is no default that could make the check a formality.
export async function deleteSite(id: string, confirm: string): Promise<void> {
  const query = new URLSearchParams({ confirm })
  await read<unknown>(
    await fetch(`/api/site/sites/${encodeURIComponent(id)}?${query}`, { method: 'DELETE' }),
  )
}

export async function probeSite(id: string): Promise<SiteProbe> {
  const body = await read<{ probe: SiteProbe }>(
    await fetch(`/api/site/sites/${encodeURIComponent(id)}/probe`, { method: 'POST' }),
  )
  return body.probe
}

// previewSite renders the file the save would write, without touching the host.
export async function previewSite(site: Partial<Site>): Promise<string> {
  const body = await read<{ conf: string }>(
    await fetch('/api/site/preview', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(site),
    }),
  )
  return body.conf
}

export async function listSiteVersions(id: string): Promise<SiteVersionList> {
  return read<SiteVersionList>(
    await fetch(`/api/site/sites/${encodeURIComponent(id)}/versions`),
  )
}

export async function getSiteVersion(id: string, version: number): Promise<SiteVersion> {
  const body = await read<{ version: SiteVersion }>(
    await fetch(`/api/site/sites/${encodeURIComponent(id)}/versions/${version}`),
  )
  return body.version
}

export async function restoreSiteVersion(
  id: string,
  version: number,
): Promise<RestoreVersionResult> {
  return read<RestoreVersionResult>(
    await fetch(`/api/site/sites/${encodeURIComponent(id)}/restore`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ version }),
    }),
  )
}

export async function listSiteTrash(): Promise<SiteTrashList> {
  return read<SiteTrashList>(await fetch('/api/site/trash'))
}

export async function restoreSiteTrash(id: string): Promise<RestoreTrashResult> {
  return read<RestoreTrashResult>(
    await fetch(`/api/site/trash/${encodeURIComponent(id)}/restore`, { method: 'POST' }),
  )
}

export async function purgeSiteTrash(id: string): Promise<void> {
  await read<unknown>(
    await fetch(`/api/site/trash/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  )
}

export async function getSiteCertificate(id: string): Promise<SiteCertificate> {
  const body = await read<{ cert: SiteCertificate }>(
    await fetch(`/api/site/sites/${encodeURIComponent(id)}/cert`),
  )
  return body.cert
}

export async function issueSiteCertificate(id: string): Promise<SiteCertificate> {
  const body = await read<{ cert: SiteCertificate }>(
    await fetch(`/api/site/sites/${encodeURIComponent(id)}/cert/issue`, { method: 'POST' }),
  )
  return body.cert
}

export async function renewSiteCertificate(id: string): Promise<SiteCertificate> {
  const body = await read<{ cert: SiteCertificate }>(
    await fetch(`/api/site/sites/${encodeURIComponent(id)}/cert/renew`, { method: 'POST' }),
  )
  return body.cert
}

export async function saveSiteCertificateSettings(
  id: string,
  forceHTTPS: boolean,
  hsts: boolean,
): Promise<SiteCertificate> {
  const body = await read<{ cert: SiteCertificate }>(
    await fetch(`/api/site/sites/${encodeURIComponent(id)}/cert/settings`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ force_https: forceHTTPS, hsts }),
    }),
  )
  return body.cert
}

export async function listSiteBackups(id: string): Promise<SiteBackupList> {
  return read<SiteBackupList>(
    await fetch(`/api/site/sites/${encodeURIComponent(id)}/backups`),
  )
}

export async function createSiteBackup(
  id: string,
  includeDB = false,
): Promise<SiteBackupResult> {
  return read<SiteBackupResult>(
    await fetch(`/api/site/sites/${encodeURIComponent(id)}/backups`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ include_db: includeDB }),
    }),
  )
}

export async function restoreSiteBackup(
  backupID: string,
  confirm: string,
): Promise<SiteBackupRestoreResult> {
  return read<SiteBackupRestoreResult>(
    await fetch(`/api/site/backups/${encodeURIComponent(backupID)}/restore`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ confirm }),
    }),
  )
}

export async function cloneSiteBackup(
  backupID: string,
  input: SiteCloneInput,
): Promise<SiteBackupRestoreResult> {
  return read<SiteBackupRestoreResult>(
    await fetch(`/api/site/backups/${encodeURIComponent(backupID)}/clone`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
  )
}

export async function deleteSiteBackup(backupID: string): Promise<SiteBackupResult> {
  return read<SiteBackupResult>(
    await fetch(`/api/site/backups/${encodeURIComponent(backupID)}`, { method: 'DELETE' }),
  )
}

export async function listSiteDatabases(id: string): Promise<SiteDatabaseList> {
  return read<SiteDatabaseList>(
    await fetch(`/api/site/sites/${encodeURIComponent(id)}/databases`),
  )
}

export async function bindSiteDatabase(
  id: string,
  input: BindSiteDatabaseInput,
): Promise<SiteDatabaseBinding> {
  const body = await read<{ database: SiteDatabaseBinding }>(
    await fetch(`/api/site/sites/${encodeURIComponent(id)}/databases`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
  )
  return body.database
}

export async function unbindSiteDatabase(
  id: string,
  databaseID: string,
  confirm: string,
): Promise<void> {
  const q = `?confirm=${encodeURIComponent(confirm)}`
  await read<unknown>(
    await fetch(
      `/api/site/sites/${encodeURIComponent(id)}/databases/${encodeURIComponent(databaseID)}${q}`,
      { method: 'DELETE' },
    ),
  )
}
