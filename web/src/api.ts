// Typed client for the panel API. One place handles credentials, JSON and the
// 401 contract: any call that returns 401 drops the session and the router
// sends the user to /login.

import { localizeApiMessage } from './errors'

export interface User {
  id: number
  username: string
  role: string
  // Present only when the server is forcing a password change; the top-level
  // session/login field is the authoritative one.
  must_change_password?: boolean
}

export interface SessionInfo {
  authenticated: boolean
  setup_required: boolean
  two_factor_enabled?: boolean
  two_factor_setup_required?: boolean
  must_change_password?: boolean
  dev?: boolean
  user?: User
}

export interface LoginResponse {
  user?: User
  two_factor_required?: boolean
  challenge?: string
  expires_in?: number
  two_factor_setup_required?: boolean
  must_change_password?: boolean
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
  // warming_up: no percentage has ever been measured; render "—", not 0%.
  warming_up?: boolean
  // estimated: usage_pct is a short-window or carried-over value, not a
  // freshly measured full window. It is usable, but not current.
  estimated?: boolean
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
  // P8 entry metadata. transport is the legacy 0041 value; api_transport is
  // the data plane and entry_mode is the user entry (relay | direct).
  // relay_host is the independent Host a Relay-Panel is served on; public_url
  // is the proxy target for that Host, or the direct link for a direct node.
  transport?: string
  api_transport?: string
  entry_mode?: 'relay' | 'direct'
  relay_host?: string
  public_url?: string
  control_panel_id?: string
  // home is the panel's persisted home node. Only that node may keep the
  // loopback data plane; a remote node must use tunnel or mtls.
  home?: boolean
  // P8-4b single-writer owner as published by GET /api/nodes. Absent when the
  // node has never been leased; an expired row stays visible with expired=true.
  writer_lease?: NodeWriterLeaseView
  snapshot?: Snapshot
}

export interface NodeWriterLeaseView {
  holder_panel_id: string
  epoch: number
  expires_at: string
  expired: boolean
}

// NodeWriterLease is the POST force response: the lease after the takeover.
export interface NodeWriterLease {
  node_id: string
  holder_panel_id: string
  epoch: number
  expires_at: string
}

export interface NodeEntryModeInput {
  mode: 'relay' | 'direct'
  // relay + relay_host is Relay-Panel and public_url is its target; relay
  // without relay_host is Relay-Agent. Direct ignores relay_host.
  relay_host?: string
  public_url?: string
}

// NodeAPITransport is how the panel reaches the node's agent API. loopback is
// the panel-local fallback and is accepted only for the home node; tunnel is
// the reverse WSS data plane; mtls is a direct client-certificate connection.
export type NodeAPITransport = 'loopback' | 'tunnel' | 'mtls'

// NodeAPITransportResponse records the desired data plane plus the fact that
// the agent (and, for mTLS, its certificate material) still needs a restart.
// The panel never claims the live wire changed.
export interface NodeAPITransportResponse {
  node: NodeView
  restart_required: boolean
}

// NodeControlAnchorResponse records the desired control panel plus the fact
// that an agent restart is still required: the panel never claims it moved a
// live control link.
export interface NodeControlAnchorResponse {
  node: NodeView
  restart_required: boolean
}

// NodeOverviewResponse is the master's read-only pull from a direct node's
// secondary panel. It is a small projection, never B's full roster: the
// selected node status plus B's health and node counts.
export interface NodeOverviewNode {
  id: string
  name: string
  hostname: string
  status: 'online' | 'offline'
  presence: string
  lifecycle: string
  os: string
  arch: string
  agent_version: string
  last_seen_sec: number
  home: boolean
}

export interface NodeOverviewHealth {
  reachable: boolean
  authenticated: boolean
  status: string
  source: string
  checked_at: string
  offline_after_sec: number
  home_node_id?: string
}

export interface NodeOverviewCounts {
  nodes: number
  online: number
  offline: number
}

