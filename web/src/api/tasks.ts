// Panel installer/upgrader task history and node job detail/log reads.
// Install tasks are a direct JSON surface (no envelope); node jobs use the
// agent v1 envelope, which can carry ok:false even on HTTP 200.

import { ApiError, request } from '../api'

const TASK_TIMEOUT_MS = 15_000

export interface JobLogLine {
  seq: number
  ts?: string
  level?: string
  stream?: string
  line: string
}

export interface JobLogPage {
  items: JobLogLine[]
  first_seq?: number
  next_seq?: number
  truncated?: boolean
}

export interface InstallTask {
  id: string
  kind: string
  target: string
  from_version?: string
  node_id: string
  status: string
  progress: number
  message?: string
  exit_code?: number
  trigger?: string
  created_at: string
  started_at?: string
  finished_at?: string
}

export interface NodeJob {
  id: string
  kind: string
  target: string
  node_id: string
  status: string
  progress: number
  message?: string
  exit_code?: number
  created_at: string
  started_at?: string
  finished_at?: string
}

interface V1Envelope<T> {
  ok: boolean
  data?: T
  error?: { code?: string; message?: string }
}

function unwrapV1<T>(body: V1Envelope<T>, fallback: string): T {
  if (body && body.ok === true && body.data) return body.data
  throw new Error(body?.error?.message || fallback)
}

// listInstallTasks is admin-only on the server. A non-admin session (403) or a
// panel without the task store wired (503) should not turn the notification
// tray into an error banner, so those two answers read as an empty history.
export async function listInstallTasks(limit = 20): Promise<InstallTask[]> {
  try {
    const body = await request<{ items: InstallTask[] }>(
      '/api/install-tasks?limit=' + limit,
      {},
      TASK_TIMEOUT_MS,
    )
    return body.items ?? []
  } catch (e) {
    if (e instanceof ApiError && (e.status === 403 || e.status === 503)) return []
    throw e
  }
}

export function getInstallTask(id: string): Promise<InstallTask> {
  return request<InstallTask>(
    `/api/install-tasks/${encodeURIComponent(id)}`,
    {},
    TASK_TIMEOUT_MS,
  )
}

export function getInstallTaskLogs(id: string, limit = 1000): Promise<JobLogPage> {
  return request<JobLogPage>(
    `/api/install-tasks/${encodeURIComponent(id)}/logs?limit=${limit}`,
    {},
    TASK_TIMEOUT_MS,
  )
}

export async function getNodeJob(id: string): Promise<NodeJob> {
  const body = await request<V1Envelope<NodeJob>>(
    `/api/v1/jobs/${encodeURIComponent(id)}`,
    {},
    TASK_TIMEOUT_MS,
  )
  return unwrapV1(body, '无法读取节点任务')
}

export async function getNodeJobLogs(id: string, limit = 1000): Promise<JobLogPage> {
  const body = await request<V1Envelope<JobLogPage>>(
    `/api/v1/jobs/${encodeURIComponent(id)}/logs?limit=${limit}`,
    {},
    TASK_TIMEOUT_MS,
  )
  return unwrapV1(body, '无法读取任务日志')
}
