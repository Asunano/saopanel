// Read-only client for the 日志 module. Every call names a source id from
// /api/v1/logs/sources; no path, unit or shell argument is ever built here.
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
  // since is accepted for the existing callers but ignored: the v1 read API
  // has no time filter, so it is never sent.
  since?: string
  grep?: string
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
  log_source_not_found: '日志源不存在，请刷新后重试',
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
    throw withHint(e)
  }
}

function withHint(e: unknown): unknown {
  if (!(e instanceof ApiError)) return e
  const hint = LOG_ERROR_HINTS[e.code]
  if (!hint) return e
  const detail = e.code === 'internal' || e.code === 'read_failed' ? `：${e.message}` : ''
  return new ApiError(e.status, e.code, `${hint}${detail}`)
}

// --- agent API (/api/v1/logs) --------------------------------------------
// sources, query, tail, summary, error buckets and the audit trail are the
// versioned read surface. The log rotation policy and the panel's own
// self-backup are agent-owned writes and reads too, and the agent answers them
// with the same {ok,data} envelope; the panel only proxies, so there is no
// legacy /api/logs shape left to fall back to.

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

interface V1LogSources {
  sources: LogSource[]
}

interface V1LogQuery {
  source: string
  grep?: string
  lines: string[]
  count: number
  size?: number
}

// unwrapV1 keeps a 200 that still carries ok:false on the same error path as
// request(), so the page reads one ApiError shape either way.
function unwrapV1<T>(body: V1Envelope<T> | null, fallback: string): T {
  if (!body || !body.ok) {
    throw withHint(
      new ApiError(200, body?.error?.code ?? 'internal', body?.error?.message ?? fallback),
    )
  }
  return body.data
}

async function callV1<T>(path: string, fallback: string, init: RequestInit = {}): Promise<T> {
  return unwrapV1(await call<V1Envelope<T>>(path, init), fallback)
}

export async function listLogSources(): Promise<LogSource[]> {
  const data = await callV1<V1LogSources>('/api/v1/logs/sources', '读取日志源失败')
  return data.sources ?? []
}

export async function getLogSummary(source: string, window = 4 * 1024 * 1024): Promise<LogSummary> {
  const query = new URLSearchParams({ source, window: String(window) })
  return callV1<LogSummary>(`/api/v1/logs/summary?${query}`, '读取日志摘要失败')
}

export async function queryLogs(source: string, opts: LogQueryOptions = {}): Promise<LogQuery> {
  // since is deliberately not sent: the P2a query has no time filter.
  const query = new URLSearchParams({ source })
  if (opts.grep) query.set('grep', opts.grep)
  if (opts.lines) query.set('lines', String(opts.lines))
  const data = await callV1<V1LogQuery>(`/api/v1/logs/query?${query}`, '查询日志失败')
  return {
    source: data.source || source,
    lines: data.lines ?? [],
    count: data.count ?? data.lines?.length ?? 0,
  }
}

export async function getErrorBuckets(source: string, opts: LogQueryOptions = {}): Promise<LogErrorBuckets> {
  // since is deliberately not sent: the v1 errors endpoint has no time filter.
  const query = new URLSearchParams({ source })
  if (opts.lines) query.set('lines', String(opts.lines))
  return callV1<LogErrorBuckets>(`/api/v1/logs/errors?${query}`, '聚合错误日志失败')
}

// tailUrl is consumed by EventSource, which cannot send the JSON headers the
// request helper uses. offset is the file position the stream should resume
// at; 0 means "start at the end" and is also what a journal source ignores.
export function tailUrl(source: string, offset = 0): string {
  return `/api/v1/logs/tail/stream?source=${encodeURIComponent(source)}&offset=${offset}`
}

// Lifecycle and panel-backups are agent-owned documents served under the same
// v1 prefix, so they unwrap like every other read: a body read as the bare
// status would silently drop the policy and leave the panel editing defaults.
export async function getLogLifecycle(): Promise<LogLifecycleStatus> {
  return callV1<LogLifecycleStatus>('/api/v1/logs/lifecycle', '读取日志切割状态失败')
}

export async function updateLogLifecycle(policy: LogLifecyclePolicy): Promise<LogLifecycleStatus> {
  return callV1<LogLifecycleStatus>('/api/v1/logs/lifecycle', '保存日志切割策略失败', {
    method: 'PUT',
    body: JSON.stringify(policy),
  })
}

export async function runLogLifecycle(): Promise<LogLifecycleReport> {
  return callV1<LogLifecycleReport>('/api/v1/logs/lifecycle/run', '执行日志切割失败', {
    method: 'POST',
  })
}

export async function queryAudit(opts: AuditQuery = {}): Promise<AuditPage> {
  // P2c: the hash chain belongs to the node, so the panel proxies this to the
  // agent's own audit_logs. The filters are still built here and forwarded as
  // query parameters; the v1 envelope carries the page.
  const query = new URLSearchParams()
  if (opts.from) query.set('from', opts.from)
  if (opts.to) query.set('to', opts.to)
  if (opts.event) query.set('event', opts.event)
  if (opts.actor) query.set('actor', opts.actor)
  if (opts.page) query.set('page', String(opts.page))
  if (opts.size) query.set('size', String(opts.size))
  const data = await callV1<AuditPage>(`/api/v1/logs/audit?${query}`, '查询审计日志失败')
  return {
    items: data.items ?? [],
    total: data.total ?? 0,
    page: data.page ?? 1,
    size: data.size ?? 0,
    retention_days: data.retention_days ?? 90,
    archive_dir: data.archive_dir ?? '',
    archives: data.archives ?? [],
  }
}

export async function getPanelBackups(): Promise<PanelBackupStatus> {
  return callV1<PanelBackupStatus>('/api/v1/logs/panel-backups', '读取面板备份失败')
}

// The agent's run answers {ok,data:<backup>}; a failed run throws, so the card
// only needs the record it should name in its toast.
export async function runPanelBackup(): Promise<PanelBackup> {
  return callV1<PanelBackup>('/api/v1/logs/panel-backups/run', '生成面板备份失败', {
    method: 'POST',
  })
}

export function panelBackupDownloadUrl(name: string): string {
  return `/api/v1/logs/panel-backups/download?name=${encodeURIComponent(name)}`
}