export interface NodeOverviewResponse {
  node: NodeOverviewNode
  health: NodeOverviewHealth
  counts: NodeOverviewCounts
}

export interface NodesResponse {
  nodes: NodeView[]
  count: number
  offline_after_sec: number
}

// AgentInventory mirrors pkg/agentapi/inventory.go: the payload of a node's
// GET /v1/inventory, proxied by GET /api/nodes/{id}/inventory. It is a
// read-only dashboard summary, never the source of truth — a writer re-GETs the
// single resource for its current etag. Optional collections are omitted when
// the caller did not request them, and a zero count can mean "not migrated", so
// a missing array is not an empty collection.
export interface AgentInventory {
  node_id: string
  agent_version: string
  protocol_version: number
  generated_at: string
  etag: string
  host: AgentInventoryHost
  counts: AgentInventoryCounts
  sites?: AgentInventorySite[]
  apps?: AgentInventoryApp[]
  services?: { systemd: boolean; total: number; failed: number }
  containers?: { total: number; running: number; stopped: number }
  warnings?: AgentInventoryWarning[]
}

// AgentInventoryHost is the host-level summary. It carries no path, socket,
// token or database name: the agent's HTTP surface must not leak the machine's
// layout. It is not a Snapshot: there is no available_kb, mhz, procs, network or
// per-device IO, so a view must not render those from an inventory.
export interface AgentInventoryHost {
  hostname: string
  os: string
  arch: string
  uptime_sec: number
  cpu: AgentInventoryCPU
  mem: AgentInventoryMem
  load: AgentInventoryLoad
  disk: AgentInventoryDisk
}

export interface AgentInventoryCPU {
  model: string
  cores: number
  usage_pct: number
  // warming_up: usage_pct is 0 because no percentage has ever been measured.
  warming_up?: boolean
  // estimated: usage_pct is a short-window or carried-over reading.
  estimated?: boolean
}

export interface AgentInventoryMem {
  total_kb: number
  used_kb: number
  used_pct: number
}

export interface AgentInventoryLoad {
  one: number
  five: number
  fifteen: number
}

export interface AgentInventoryDisk {
  total_kb: number
  used_kb: number
  used_pct: number
}

// Counts is always present; a zero whose warning code says the source is
// unavailable means "unknown", never "confirmed empty".
export interface AgentInventoryCounts {
  sites: number
  apps: number
  databases: number
  cron_tasks: number
  services: number
  containers: number
}

// P1 fills id only for sites and apps; the remaining fields arrive when the
// agent owns those stores (P3+), so every one of them is optional.
export interface AgentInventorySite {
  id: string
  name?: string
  domains?: string[]
  runtime?: string
  config_version?: number
  version?: number
  etag?: string
  state?: string
}

export interface AgentInventoryApp {
  id: string
  app_version?: string
  state?: string
  unit?: string
  version?: number
  etag?: string
}

