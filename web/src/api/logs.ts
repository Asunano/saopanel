// Read-only client for the 日志 module. Every call names a source id from
// /api/logs/sources; no path, unit or shell argument is ever built here.
import { ApiError, request } from '../api'

export interface LogSource {
  id: string
  title: string
  kind: 'file' | 'journal'
  path?: string
  unit?: string
  site_id?: string
  stream?: 'access' | 'error'
}

export interface LogCounter {
  value: string
  count: number
}

export interface LogHour {
  hour: string
  requests: number
  bytes: number
}

export interface LogSummary {
  source: string
  window: number
  lines: number
  status: Record<string, number>
  top_urls: LogCounter[]
  top_ips: LogCounter[]
  hours: LogHour[]
  user_agents: LogCounter[]
}

export interface LogQuery {
  source: string
  lines: string[]
  count: number
}

export interface LogBucket {
  fingerprint: string
  count: number
  sample: string
}

export interface LogErrorBuckets {
  source: string
  buckets: LogBucket[]
}

export interface LogQueryOptions {
  since?: string
  lines?: number
}

export interface LogLifecyclePolicy {
  enabled: boolean
  dirs: string[]
  max_size_mb: number
  max_age_days: number
  keep_files: number
  compress: boolean
  schedule: 'daily' | 'hourly'
}

export interface LogLifecycleDir {
  dir: string
  exists: boolean
  files: number
  bytes: number
  archives: number
}

export interface LogLifecycleDirReport {
  dir: string
  scanned: number
  rotated?: string[]
  compressed: number
  deleted?: string[]
  errors?: string[]
  bytes: number
}

export interface LogLifecycleReport {
  started_at: string
  finished_at: string
  disabled?: boolean
  dirs: LogLifecycleDirReport[]
  rotated: number
  compressed: number
  deleted: number
  errors: number
}

export interface LogLifecycleStatus {
  policy: LogLifecyclePolicy
  last_run?: string
  last_error?: string
  next_run: string
  running: boolean
  dirs: LogLifecycleDir[]
  last_report?: LogLifecycleReport
}

export interface AuditRow {
  id: number
  ts: string
  actor?: string
  event: string
  target?: string
  detail: unknown
  prev_hash: string
  hash: string
}

export interface AuditArchive {
  month: string
  file: string
  bytes: number
  modified: string
}

export interface AuditPage {
  items: AuditRow[]
  total: number
  page: number
  size: number
  retention_days: number
  archive_dir: string
  archives: AuditArchive[]
}

export interface AuditQuery {
  from?: string
  to?: string
  event?: string
  actor?: string
  page?: number
  size?: number
}

export interface PanelBackup {
  name: string
  path: string
  size: number
  sha256?: string
  created_at: string
  schema?: string
  version?: string
  commit?: string
  integrity?: string
  auth_key_sha256?: string
}

export interface PanelBackupStatus {
  enabled: boolean
  dir: string
  keep: number
  at: string
  last_run?: string
  last_error?: string
  next_run: string
  running: boolean
  backups: PanelBackup[]
}

// The backend answers {error:{code,msg}} for its own errors and a plain
// statusText when something in front of the module fails. These are the codes
// the page can explain; anything else keeps the server's own message.
const LOG_ERROR_HINTS: Record<string, string> = {
  logs_admin_required: '仅管理员可查看日志',
  not_found: '日志源不存在，请刷新后重试',
  args_invalid: '查询参数不合法',
  not_file: '该日志源不是文件日志，无法生成摘要',
  not_access_log: '只有站点访问日志支持摘要',
  read_failed: '读取日志失败',
  internal: '日志服务暂时不可用',
  lifecycle_unavailable: '日志切割未启用或不可用',
  audit_unavailable: '审计存储未启用或不可用',
  backup_unavailable: '面板备份未启用或不可用',
}

async function call<T>(path: string, init: RequestInit = {}): Promise<T> {
  try {
    return await request<T>(path, init)
  } catch (e) {
    if (!(e instanceof ApiError)) throw e
    const hint = LOG_ERROR_HINTS[e.code]
    if (!hint) throw e
    const detail = e.code === 'internal' || e.code === 'read_failed' ? `：${e.message}` : ''
    throw new ApiError(e.status, e.code, `${hint}${detail}`)
  }
}

export async function listLogSources(): Promise<LogSource[]> {
  const body = await call<{ sources: LogSource[] }>('/api/logs/sources')
  return body.sources ?? []
}

export async function getLogSummary(source: string, window = 4 * 1024 * 1024): Promise<LogSummary> {
  const query = new URLSearchParams({ source, window: String(window) })
  return call<LogSummary>(`/api/logs/summary?${query}`)
}

export async function queryLogs(source: string, opts: LogQueryOptions = {}): Promise<LogQuery> {
  const query = new URLSearchParams({ source })
  if (opts.since) query.set('since', opts.since)
  if (opts.lines) query.set('lines', String(opts.lines))
  return call<LogQuery>(`/api/logs/query?${query}`)
}

export async function getErrorBuckets(source: string, opts: LogQueryOptions = {}): Promise<LogErrorBuckets> {
  const query = new URLSearchParams({ source })
  if (opts.since) query.set('since', opts.since)
  if (opts.lines) query.set('lines', String(opts.lines))
  return call<LogErrorBuckets>(`/api/logs/errors?${query}`)
}

// tailUrl is consumed by EventSource, which cannot send the JSON headers the
// request helper uses. offset is the file position the stream should resume
// at; 0 means "start at the end" and is also what a journal source ignores.
export function tailUrl(source: string, offset = 0): string {
  return `/api/logs/tail?source=${encodeURIComponent(source)}&offset=${offset}`
}

export async function getLogLifecycle(): Promise<LogLifecycleStatus> {
  return call<LogLifecycleStatus>('/api/logs/lifecycle')
}

export async function updateLogLifecycle(policy: LogLifecyclePolicy): Promise<LogLifecycleStatus> {
  return call<LogLifecycleStatus>('/api/logs/lifecycle', {
    method: 'PUT',
    body: JSON.stringify(policy),
  })
}

export async function runLogLifecycle(): Promise<LogLifecycleReport> {
  return call<LogLifecycleReport>('/api/logs/lifecycle/run', { method: 'POST' })
}

export async function queryAudit(opts: AuditQuery = {}): Promise<AuditPage> {
  const query = new URLSearchParams()
  if (opts.from) query.set('from', opts.from)
  if (opts.to) query.set('to', opts.to)
  if (opts.event) query.set('event', opts.event)
  if (opts.actor) query.set('actor', opts.actor)
  if (opts.page) query.set('page', String(opts.page))
  if (opts.size) query.set('size', String(opts.size))
  return call<AuditPage>(`/api/logs/audit?${query}`)
}

export async function getPanelBackups(): Promise<PanelBackupStatus> {
  return call<PanelBackupStatus>('/api/logs/panel-backups')
}

export async function runPanelBackup(): Promise<{ ok: boolean; backup: PanelBackup }> {
  return call<{ ok: boolean; backup: PanelBackup }>('/api/logs/panel-backups/run', {
    method: 'POST',
  })
}

export function panelBackupDownloadUrl(name: string): string {
  return `/api/logs/panel-backups/download?name=${encodeURIComponent(name)}`
}
