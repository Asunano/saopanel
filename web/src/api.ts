// Typed client for the panel API. One place handles credentials, JSON and the
// 401 contract: any call that returns 401 drops the session and the router
// sends the user to /login.

import { localizeApiMessage } from './errors'

export interface User {
  id: number
  username: string
  role: string
}

export interface SessionInfo {
  authenticated: boolean
  setup_required: boolean
  two_factor_enabled?: boolean
  two_factor_setup_required?: boolean
  dev?: boolean
  user?: User
}

export interface LoginResponse {
  user?: User
  two_factor_required?: boolean
  challenge?: string
  expires_in?: number
  two_factor_setup_required?: boolean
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

export interface DiskIO {
  name: string
  read_bps: number
  write_bps: number
  read_iops: number
  write_iops: number
  await_ms?: number
}

export interface Disk {
  total_kb: number
  used_kb: number
  used_pct: number
  io?: DiskIO[]
}

export interface NetInterface {
  name: string
  rx_bytes: number
  tx_bytes: number
  rx_bps: number
  tx_bps: number
}

export interface Net {
  rx_bytes: number
  tx_bytes: number
  rx_bps: number
  tx_bps: number
  interfaces?: NetInterface[]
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
  net?: Net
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
  panel_tls?: PanelTLSStatus
}

export interface PanelTLSStatus {
  enabled: boolean
  running: boolean
  listen?: string
  cert_source?: string
  self_signed: boolean
  cert_file?: string
  warning?: string
  error?: string
}

export interface TerminalTicket {
  ticket: string
  expires_in: number
  ws_path: string
}

export class ApiError extends Error {
  // rawMessage stays the backend's English text; a few callers still branch on
  // it (file permission vs. policy denial). Everything rendered to the operator
  // reads `message`, which is localized here so no page has to remember to do
  // it.
  readonly rawMessage: string

  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(localizeApiMessage(code, message))
    this.rawMessage = message
  }
}

let onUnauthorized: (() => void) | null = null

const CSRF_COOKIE = 'saopanel_csrf'
const CSRF_HEADER = 'X-CSRF-Token'

function readCookie(name: string): string {
  if (typeof document === 'undefined') return ''
  const prefix = `${name}=`
  for (const part of document.cookie.split(';')) {
    const value = part.trim()
    if (value.startsWith(prefix)) {
      try {
        return decodeURIComponent(value.slice(prefix.length))
      } catch {
        return ''
      }
    }
  }
  return ''
}

function csrfToken(): string {
  return readCookie(CSRF_COOKIE)
}

function unsafeMethod(method: string): boolean {
  const m = method.toUpperCase()
  return m !== 'GET' && m !== 'HEAD' && m !== 'OPTIONS'
}

function sameOrigin(input: RequestInfo | URL): boolean {
  if (typeof window === 'undefined') return true
  const raw = input instanceof Request ? input.url : String(input)
  try {
    return new URL(raw, window.location.href).origin === window.location.origin
  } catch {
    return false
  }
}

function addCsrf(headers: Headers, method: string, input?: RequestInfo | URL): Headers {
  if (!unsafeMethod(method) || (input && !sameOrigin(input))) return headers
  const token = csrfToken()
  if (token && !headers.has(CSRF_HEADER)) headers.set(CSRF_HEADER, token)
  return headers
}

// Raw fetch callers in module APIs predate request(). Patch the one browser
// primitive so every same-origin write carries the double-submit header; the
// typed request() below uses the same helper as a second guard.
let csrfFetchInstalled = false
function installCsrfFetch(): void {
  if (csrfFetchInstalled || typeof window === 'undefined' || typeof window.fetch !== 'function') return
  const nativeFetch = window.fetch.bind(window)
  window.fetch = ((input: RequestInfo | URL, init?: RequestInit) => {
    const method = (init?.method ?? (input instanceof Request ? input.method : 'GET')).toUpperCase()
    if (!unsafeMethod(method) || !sameOrigin(input)) return nativeFetch(input, init)
    const headers = addCsrf(
      new Headers(init?.headers ?? (input instanceof Request ? input.headers : undefined)),
      method,
    )
    return nativeFetch(input, { ...init, headers })
  }) as typeof window.fetch
  csrfFetchInstalled = true
}

