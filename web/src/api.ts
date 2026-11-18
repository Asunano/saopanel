// Typed client for the panel API. One place handles credentials, JSON and the
// 401 contract: any call that returns 401 drops the session and the router
// sends the user to /login.

export interface User {
  id: number
  username: string
  role: string
}

export interface SessionInfo {
  authenticated: boolean
  setup_required: boolean
  dev?: boolean
  user?: User
}

export interface ModuleInfo {
  name: string
  title: string
  icon: string
  group: string
  order: number
  path: string
  component: string
  enabled: boolean
  // page is the ui.yaml page type (list | form | detail). Builtin views ignore
  // it; a declarative page is rendered by the matching skeleton.
  page?: 'list' | 'form' | 'detail'
}

// EntranceInfo is the one-time gate state (06 §3.2.1). There is no token in it:
// the cookie is HttpOnly and the API never echoes it.
export interface EntranceInfo {
  enabled: boolean
  path: string
  path_epoch: number
  gate_ttl_sec: number
  gate_ttl: string
}

export interface ModulesResponse {
  modules: ModuleInfo[]
  groups: string[]
  disabled: string[]
}

export interface CPU {
  model: string
  cores: number
  mhz?: number
  usage_pct: number
  warming_up?: boolean
}

export interface Mem {
  total_kb: number
  used_kb: number
  available_kb: number
  used_pct: number
}

export interface Load {
  one: number
  five: number
  fifteen: number
  procs: number
}

export interface Disk {
  total_kb: number
  used_kb: number
  used_pct: number
}

export interface Services {
  enabled: number
  systemd: boolean
}

export interface Snapshot {
  taken_at: number
  hostname: string
  uptime_sec: number
  cpu: CPU
  mem: Mem
  load: Load
  disk?: Disk
  services: Services
}

export interface NodeView {
  id: string
  name: string
  status: 'online' | 'offline'
  os: string
  arch: string
  agent_version: string
  protocol: number
  connected_at: string
  last_seen: string
  last_seen_sec: number
  snapshot?: Snapshot
}

export interface NodesResponse {
  nodes: NodeView[]
  count: number
  offline_after_sec: number
}

export interface Health {
  ok: boolean
  version: string
  commit: string
  data_dir: string
  db: string
  uptime_ms: number
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message)
  }
}

let onUnauthorized: (() => void) | null = null

export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers)
  if (init.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json')
  }
  const res = await fetch(path, { credentials: 'same-origin', ...init, headers })

  if (res.status === 401) {
    onUnauthorized?.()
    throw new ApiError(401, 'unauthenticated', 'login required')
  }

  const text = await res.text()
  let body: unknown = null
  if (text) {
    try {
      body = JSON.parse(text)
    } catch {
      body = null
    }
  }
  if (!res.ok) {
    const err = (body as { error?: { code?: string; message?: string } } | null)?.error
    throw new ApiError(res.status, err?.code ?? 'internal', err?.message ?? res.statusText)
  }
  return body as T
}

export const api = {
  session: () => request<SessionInfo>('/api/auth/session'),
  setup: (username: string, password: string) =>
    request<{ user: User }>('/api/auth/setup', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  login: (username: string, password: string) =>
    request<{ user: User }>('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  logout: () => request<{ ok: boolean }>('/api/auth/logout', { method: 'POST' }),
  modules: () => request<ModulesResponse>('/api/modules'),
  nodes: () => request<NodesResponse>('/api/nodes'),
  health: () => request<Health>('/api/health'),
  entrance: () => request<EntranceInfo>('/api/security/entrance'),
  updateEntrance: (patch: { enabled?: boolean; gate_ttl?: string }) =>
    request<EntranceInfo>('/api/security/entrance', {
      method: 'PUT',
      body: JSON.stringify(patch),
    }),
  resetEntrance: () =>
    request<EntranceInfo>('/api/security/entrance/reset', { method: 'POST' }),
}
