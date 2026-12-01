// Host service and process management. Every call is an administrator-only
// request to /api/system; the agent validates the same fixed vocabulary again.

import { ApiError, request } from '../api'

const READ_TIMEOUT_MS = 30_000
const ACTION_TIMEOUT_MS = 60_000

export type ServiceAction =
  | 'start'
  | 'stop'
  | 'restart'
  | 'reload'
  | 'enable'
  | 'disable'

export type ServiceState =
  | 'all'
  | 'active'
  | 'inactive'
  | 'failed'
  | 'enabled'
  | 'disabled'

export interface SystemService {
  name: string
  description: string
  load: string
  active: string
  sub: string
  enabled: string
}

export interface SystemServicesResponse {
  services: SystemService[]
  count: number
  total: number
  truncated: boolean
  systemd: boolean
  state?: string
  query?: string
}

export interface SystemProcess {
  pid: number
  ppid: number
  user: string
  state: string
  rss_kb: number
  cpu_pct: number
  cmdline: string
  kernel_thread?: boolean
  threads?: number
  sampled: boolean
}

export interface SystemProcessesResponse {
  processes: SystemProcess[]
  count: number
  total: number
  truncated: boolean
  sort: string
  query?: string
}

export interface SystemServiceResult {
  unit: string
  action: ServiceAction
  ok: boolean
}

export interface SystemKillResult {
  pid: number
  signal: string
  terminated: boolean
}

export async function listServices(
  state: ServiceState,
  query = '',
  limit = 200,
): Promise<SystemServicesResponse> {
  const params = new URLSearchParams({
    state,
    limit: String(limit),
  })
  if (query.trim()) params.set('query', query.trim())
  return request<SystemServicesResponse>(
    `/api/system/services?${params.toString()}`,
    {},
    READ_TIMEOUT_MS,
  )
}

export async function serviceAction(
  unit: string,
  action: ServiceAction,
  confirm = '',
): Promise<SystemServiceResult> {
  return request<SystemServiceResult>(
    `/api/system/services/${encodeURIComponent(unit)}/${action}`,
    {
      method: 'POST',
      ...(confirm ? { body: JSON.stringify({ confirm }) } : {}),
    },
    ACTION_TIMEOUT_MS,
  )
}

export async function listProcesses(
  sort: 'rss' | 'cpu' | 'pid',
  query = '',
  limit = 500,
): Promise<SystemProcessesResponse> {
  const params = new URLSearchParams({ sort, limit: String(limit) })
  if (query.trim()) params.set('query', query.trim())
  return request<SystemProcessesResponse>(
    `/api/system/processes?${params.toString()}`,
    {},
    READ_TIMEOUT_MS,
  )
}

export async function killProcess(pid: number, confirm: string): Promise<SystemKillResult> {
  const params = new URLSearchParams({ confirm })
  return request<SystemKillResult>(
    `/api/system/processes/${pid}?${params.toString()}`,
    { method: 'DELETE' },
    ACTION_TIMEOUT_MS,
  )
}

const HINTS: Record<string, string> = {
  systemd_unavailable: '宿主机未运行 systemd（常见于容器），无法管理服务列表。',
  system_unavailable: '节点 agent 当前不可用。',
  node_offline: '节点离线，无法执行系统操作。',
  system_unit_invalid: '服务单元名不合法，只允许标准 .service 名称。',
  system_service_action_invalid: '不支持的服务动作。',
  system_service_failed: 'systemctl 执行失败，请检查服务日志。',
  system_unit_protected: '该服务属于系统关键单元，已拒绝停止或禁用。',
  system_unit_confirm_invalid: '操作面板自身服务需要输入完整 unit 名确认。',
  system_process_protected: 'PID 1、内核线程、面板与 agent 进程不允许结束。',
  system_process_not_found: '进程已经退出或不存在。',
  system_process_confirm_invalid: '必须输入目标 PID 才能结束进程。',
  system_timeout: '系统操作超时，请刷新状态后重试。',
}

export function describeSystemError(error: unknown): string {
  if (!(error instanceof ApiError)) {
    return error instanceof Error ? error.message : '系统操作失败'
  }
  const hint = HINTS[error.code]
  return hint ? `${hint} ${error.message}` : error.message
}

export function isSystemdUnavailable(error: unknown): boolean {
  return error instanceof ApiError && error.code === 'systemd_unavailable'
}