// Warning codes are a stable contract (clients branch on code, show message).
export interface AgentInventoryWarning {
  code: string
  message: string
  details?: Record<string, unknown>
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

// The agent answers POST /v1/terminal/tickets with its v1 envelope. The panel
// flattens it, but the view also tolerates the envelope so a BFF that streams
// the agent body unchanged does not break the connection adapter.
interface TerminalTicketEnvelope {
  ok?: boolean
  data?: TerminalTicket
  error?: { code?: string; message?: string }
}

const TERMINAL_TICKET_PATH = '/api/v1/terminal/tickets'
const TERMINAL_WS_PATH = '/api/v1/terminal'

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
  // setNodeEntryMode is the node card's explicit relay|direct choice. Direct
  // requires an absolute http(s) public_url. Relay with a relay_host is
  // Relay-Panel and requires public_url as the proxy target; relay without a
  // relay_host is Relay-Agent and clears both.
  setNodeEntryMode: (id: string, input: NodeEntryModeInput): Promise<{ node: NodeView }> =>
    request<{ node: NodeView }>(`/api/nodes/${encodeURIComponent(id)}/entry-mode`, {
      method: 'PUT',
      body: JSON.stringify(input),
    }),
  // setNodeAPITransport records the desired data plane. confirm must repeat the
  // node id; the server rejects loopback for a non-home node and answers
  // restart_required=true because the agent listener and certificate material
  // are deployment input, not something the panel can provision.
  setNodeAPITransport: (
    id: string,
    transport: NodeAPITransport,
  ): Promise<NodeAPITransportResponse> =>
    request<NodeAPITransportResponse>(
      `/api/nodes/${encodeURIComponent(id)}/api-transport`,
      { method: 'PUT', body: JSON.stringify({ transport, confirm: id }) },
    ),
  // setNodeControlAnchor records the desired control panel. confirm must
  // repeat the node id; the server releases its own writer lease and returns
  // restart_required, because only an agent restart can move the live control
  // link.
  setNodeControlAnchor: (
    id: string,
    panelID: string,
    confirm: string,
  ): Promise<NodeControlAnchorResponse> =>
    request<NodeControlAnchorResponse>(
      `/api/nodes/${encodeURIComponent(id)}/control-anchor`,
      { method: 'PUT', body: JSON.stringify({ panel_id: panelID, confirm }) },
    ),
  // forceNodeWriterLease is the P8-4b2 admin takeover. confirm must repeat the
  // node id (the server checks again); the new holder is the server's own
  // panel.id, never a value from this request.
  forceNodeWriterLease: (id: string, confirm: string): Promise<{ lease: NodeWriterLease }> =>
    request<{ lease: NodeWriterLease }>(
      `/api/nodes/${encodeURIComponent(id)}/writer-lease/force`,
      { method: 'POST', body: JSON.stringify({ confirm }) },
    ),
  // nodeInventory is the one read of a node's host summary. The panel proxies
  // it to the agent, so a slow or disconnected agent answers 503/504 through
  // the normal ApiError path instead of leaving the call hanging.
  nodeInventory: (id: string): Promise<AgentInventory> =>
    request<AgentInventory>(`/api/nodes/${encodeURIComponent(id)}/inventory`),
  // nodeOverview is the admin-only read-only pull from a direct node's
  // secondary panel. The server forwards the current session cookie; a
  // separate panel database answers 503 secondary_panel_auth_failed.
  nodeOverview: (id: string): Promise<NodeOverviewResponse> =>
    request<NodeOverviewResponse>(`/api/nodes/${encodeURIComponent(id)}/overview`),
  health: () => request<Health>('/api/health'),
  entrance: () => request<EntranceInfo>('/api/security/entrance'),
  updateEntrance: (patch: { enabled?: boolean; gate_ttl?: string }) =>
    request<EntranceInfo>('/api/security/entrance', {
      method: 'PUT',
      body: JSON.stringify(patch),
    }),
  resetEntrance: () =>
    request<EntranceInfo>('/api/security/entrance/reset', { method: 'POST' }),
  terminalSession: async (cwd?: string): Promise<TerminalTicket> => {
    const path = (cwd ?? '').trim()
    const body = await request<TerminalTicket | TerminalTicketEnvelope>(
      TERMINAL_TICKET_PATH,
      { method: 'POST', ...(path ? { body: JSON.stringify({ cwd: path }) } : {}) },
    )
    const raw = body as TerminalTicketEnvelope | TerminalTicket | null
    const envelope = (raw ?? {}) as TerminalTicketEnvelope
    const ticket = envelope.data ?? (raw as TerminalTicket | null)
    if (!ticket || !ticket.ticket) {
      throw new ApiError(
        200,
        envelope.error?.code ?? 'terminal_ticket_failed',
        envelope.error?.message ?? '无法创建终端票据',
      )
    }
    // The view dials the panel's same-origin WS route; agent tickets publish
    // /v1/terminal, which is the same route mounted under /api.
    return { ...ticket, ws_path: TERMINAL_WS_PATH }
  },
}
