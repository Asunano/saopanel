// The cron endpoints: tasks, their next run, and the history of what ran.
//
// Tasks and runs speak the agent's v1 contract (`/api/v1/cron/...`): an
// {ok,data,error} envelope on every read, an ETag on every task, and If-Match
// on update/delete/enable/disable. The views still speak the flat rows they
// spoke before, so this file is the one translation layer: v1 Task -> CronTask,
// v1 CronRun -> CronJob, and a write body that carries only the writable
// subset (never the row's timestamps or etag).
//
// The panel cron module is retired: every task/run read and write uses the
// agent's v1 contract, and root tasks repeat their name as the second factor.
import { localizeApiMessage } from '../errors'

export type Backend = 'internal' | 'system'
export type TaskType = 'shell' | 'backup' | 'url' | 'log' | 'database_backup'

// The flat params object the backend validates per type. Every field is
// optional here because only one type's fields are meaningful at a time; the
// form only shows the group for the selected type.
export interface CronParams {
  type?: TaskType
  // database_backup: one schema or a whole instance. database_id wins for a
  // schema dump; app_id/server_id name an instance (a program's server id is
  // its app id).
  app_id?: string
  server_id?: string
  database_id?: string
  source?: string
  dest?: string
  keep?: number
  prefix?: string
  url?: string
  method?: 'GET' | 'HEAD' | 'POST'
  headers?: Record<string, string>
  body?: string
  expect_status?: number
  expect_contains?: string
  allow_private?: boolean
  path?: string
  pattern?: string
  older_than_days?: number
  recursive?: boolean
  dry_run?: boolean
}

export interface CronTask {
  id: string
  name: string
  expr: string
  command: string
  type: TaskType
  params: CronParams
  run_as: 'saopanel' | 'root'
  backend: Backend
  enabled: boolean
  overlap: 'skip' | 'allow'
  catch_up: boolean
  timeout_sec: number
  created_at?: number
  next_run?: string
  last_run_at: number
  last_status: string
  last_job_id: string
  // v1 has no per-task duration or error summary: the run history carries
  // them. They stay in the row shape (0/undefined) so the table keeps its
  // existing guards instead of learning a second shape.
  last_duration_ms: number
  last_error?: string
  cron_unavailable?: string
  // The conditional-write precondition: v1 Task.etag and Task.version.
  etag?: string
  resource_version?: number
}

export interface CronBackends {
  internal: boolean
  system: boolean
  system_reason?: string
}

export interface CronList {
  tasks: CronTask[]
  backends: CronBackends
  presets: CronPresets
}

export interface CronPresets {
  web_root: string
  logs: string
  backups: string
  database_backups: string
}

export interface CronJob {
  id: string
  status: string
  message?: string
  progress: number
  created_at: string
  started_at?: string
  finished_at?: string
  exit_code?: number
  runtime_max_sec?: number
}


export class CronError extends Error {
  readonly rawMessage: string

  constructor(
    readonly code: string,
    message: string,
  ) {
    super(localizeApiMessage(code, message))
    this.rawMessage = message
  }
}

const ERROR_HINTS: Record<string, string> = {
  args_invalid: '任务参数不合法',
  cron_unavailable: '宿主机当前无法运行该调度后端',
  root_requires_human: 'root 任务只能由人工在面板中创建或修改',
  unsupported_for_backend: '该表达式不被 crond 支持',
  not_found: '任务不存在',
  cron_task_not_found: '任务不存在',
  cron_conflict: '任务 ID 已存在',
  version_conflict: '任务已被修改，请刷新后重试',
  precondition_required: '请求缺少版本前置条件，请刷新后重试',
  cron_busy: '该任务已有排队中或运行中的任务',
  approval_required: '该写操作缺少审批令牌',
  approval_invalid: '审批令牌无效',
  approval_expired: '审批令牌已过期',
  root_task_needs_name: 'root 任务必须有名称',
  root_task_confirm_mismatch: '请按提示输入任务名',
  root_task_needs_approval: 'root 任务需要一次审批',
}

export function describeCronError(error: unknown): string {
  if (error instanceof CronError) {
    const hint = ERROR_HINTS[error.code]
    return hint ? `${hint}：${error.message}` : error.message
  }
  return error instanceof Error ? error.message : String(error)
}

// --- The agent's v1 cron contract -----------------------------------------
//
// CronTask lines up with pkg/agentapi/cron.go: `version` is the concurrency
// counter the ETag is built from, `params` is already a JSON object, and the
// run stamps are RFC3339 (or absent). CronRun is a node job whose target is
// the task id.