installCsrfFetch()

// The streaming upload uses XMLHttpRequest for progress events. Patch it too,
// so a raw transport added for a good reason does not silently lose CSRF.
let csrfXhrInstalled = false
function installCsrfXhr(): void {
  if (csrfXhrInstalled || typeof XMLHttpRequest === 'undefined') return
  const proto = XMLHttpRequest.prototype
  const nativeOpen = proto.open as (
    method: string,
    url: string | URL,
    async?: boolean,
    username?: string | null,
    password?: string | null,
  ) => void
  const nativeSend = proto.send as (body?: Document | XMLHttpRequestBodyInit | null) => void
  const meta = new WeakMap<XMLHttpRequest, { method: string; url: string }>()
  proto.open = function (
    this: XMLHttpRequest,
    method: string,
    url: string | URL,
    async: boolean = true,
    username?: string | null,
    password?: string | null,
  ) {
    meta.set(this, { method, url: String(url) })
    nativeOpen.call(this, method, String(url), async, username, password)
  } as typeof proto.open
  proto.send = function (this: XMLHttpRequest, body?: Document | XMLHttpRequestBodyInit | null) {
    const target = meta.get(this)
    if (target && unsafeMethod(target.method) && sameOrigin(target.url)) {
      const token = csrfToken()
      if (token) {
        try {
          this.setRequestHeader(CSRF_HEADER, token)
        } catch {
          // A closed XHR will fail in send() anyway; never mask that error.
        }
      }
    }
    nativeSend.call(this, body)
  } as typeof proto.send
  csrfXhrInstalled = true
}

installCsrfXhr()

// ensureCsrfToken is for login/setup: the session bootstrap issues the cookie
// before the first POST. If local state survived a logout, fetch it again.
export async function ensureCsrfToken(): Promise<void> {
  if (csrfToken()) return
  await request<SessionInfo>('/api/auth/session')
}

export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}

// notifyUnauthorized lets a raw fetch caller (the streaming file upload) run
// the same 401 contract as request(): the session is dropped and the router
// sends the user to /login.
export function notifyUnauthorized(): void {
  onUnauthorized?.()
}

// timeoutMs is opt-in: a long job (restore, import) must not be cut off by a
// default, but an interactive call that stalls should fail with a clear
// error instead of leaving a button spinning until the browser gives up.
export async function request<T>(path: string, init: RequestInit = {}, timeoutMs = 0): Promise<T> {
  const headers = new Headers(init.headers)
  addCsrf(headers, init.method ?? 'GET', path)
  if (init.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json')
  }
  let signal = init.signal
  if (timeoutMs > 0 && !signal) signal = AbortSignal.timeout(timeoutMs)
  let res: Response
  try {
    res = await fetch(path, { credentials: 'same-origin', ...init, headers, signal })
  } catch (e) {
    if (signal?.aborted && timeoutMs > 0) {
      throw new ApiError(0, 'timeout', `请求超时（${Math.round(timeoutMs / 1000)} 秒无响应）`)
    }
    throw e
  }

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
    // invoke answers {code, msg}; the module endpoints answer {code, message}.
    const err = (body as { error?: { code?: string; message?: string; msg?: string } } | null)?.error
    throw new ApiError(res.status, err?.code ?? 'internal', err?.message ?? err?.msg ?? res.statusText)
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
    request<LoginResponse>('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  loginSecondFactor: (challenge: string, code: string) =>
    request<{ user: User }>('/api/auth/login/2fa', {
      method: 'POST',
      body: JSON.stringify({ challenge, code }),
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
  terminalSession: () => request<TerminalTicket>('/api/terminal/sessions', { method: 'POST' }),
}
