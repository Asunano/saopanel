// The cron endpoints: tasks, their next run, and the history of what ran.
// Same shape as api/appstore.ts — JSON in, JSON out, errors carry a code.
import { localizeApiMessage } from '../errors'

export type Backend = 'internal' | 'system'
export type TaskType = 'shell' | 'backup' | 'url' | 'log'

// The flat params object the backend validates per type. Every field is
// optional here because only one type's fields are meaningful at a time; the
// form only shows the group for the selected type.
export interface CronParams {
  type?: TaskType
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
  last_duration_ms: number
  last_error?: string
  cron_unavailable?: string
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
    throw new CronError(code, message)
  }
  return (await response.json()) as T
}

export async function listTasks(): Promise<CronList> {
  return read<CronList>(await fetch('/api/cron/tasks'))
}

export async function saveTask(
  task: Partial<CronTask> & { confirm?: string; approval?: string },
): Promise<CronTask> {
  const body = await read<{ task: CronTask }>(
    await fetch('/api/cron/tasks', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(task),
    }),
  )
  return body.task
}

export async function deleteTask(id: string): Promise<void> {
  await read<unknown>(await fetch(`/api/cron/tasks/${encodeURIComponent(id)}`, { method: 'DELETE' }))
}

export async function toggleTask(
  id: string,
  enabled: boolean,
  gate?: { confirm: string; approval: string },
): Promise<CronTask> {
  const body = await read<{ task: CronTask }>(
    await fetch(`/api/cron/tasks/${encodeURIComponent(id)}/enable`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ enabled, ...(gate ?? {}) }),
    }),
  )
  return body.task
}

export async function runTask(
  id: string,
  gate?: { confirm: string; approval: string },
): Promise<CronJob> {
  const body = await read<{ job: CronJob }>(
    await fetch(`/api/cron/tasks/${encodeURIComponent(id)}/run`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(gate ?? {}),
    }),
  )
  return body.job
}

// rootApproval mints the destructive approval a root save or run needs. It is
// one call because the panel has one administrator; the audit row still records
// the create, the approve and the consume.
export async function rootApproval(
  action: 'save' | 'run',
  task: Partial<CronTask>,
  confirm: string,
): Promise<{ nonce: string; approval: { id: string } }> {
  return read<{ nonce: string; approval: { id: string } }>(
    await fetch('/api/cron/tasks/root-approval', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ...task, action, confirm }),
    }),
  )
}

export async function taskHistory(id: string): Promise<CronJob[]> {
  const body = await read<{ jobs: CronJob[] }>(
    await fetch(`/api/cron/tasks/${encodeURIComponent(id)}/history`),
  )
  return body.jobs ?? []
}

export async function recentRuns(limit = 50): Promise<CronJob[]> {
  const body = await read<{ jobs: CronJob[] }>(await fetch(`/api/cron/runs?limit=${limit}`))
  return body.jobs ?? []
}