interface V1Error {
  code?: string
  message?: string
  details?: Record<string, unknown>
  request_id?: string
}

interface V1Envelope<T> {
  ok: boolean
  data: T
  error?: V1Error | null
  request_id?: string
}

interface V1CronTask {
  id: string
  name: string
  expr: string
  command: string
  backend: string
  overlap: string
  timeout_sec: number
  enabled: boolean
  type: string
  params: unknown
  catch_up: boolean
  run_as: string
  next_run_at?: string | null
  last_run_at?: string | null
  last_status: string
  last_job_id: string
  version: number
  etag: string
  created_at: string
  updated_at: string
  expected_version?: number
}

interface V1CronTaskList {
  items: V1CronTask[]
}

interface V1CronRun {
  job_id: string
  task_id: string
  status: string
  message?: string
  exit_code?: number | null
  created_at: string
  started_at?: string | null
  finished_at?: string | null
}

interface V1CronRunList {
  items: V1CronRun[]
}

interface V1CronRunAccepted {
  job_id: string
  status?: string
}

interface V1Result<T> {
  data: T
  etag: string
}

const DEFAULT_BACKENDS: CronBackends = { internal: true, system: false }
const DEFAULT_PRESETS: CronPresets = {
  web_root: '',
  logs: '',
  backups: '',
  database_backups: '',
}
const HISTORY_LIMIT = 50

async function errorFromResponse(response: Response): Promise<CronError> {
  let code = `http_${response.status}`
  let message = response.statusText
  try {
    const body = (await response.json()) as { error?: { code?: string; message?: string; msg?: string } }
    if (body.error?.code) code = body.error.code
    message = body.error?.message ?? body.error?.msg ?? message
  } catch {
    // A proxy answered with HTML; the status is all we have.
  }
  return new CronError(code, message)
}

// callV1 keeps a 200 that still carries ok:false on the same error path as a
// 4xx, and returns the response ETag so a write can be conditioned on it.
async function callV1<T>(path: string, init: RequestInit = {}): Promise<V1Result<T>> {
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
  if (!body || body.ok !== true) {
    throw new CronError(body?.error?.code ?? 'internal', body?.error?.message ?? '响应缺少 v1 envelope')
  }
  return { data: body.data, etag }
}

function toTaskBody(task: Partial<CronTask> & { confirm?: string }): Record<string, unknown> {
  return {
    ...(task.id ? { id: task.id } : {}),
    name: task.name ?? '',
    expr: task.expr ?? '',
    command: task.command ?? '',
    backend: task.backend ?? 'internal',
    overlap: task.overlap ?? 'skip',
    timeout_sec: Number(task.timeout_sec) || 0,
    enabled: task.enabled ?? true,
    type: task.type ?? 'shell',
    params: task.params ?? {},
    catch_up: task.catch_up ?? false,
    run_as: task.run_as ?? 'saopanel',
    ...(task.confirm ? { confirm: task.confirm } : {}),
  }
}

type TaskRef = Pick<CronTask, 'id'> & Partial<Pick<CronTask, 'etag' | 'resource_version'>>

// taskETag is the precondition every v1 mutation needs. A row read from v1
// carries the ETag; a row built from a partial edit may only have the version,
// and a row with neither is read once rather than written unconditionally.
async function taskETag(task: TaskRef): Promise<string> {
  if (task.etag) return task.etag
  if (task.id && task.resource_version && task.resource_version > 0) {
    return `"cron:${task.id}:${task.resource_version}"`
  }
  const { data } = await callV1<V1CronTask>(`/api/v1/cron/tasks/${encodeURIComponent(task.id)}`)
  if (!data.etag) {
    throw new CronError('precondition_required', '任务没有 ETag，无法安全写入')
  }
  return data.etag
}

function mapTask(t: V1CronTask): CronTask {
  return {
    id: t.id,
    name: t.name,
    expr: t.expr,
    command: t.command,
    type: t.type as TaskType,
    params: (t.params ?? {}) as CronParams,
    run_as: t.run_as === 'root' ? 'root' : 'saopanel',
    backend: t.backend as Backend,
    enabled: t.enabled,
    overlap: t.overlap === 'allow' ? 'allow' : 'skip',
    catch_up: t.catch_up,
    timeout_sec: t.timeout_sec,
    created_at: t.created_at ? Date.parse(t.created_at) / 1000 : undefined,
    next_run: t.next_run_at ?? undefined,
    last_run_at: t.last_run_at ? Date.parse(t.last_run_at) / 1000 : 0,
    last_status: t.last_status,
    last_job_id: t.last_job_id,
    last_duration_ms: 0,
    etag: t.etag,
    resource_version: t.version,
  }
}

