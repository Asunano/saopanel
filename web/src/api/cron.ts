// The cron endpoints: tasks, their next run, and the history of what ran.
// Same shape as api/appstore.ts — JSON in, JSON out, errors carry a code.

export type Backend = 'internal' | 'system'

export interface CronTask {
  id: string
  name: string
  expr: string
  command: string
  backend: Backend
  enabled: boolean
  overlap: 'skip' | 'allow'
  catch_up: boolean
  timeout_sec: number
  next_run?: string
  last_run_at: number
  last_status: string
  last_job_id: string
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
}

export interface CronJob {
  id: string
  status: string
  message?: string
  progress: number
  created_at: string
  finished_at?: string
}

export class CronError extends Error {
  constructor(
    readonly code: string,
    message: string,
  ) {
    super(message)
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
    throw new CronError(code, message)
  }
  return (await response.json()) as T
}

export async function listTasks(): Promise<CronList> {
  return read<CronList>(await fetch('/api/cron/tasks'))
}

export async function saveTask(task: Partial<CronTask>): Promise<CronTask> {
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

export async function toggleTask(id: string, enabled: boolean): Promise<CronTask> {
  const body = await read<{ task: CronTask }>(
    await fetch(`/api/cron/tasks/${encodeURIComponent(id)}/enable`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ enabled }),
    }),
  )
  return body.task
}

export async function runTask(id: string): Promise<CronJob> {
  const body = await read<{ job: CronJob }>(
    await fetch(`/api/cron/tasks/${encodeURIComponent(id)}/run`, { method: 'POST' }),
  )
  return body.job
}

export async function taskHistory(id: string): Promise<CronJob[]> {
  const body = await read<{ jobs: CronJob[] }>(
    await fetch(`/api/cron/tasks/${encodeURIComponent(id)}/history`),
  )
  return body.jobs ?? []
}