function writeInit(method: string, body: unknown, headers: Record<string, string> = {}): RequestInit {
  return {
    method,
    headers: { 'Content-Type': 'application/json', ...headers },
    body: JSON.stringify(body),
  }
}

function mapRun(row: V1CronRun): CronJob {
  return {
    id: row.job_id,
    status: row.status,
    message: row.message,
    progress: 0,
    created_at: row.created_at,
    started_at: row.started_at ?? undefined,
    finished_at: row.finished_at ?? undefined,
    exit_code: row.exit_code ?? undefined,
  }
}

export async function listTasks(): Promise<CronList> {
  // The panel's old /api/cron module is retired; backends/presets are the
  // build's documented defaults, not a second panel read.
  const list = await callV1<V1CronTaskList>('/api/v1/cron/tasks')
  return {
    tasks: (list.data.items ?? []).map(mapTask),
    backends: DEFAULT_BACKENDS,
    presets: DEFAULT_PRESETS,
  }
}

export async function saveTask(
  task: Partial<CronTask> & { confirm?: string; approval?: string },
): Promise<CronTask> {
  const input = toTaskBody(task)
  if (!task.id) {
    const created = await callV1<V1CronTask>('/api/v1/cron/tasks', writeInit('POST', input))
    return mapTask(created.data)
  }

  const etag = await taskETag(task as TaskRef)
  // The PUT names the version twice on purpose: If-Match is the HTTP
  // precondition, and expected_version is the body fallback the agent accepts
  // when a proxy drops the header. The agent rejects the pair if they disagree.
  const body = task.resource_version ? { ...input, expected_version: task.resource_version } : input
  const updated = await callV1<V1CronTask>(
    `/api/v1/cron/tasks/${encodeURIComponent(task.id)}`,
    writeInit('PUT', body, { 'If-Match': etag }),
  )
  return mapTask(updated.data)
}

export async function deleteTask(task: TaskRef): Promise<void> {
  const etag = await taskETag(task)
  await callV1<unknown>(`/api/v1/cron/tasks/${encodeURIComponent(task.id)}`, {
    method: 'DELETE',
    headers: { 'If-Match': etag },
  })
}

export async function toggleTask(
  task: TaskRef & Partial<Pick<CronTask, 'run_as'>>,
  enabled: boolean,
  gate?: { confirm: string; approval: string },
): Promise<CronTask> {
  // The gate is still rendered for root tasks, but the agent owns the
  // enable/disable write; only create/update/run repeat the task name.
  const etag = await taskETag(task)
  const action = enabled ? 'enable' : 'disable'
  const updated = await callV1<V1CronTask>(
    `/api/v1/cron/tasks/${encodeURIComponent(task.id)}/${action}`,
    writeInit('POST', {}, { 'If-Match': etag }),
  )
  return mapTask(updated.data)
}

export async function runTask(
  task: TaskRef & Partial<Pick<CronTask, 'run_as'>>,
  gate?: { confirm: string; approval: string },
): Promise<CronJob> {
  const query = gate?.confirm ? `?confirm=${encodeURIComponent(gate.confirm)}` : ''
  const accepted = await callV1<V1CronRunAccepted>(
    `/api/v1/cron/tasks/${encodeURIComponent(task.id)}/run${query}`,
    writeInit('POST', {}),
  )
  return {
    id: accepted.data.job_id,
    status: accepted.data.status ?? 'queued',
    progress: 0,
    created_at: '',
  }
}

export async function taskHistory(id: string): Promise<CronJob[]> {
  const query = new URLSearchParams({ task: id, limit: String(HISTORY_LIMIT) })
  const list = await callV1<V1CronRunList>(`/api/v1/cron/runs?${query}`)
  return (list.data.items ?? []).map(mapRun)
}

export async function recentRuns(limit = 50): Promise<CronJob[]> {
  const query = new URLSearchParams({ limit: String(limit) })
  const list = await callV1<V1CronRunList>(`/api/v1/cron/runs?${query}`)
  return (list.data.items ?? []).map(mapRun)
}
