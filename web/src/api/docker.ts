// Docker Engine management over the node agent's fixed docker.manage tool.
// The panel never talks to docker.sock; every call here is an administrator
// session request and the node agent re-checks allowlists and typed
// confirmations.
//
// P4a: the status, container, image, network, volume and compose subsets use
// the agent's v1 surface (/api/v1/docker/status, /api/v1/containers...,
// /api/v1/images, /api/v1/networks, /api/v1/volumes, /api/v1/compose...). Those
// routes answer the v1 envelope, unwrapped by v1() below. Container terminal
// tickets ride the terminal module's POST /api/v1/terminal/tickets. Image push
// and pull use their v1 triples; build/load still use the panel's /api/docker
// routes, but their archive now arrives through /api/v1/images/uploads first, so
// only an agent inbox path crosses that call. Host provisioning is v1 too:
// GET /api/v1/docker/host reads the installer's status and
// POST /api/v1/docker/host/install starts the agent's fixed plan.

import { ApiError, notifyUnauthorized, request } from '../api'

const READ_TIMEOUT_MS = 30_000
const WRITE_TIMEOUT_MS = 120_000
const LONG_TIMEOUT_MS = 150_000
// `docker save` / `docker load` are size-proportional. The agent bounds them at
// five minutes and the panel waits that budget plus its own margin (5m30s for
// the v1 export, 5m05s for the module import), so the browser must not give up
// first: an earlier abort cancels the agent call and a retry repeats the work.
const IMAGE_IO_TIMEOUT_MS = 6 * 60_000
// The panel gives one container stats sample the agent's 30s budget plus 5s.
const STATS_TIMEOUT_MS = 40_000
// A package purge plus its rollback is the agent's worst case at 363s and the
// panel waits 370s for the answer, so the browser must outlast both.
const UNINSTALL_TIMEOUT_MS = 380_000

interface V1Error {
  code?: string
  message?: string
}

interface V1Envelope<T> {
  ok?: boolean
  data?: T
  error?: V1Error | null
}

// GET /v1/docker/status carries the full DockerStatus shape: the panel policy
// (enabled/available/reason) and the agent's runtime facts. Older agents
// answered only the runtime half, so the optional policy fields keep that
// response readable instead of hiding a working page.
interface DockerRuntimeStatus {
  enabled?: boolean
  available?: boolean
  reason_code?: string
  reason?: string
  version?: string
  api_version?: string
  containers_total: number
  containers_running: number
  images: number
  compose_projects: number
  socket?: string
  node_id?: string
}

// v1 keeps the ApiError contract: request() turns a non-2xx into the agent's
// code and message, and a 200 that carries ok:false becomes the same error
// instead of an empty payload.
async function v1<T>(path: string, init: RequestInit = {}, timeoutMs = 0): Promise<T> {
  const body = await request<V1Envelope<T>>(path, init, timeoutMs)
  if (!body || body.ok !== true || body.data === undefined) {
    // The HTTP status is already 2xx here; the agent's code is the useful part.
    throw new ApiError(200, body?.error?.code ?? 'internal', body?.error?.message ?? 'Docker 请求失败')
  }
  return body.data
}

export interface DockerStatus {
  enabled: boolean
  available: boolean
  version?: string
  api_version?: string
  containers_total: number
  containers_running: number
  images: number
  compose_projects: number
  socket?: string
  node_id?: string
  reason_code?: string
  reason?: string
}

export interface DockerPort {
  ip?: string
  private_port: number
  public_port?: number
  type: string
}

export interface DockerContainer {
  id: string
  name: string
  names?: string[]
  image: string
  image_id?: string
  command?: string
  created?: number
  state: string
  status?: string
  health?: string
  restart_count?: number
  platform?: string
  ports?: DockerPort[]
  compose_project?: string
  compose_service?: string
  compose_working_dir?: string
  compose_config_files?: string[]
  managed: boolean
  app_id?: string
  app_version?: string
}

export interface DockerContainerList {
  containers: DockerContainer[]
  count: number
  total: number
  limit?: number
  offset?: number
  has_more: boolean
}

export interface DockerMount {
  type: string
  name?: string
  source?: string
  destination: string
  mode?: string
  rw: boolean
}

// One environment variable from the safe inspect projection. The backend masks
// the value when the name or the shape looks like a credential; the mask carries
// no length information.
export interface DockerEnvVar {
  name: string
  value: string
  redacted?: boolean
  truncated?: boolean
}

export interface DockerContainerDetail extends DockerContainer {
  entrypoint?: string[]
  cmd?: string[]
  env?: DockerEnvVar[]
  restart_policy?: string
  restart_max_retry?: number
  mounts?: DockerMount[]
  networks?: string[]
  /** P10 T9: applied ceilings from HostConfig; zero means unlimited. */
  memory_limit?: number
  nano_cpus?: number
  pid?: number
  exit_code?: number
  started_at?: string
  finished_at?: string
}

export interface DockerContainerAction {
  id: string
  name?: string
  action: string
}

export interface DockerRemoveResult {
  id: string
  name: string
  removed: boolean
  removed_volumes?: boolean
}

export interface DockerLogs {
  container: string
  logs: string
  bytes: number
  truncated: boolean
}

export interface DockerStats {
  container_id: string
  name?: string
  cpu_percent: number
  memory_usage: number
  memory_limit: number
  memory_percent: number
  pids: number
  network_rx: number
  network_tx: number
  block_read: number
  block_write: number
  read_at: string
}

export interface DockerImageTagResult {
  source: string
  target: string
  id?: string
}

export interface DockerPushProgress {
  reference: string
  registry?: string
  running: boolean
  done: boolean
  failed: boolean
  canceled: boolean
  error?: string
  started_at?: number
  finished_at?: number
  phase: 'preparing' | 'pushing' | 'done'
  percent: number
  layers_total: number
  layers_done: number
  bytes_current: number
  bytes_total: number
  status?: string
}

export interface DockerImageSaveResult {
  reference: string
  name: string
  bytes: number
}

export interface DockerImageLoadResult {
  bytes: number
  loaded: string[]
  output?: string
  truncated: boolean
}

export interface DockerBuildProgress {
  tag: string
  running: boolean
  done: boolean
  failed: boolean
  canceled: boolean
  error?: string
  started_at?: number
  finished_at?: number
  output?: string
  image_id?: string
  truncated: boolean
}

export interface DockerImage {
  id: string
  repo_tags?: string[]
  repo_digests?: string[]
  created?: number
  size: number
  shared_size?: number
  containers: number
  /** P10 T11: the container names using this image (bounded, sorted). */
  used_by?: string[]
}

export interface DockerImageList {
  images: DockerImage[]
  count: number
  total: number
  limit?: number
  offset?: number
  has_more: boolean
}

export interface DockerPullProgress {
  reference: string
  running: boolean
  done: boolean
  failed: boolean
  canceled: boolean
  error?: string
  started_at?: number
  finished_at?: number
  phase: 'resolving' | 'downloading' | 'extracting' | 'done'
  percent: number
  layers_total: number
  layers_done: number
  bytes_current: number
  bytes_total: number
  status?: string
  result?: DockerPullResult
}

export interface DockerPullResult {
  reference: string
  status: string
  id?: string
  digest?: string
}

export interface DockerImageRemoveResult {
  reference: string
  deleted: string[]
}

export interface DockerPruneResult {
  deleted: string[]
  space_reclaimed: number
}

export interface DockerNetworkIPAM {
  subnet?: string
  gateway?: string
  ip_range?: string
}

export interface DockerNetwork {
  id: string
  name: string
  driver: string
  scope?: string
  internal: boolean
  attachable: boolean
  containers?: string[]
  /** P10 T6: diagnostic metadata from the daemon. */
  ipam?: DockerNetworkIPAM[]
  labels?: Record<string, string>
  created?: string
}

export interface DockerNetworkList {
  networks: DockerNetwork[]
  count: number
  total: number
  limit?: number
  offset?: number
  has_more: boolean
}

export interface DockerVolume {
  name: string
  driver: string
  mountpoint?: string
  created_at?: string
  scope?: string
  labels?: Record<string, string>
  /** P10 T7: containers mounting the volume; anonymous marks Docker-created. */
  used_by?: string[]
  anonymous?: boolean
}

export interface DockerVolumeList {
  volumes: DockerVolume[]
  count: number
  total: number
  limit?: number
  offset?: number
  has_more: boolean
}

export interface DockerVolumeRemoveResult {
  name: string
  removed: boolean
}

export interface DockerNetworkCreateResult {
  id: string
  name: string
  driver: string
  warning?: string
}

export interface DockerNetworkRemoveResult {
  id: string
  name: string
  removed: boolean
}

/** One-use ticket for a container terminal, plus where to open the socket. */
export interface DockerTerminalTicket {
  ticket: string
  ws_path: string
  expires_in: number
}

// The BFF flattens the agent's envelope; a direct agent still answers {ok,data}.
interface DockerTerminalTicketEnvelope {
  ok?: boolean
  data?: DockerTerminalTicket
  error?: V1Error | null
}

export interface DockerComposeContainer {
  id: string
  name: string
  service?: string
  state: string
  health?: string
  ports?: DockerPort[]
  managed: boolean
  app_id?: string
}

export interface DockerComposeProject {
  name: string
  services: string[]
  containers_total: number
  containers_running: number
  containers_stopped: number
  working_dir?: string
  config_files?: string[]
  containers: DockerComposeContainer[]
  /** The panel stores a compose file for this project. */
  panel_managed: boolean
  /** P11: where the project really lives: default | custom | discovered. */
  storage_source?: string
  /** P11: the default directory for this project, even when custom is used. */
  default_dir?: string
  source?: string
  /** P10 T10: earliest member creation time, unix seconds. */
  created?: number
  /**
   * P11 risk UI: risky settings the agent accepted for this project. Advisory:
   * the project is usable, but these deserve a second look.
   */
  warnings?: string[]
}

export interface DockerComposeList {
  projects: DockerComposeProject[]
  count: number
}

/**
 * P11: the canonical Docker-owned roots the agent reports for the panel's
 * compose tree. The fields are read-only; the UI displays them instead of
 * spelling an installation path.
 */
export interface DockerComposeStorage {
  docker_root: string
  data_root: string
  compose_root: string
  bind_root: string
  backup_root: string
}

export interface DockerComposeResult {
  project: string
  action: string
  started?: string[]
  stopped?: string[]
  failed?: string[]
}

/** One compose file the panel stores under its own tree. */
export interface DockerComposeFile {
  project: string
  path: string
  content: string
  size: number
  updated_at: number
  services?: string[]
  /** P10 T10: the optional .env body and where it lives. */
  env?: string
  env_path?: string
  env_bytes?: number
}

export interface DockerComposeSaveResult {
  project: string
  /** P11: the resolved project directory (default or custom). */
  project_dir?: string
  path: string
  bytes: number
  services: string[]
  /** True when the save also ran `compose up -d`; false for save-only. */
  started?: boolean
  output?: string
  /** P10 T2: compose pull succeeded before up; a failure never runs up. */
  pulled?: boolean
  /** The services a rebuild recreated. */
  recreated?: string[]
  /**
   * P11 risk UI: risky settings the agent accepted (privileged, cap_add,
   * devices, host namespaces, docker.sock, absolute binds…). The save already
   * happened; the UI shows these instead of refusing the file.
   */
  warnings?: string[]
}

/** P10 T2: one compose file backup under state/backups/docker-compose. */
export interface DockerComposeBackup {
  project: string
  path: string
  bytes: number
  files: string[]
  at?: string
}

export interface DockerComposeLogs {
  project: string
  logs: string
  bytes: number
  truncated: boolean
}

export interface DockerComposeRemoveResult {
  project: string
  removed: boolean
  removed_volumes: boolean
  output?: string
}

export type DockerContainerActionName = 'start' | 'stop' | 'restart'
/**
 * The UI names the two member actions start/stop; up/down are the agent's wire
 * verbs. Both spellings are accepted so a view can keep its own vocabulary.
 */
export type DockerComposeActionName = 'start' | 'stop' | 'up' | 'down'

/** The closed create vocabulary the backend accepts; no HostConfig passthrough. */
export interface DockerCreateRequest {
  image: string
  name?: string
  ports?: string[]
  env?: string[]
  binds?: string[]
  /** P11: optional root for relative binds; omitted means the panel default. */
  bind_root?: string
  restart?: string
  cmd?: string[]
  /** P10 T9: one existing user network; omitted means Docker's default bridge. */
  network?: string
  /** Both limits are omitted or both set; zero means unlimited. */
  memory_bytes?: number
  nano_cpus?: number
}

export interface DockerCreateResult {
  id: string
  name: string
  image: string
  started: boolean
  warning?: string
  /** P11: the effective root, the resolved bind destinations, and new dirs. */
  bind_root?: string
  resolved_binds?: string[]
  created_dirs?: string[]
}

export interface DockerRenameResult {
  id: string
  from: string
  to: string
}

/** One fixed command of the agent's install plan. */
export interface DockerInstallStep {
  title: string
  state: 'pending' | 'running' | 'done' | 'failed' | 'skipped'
  output?: string
}

export interface DockerInstallState {
  running: boolean
  started_at?: number
  finished_at?: number
  failed: boolean
  error?: string
  steps?: DockerInstallStep[]
}

/** The daemon's /system/df sample; sizes are bytes. */
export interface DockerSystemDF {
  images: number
  images_size: number
  images_reclaimable: number
  containers: number
  containers_size: number
  volumes: number
  volumes_size: number
  volumes_reclaimable: number
  build_cache: number
  build_cache_size: number
  build_cache_reclaimable: number
  total_size: number
  reclaimable: number
}

/** The daemon's own `docker info` projection, present while it answers. */
export interface DockerEngineInfo {
  version: string
  api_version: string
  storage_driver?: string
  root_dir?: string
  containers: number
  containers_running: number
  containers_paused: number
  containers_stopped: number
  images: number
  volumes: number
  networks: number
  system_df?: DockerSystemDF
  system_df_error?: string
  read_at?: string
}

export interface DockerProxyConfig {
  http_proxy?: string
  https_proxy?: string
  no_proxy?: string
}

/** The editable half of /etc/docker/daemon.json. */
export interface DockerMirrorConfig {
  registry_mirrors: string[]
  insecure_registries: string[]
  proxy?: DockerProxyConfig
}

// The daemon.json shape nests the proxy under `proxy`, but both host routes
// take it as the three flat fields dockerctl validates; a nested object would
// be dropped by the agent's JSON decoder. Keep the page's model nested and
// flatten it only on the wire.
function mirrorRequestBody(cfg: DockerMirrorConfig) {
  const { proxy, ...rest } = cfg
  return {
    ...rest,
    ...(proxy?.http_proxy ? { http_proxy: proxy.http_proxy } : {}),
    ...(proxy?.https_proxy ? { https_proxy: proxy.https_proxy } : {}),
    ...(proxy?.no_proxy ? { no_proxy: proxy.no_proxy } : {}),
  }
}

export interface DockerMirrorResult extends DockerMirrorConfig {
  daemon_config: string
  backup?: string
  restarted: boolean
  restart_skipped: boolean
  verified: boolean
  verified_mirrors?: string[]
  written_at?: string
}

/** One Docker service lifecycle call: the probe before/after and the output. */
export interface DockerServiceResult {
  action: 'start' | 'stop' | 'restart'
  service: string
  init?: string
  previous_running: boolean
  running: boolean
  verified: boolean
  output?: string
  at?: string
}

export interface DockerUninstallResult {
  keep_data: boolean
  data_removed: boolean
  cli_removed?: string[]
  packages?: string[]
  stopped_containers: number
  failed: boolean
  error?: string
  rolled_back: boolean
  installed: boolean
  steps?: DockerInstallStep[]
}

/** Host provisioning: is Docker installed, is the daemon answering. */
export interface DockerHostStatus {
  installed: boolean
  client_version?: string
  server_version?: string
  daemon_running: boolean
  socket?: string
  socket_present: boolean
  init?: string
  package_manager?: string
  compose_version?: string
  install?: DockerInstallState
  engine?: DockerEngineInfo
  engine_error?: string
  api_version?: string
  storage_driver?: string
  root_dir?: string
  containers?: number
  containers_running?: number
  images?: number
  volumes?: number
  networks?: number
  system_df?: DockerSystemDF
  system_df_error?: string
  daemon_config?: string
  daemon_config_error?: string
  mirrors?: string[]
  insecure_registries?: string[]
  proxy?: DockerProxyConfig
  service_managed?: boolean
  service_state?: 'running' | 'stopped' | 'unknown'
  can_control?: boolean
  service_name?: string
}

export interface DockerListOptions {
  q?: string
  state?: 'all' | 'running' | 'stopped'
  limit?: number
  offset?: number
}

// The agent's /v1/images, /v1/networks and /v1/volumes accept the same
// `query`/`limit`/`offset` paging contract as containers and answer total plus
// has_more. Forwarding it keeps the page bounded on hosts with hundreds of
// images, networks or volumes.
function queryFilter(options?: DockerListOptions): string {
  const query = new URLSearchParams()
  const q = options?.q?.trim()
  if (q) query.set('query', q)
  if (options?.limit) query.set('limit', String(options.limit))
  if (options?.offset) query.set('offset', String(options.offset))
  const encoded = query.toString()
  return encoded ? `?${encoded}` : ''
}

// The agent's /v1/containers names the search parameter `query`, while the
// legacy /api/docker routes use `q`. Only this switched subset differs.
function applyContainerOptions(query: URLSearchParams, options?: DockerListOptions) {
  const q = options?.q?.trim()
  if (q) query.set('query', q)
  if (options?.state && options.state !== 'all') query.set('state', options.state)
  if (options?.limit) query.set('limit', String(options.limit))
  if (options?.offset) query.set('offset', String(options.offset))
}

const ERROR_HINTS: Record<string, string> = {
  docker_disabled:
    'Docker 管理默认关闭。请管理员在 panel.yaml 设置 docker.enabled: true 并配置 docker.allowed_containers，然后重启面板',
  docker_unavailable:
    '本机 Docker daemon 不可用。确认 Docker 正在运行，且面板 agent 能访问 docker.socket',
  docker_admin_required: 'Docker 管理仅管理员可用',
  docker_root_required: 'Docker 主机操作需要 agent 以 root 运行；请以 root 启动 agent 后重试',
  docker_request_invalid: 'Docker 请求参数无效',
  docker_container_invalid: '容器名称或 ID 无效',
  docker_container_not_found: '容器不存在或已被删除',
  docker_image_invalid: '镜像引用无效',
  docker_image_not_found: '镜像不存在或已被删除',
  // The agent reuses this code for the project-name grammar AND for a rejected
  // service config (cap_add, privileged, host network…). The label must stay
  // generic; the agent's own message names the actual field.
  docker_compose_invalid: 'Compose 配置无效',
  docker_compose_not_found: '未找到该 Compose 项目',
  docker_confirm_invalid: '确认内容与目标不一致，操作已拒绝',
  permission_denied:
    'permission_denied：该容器未在 docker.allowed_containers 白名单内（或当前账号无权执行），写操作/日志/资源已拒绝。请管理员在 panel.yaml 中加入容器名后重启面板',
  docker_conflict: 'Docker 当前状态不允许这个操作，请刷新后再试',
  // P12 project bundles. The conflict code is the one the page acts on: the
  // restore 409 also carries the structured list it renders.
  docker_backup_invalid: '备份包未通过校验（格式、哈希或条目不允许）',
  docker_backup_not_found: '导入任务不存在或已过期',
  docker_backup_conflict: '目标主机存在冲突，恢复已拒绝',
  docker_backup_encrypted: '备份包需要密码，或密码不正确',
  docker_unsupported: '后端不支持这个 Docker 操作',
  docker_timeout: 'Docker 操作超时，请稍后重试',
  node_offline: '节点离线，无法访问 Docker daemon',
  docker_error: 'Docker daemon 返回了未分类错误',
  timeout: '请求超时，请检查网络或 Docker 负载',
  // The panel's own proxy failures. A 504 means the panel stopped waiting for
  // the agent, not that the agent stopped working: the operation may still be
  // running on the node, so a blind retry can run it twice.
  upstream_timeout:
    '面板等待节点 agent 超时；操作可能仍在节点上执行，请先刷新列表确认结果，再决定是否重试',
  proxy_failed: '面板转发到节点 agent 的请求失败，请稍后重试',
  agent_api_unavailable: '节点 agent API 不可用，请确认 agent 正在运行后重试',
}

export function describeDockerError(error: unknown): string {
  if (error instanceof ApiError) {
    const hint = ERROR_HINTS[error.code]
    if (hint) return `${hint}：${error.message}`
    return `${error.code}: ${error.message}`
  }
  return error instanceof Error ? error.message : String(error)
}

export function isDockerPermissionDenied(error: unknown): boolean {
  return error instanceof ApiError && error.code === 'permission_denied'
}

// Host provisioning is the agent's whole: it publishes the status and the one
// fixed install plan, and the panel only proxies the typed confirm.
export function getDockerHost(): Promise<DockerHostStatus> {
  return v1<DockerHostStatus>('/api/v1/docker/host', {}, READ_TIMEOUT_MS)
}

// POST is destructive on the agent's route (docker.host.install), so the body
// repeats `install`; a 202 with the same DockerHostStatus shape comes back and
// poll getDockerHost() for the step progress.
export function installDocker(
  confirm: string,
  mirror?: DockerMirrorConfig,
): Promise<DockerHostStatus> {
  // The optional mirror config is written by the install plan between the
  // package install and the service start, so the daemon's first start already
  // uses the registry mirror the settings page saved.
  const body = mirror ? { confirm, ...mirrorRequestBody(mirror) } : { confirm }
  return v1<DockerHostStatus>(
    '/api/v1/docker/host/install',
    { method: 'POST', body: JSON.stringify(body) },
    WRITE_TIMEOUT_MS,
  )
}

// The agent's own budget is two minutes (restart + verify) and the panel waits
// 150s for it, so the shared 120s write timeout would cut the answer off while
// the daemon is still coming back.
const HOST_MIRROR_TIMEOUT_MS = 180_000

/**
 * Saves registry mirrors and the optional proxy into /etc/docker/daemon.json.
 * PUT is docker.host.mirror (write): the agent merges the keys, backs the file
 * up, restarts Docker, verifies `docker info` and rolls back on failure. When
 * Docker is not installed yet it only writes the file and reports
 * restart_skipped, so the install plan can apply it before the service starts.
 */
export function updateDockerMirror(cfg: DockerMirrorConfig): Promise<DockerMirrorResult> {
  return v1<DockerMirrorResult>(
    '/api/v1/docker/host/mirror',
    { method: 'PUT', body: JSON.stringify(mirrorRequestBody(cfg)) },
    HOST_MIRROR_TIMEOUT_MS,
  )
}

/**
 * Starts, stops or restarts the Docker service through the agent's init-system
 * adapter. POST is docker.host.service (destructive): stopping the daemon stops
 * every container unless live-restore is enabled, so each verb has its own typed
 * phrase and the body is bound into the approval hash.
 */
export function hostService(
  action: 'start' | 'stop' | 'restart',
  confirm: string,
): Promise<DockerServiceResult> {
  return v1<DockerServiceResult>(
    '/api/v1/docker/host/service',
    { method: 'POST', body: JSON.stringify({ service_action: action, confirm }) },
    LONG_TIMEOUT_MS,
  )
}

/**
 * Removes Docker Engine: containers, service, packages, CLI and optionally
 * /var/lib/docker. POST is docker.host.uninstall (destructive); the body
 * repeats "UNINSTALL DOCKER" and binds keep_data into the approval hash.
 */
export function uninstallDocker(
  confirm: string,
  keepData: boolean,
): Promise<DockerUninstallResult> {
  return v1<DockerUninstallResult>(
    '/api/v1/docker/host/uninstall',
    { method: 'POST', body: JSON.stringify({ confirm, keep_data: keepData }) },
    UNINSTALL_TIMEOUT_MS,
  )
}

// Container and host shells share the terminal module's ticket route; the
// docker module checks the container allowlist first. The agent treats target
// as a container id or name (an empty target would be the host shell), and the
// ticket carries the ws_path the modal dials.
export async function containerTerminalTicket(
  id: string,
  shell: string,
): Promise<DockerTerminalTicket> {
  const body = await request<DockerTerminalTicket | DockerTerminalTicketEnvelope>(
    '/api/v1/terminal/tickets',
    { method: 'POST', body: JSON.stringify({ target: id, shell }) },
    WRITE_TIMEOUT_MS,
  )
  const raw = body as DockerTerminalTicketEnvelope | DockerTerminalTicket | null
  const envelope = (raw ?? {}) as DockerTerminalTicketEnvelope
  const ticket = envelope.data ?? (raw as DockerTerminalTicket | null)
  if (!ticket || !ticket.ticket) {
    throw new ApiError(
      200,
      envelope.error?.code ?? 'terminal_ticket_failed',
      envelope.error?.message ?? '无法创建容器终端票据',
    )
  }
  return {
    ticket: ticket.ticket,
    expires_in: ticket.expires_in,
    ws_path: ticket.ws_path,
  }
}

// The v1 status is the runtime half only. The page still gates on the legacy
// DockerStatus shape, so a disabled module or an unreachable daemon is rebuilt
// here from the agent's stable code instead of leaving the page blank.
export async function getDockerStatus(): Promise<DockerStatus> {
  try {
    const runtime = await v1<DockerRuntimeStatus>('/api/v1/docker/status', {}, READ_TIMEOUT_MS)
    const enabled = runtime.enabled ?? true
    return {
      enabled,
      available: runtime.available ?? enabled,
      reason_code: runtime.reason_code,
      reason: runtime.reason,
      version: runtime.version,
      api_version: runtime.api_version,
      containers_total: runtime.containers_total ?? 0,
      containers_running: runtime.containers_running ?? 0,
      images: runtime.images ?? 0,
      compose_projects: runtime.compose_projects ?? 0,
      socket: runtime.socket,
      node_id: runtime.node_id,
    }
  } catch (error) {
    if (error instanceof ApiError && error.code === 'docker_disabled') {
      return {
        ...emptyDockerStatus(),
        enabled: false,
        reason_code: error.code,
        reason: error.rawMessage,
      }
    }
    if (error instanceof ApiError && error.code === 'docker_unavailable') {
      return {
        ...emptyDockerStatus(),
        enabled: true,
        available: false,
        reason_code: error.code,
        reason: error.rawMessage,
      }
    }
    throw error
  }
}

function emptyDockerStatus(): DockerStatus {
  return {
    enabled: false,
    available: false,
    containers_total: 0,
    containers_running: 0,
    images: 0,
    compose_projects: 0,
  }
}

export function listContainers(
  all = true,
  options?: DockerListOptions,
): Promise<DockerContainerList> {
  const query = new URLSearchParams({ all: all ? '1' : '0' })
  applyContainerOptions(query, options)
  return v1<DockerContainerList>(
    `/api/v1/containers?${query.toString()}`,
    {},
    READ_TIMEOUT_MS,
  )
}

export function inspectContainer(id: string): Promise<DockerContainerDetail> {
  return v1<DockerContainerDetail>(
    `/api/v1/containers/${encodeURIComponent(id)}`,
    {},
    READ_TIMEOUT_MS,
  )
}

// Create posts the closed DockerCreateSpec to the agent's container collection;
// the agent answers 201 with the container it created and started, and the BFF
// forwards that status. The create dialog imports the same function under its
// original name, so the two exports are one implementation.
export function createDockerContainer(body: DockerCreateRequest): Promise<DockerCreateResult> {
  return v1<DockerCreateResult>(
    '/api/v1/containers',
    { method: 'POST', body: JSON.stringify(body) },
    LONG_TIMEOUT_MS,
  )
}

/** The create dialog's import name; kept so the component call does not change. */
export const createContainer = createDockerContainer

export function renameContainer(id: string, name: string): Promise<DockerRenameResult> {
  return v1<DockerRenameResult>(
    `/api/v1/containers/${encodeURIComponent(id)}/rename`,
    { method: 'POST', body: JSON.stringify({ name }) },
    WRITE_TIMEOUT_MS,
  )
}

export function runContainerAction(
  id: string,
  action: DockerContainerActionName,
): Promise<DockerContainerAction> {
  return v1<DockerContainerAction>(
    `/api/v1/containers/${encodeURIComponent(id)}/${action}`,
    { method: 'POST' },
    WRITE_TIMEOUT_MS,
  )
}

export function removeContainer(
  id: string,
  confirm: string,
  force = false,
  removeVolumes = false,
): Promise<DockerRemoveResult> {
  // The agent requires the path target and ?confirm= to name the same string,
  // and Docker accepts a container name as the target. The typed confirmation
  // is that name, so it is also the path id; an empty confirmation falls back
  // to the caller's id and the agent answers confirm_required.
  // remove_volumes becomes the Engine's ?v=1: anonymous volumes go with the
  // container, named volumes always survive.
  const target = confirm.trim() || id
  const query = new URLSearchParams({ confirm: target })
  if (force) query.set('force', '1')
  if (removeVolumes) query.set('remove_volumes', '1')
  return v1<DockerRemoveResult>(
    `/api/v1/containers/${encodeURIComponent(target)}?${query.toString()}`,
    { method: 'DELETE' },
    LONG_TIMEOUT_MS,
  )
}

export function getContainerLogs(id: string, tail = 200, timestamps = false): Promise<DockerLogs> {
  const query = new URLSearchParams({ tail: String(tail), timestamps: timestamps ? '1' : '0' })
  return v1<DockerLogs>(
    `/api/v1/containers/${encodeURIComponent(id)}/logs?${query.toString()}`,
    {},
    WRITE_TIMEOUT_MS,
  )
}

/**
 * The follow stream URL. It is consumed by fetch (not EventSource) so the view
 * sees a 404/405 from an older backend and can fall back to the snapshot
 * instead of retrying a missing route forever. tail=0 means "no history, live
 * only". since is the daemon RFC3339Nano timestamp of the last rendered line:
 * with a cursor the agent replays from that point (and drops tail=0, because
 * Docker treats an explicit tail of 0 as "skip history"). The client must ask
 * timestamps=1 to get a cursor; the view hides the prefix when the operator
 * turned timestamps off.
 */
export function containerLogsStreamUrl(
  id: string,
  options: {
    tail?: number
    timestamps?: boolean
    follow?: boolean
    since?: string
  } = {},
): string {
  const query = new URLSearchParams({
    tail: String(options.tail ?? 200),
    timestamps: options.timestamps ? '1' : '0',
    follow: options.follow === false ? '0' : '1',
  })
  if (options.since) query.set('since', options.since)
  return `/api/v1/containers/${encodeURIComponent(id)}/logs/stream?${query.toString()}`
}

/**
 * One container's sample. `refresh` asks the agent to bypass its 60s sample
 * cache, which is what the stats dialog's 刷新 button needs; without it the
 * answer is the same cached snapshot for up to a minute.
 */
export function getContainerStats(id: string, refresh = false): Promise<DockerStats> {
  const query = refresh ? '?refresh=1' : ''
  return v1<DockerStats>(
    `/api/v1/containers/${encodeURIComponent(id)}/stats${query}`,
    {},
    STATS_TIMEOUT_MS,
  )
}

// P4a: the image subset reads and writes through the agent's v1 surface
// (/api/v1/images...). The agent owns the daemon, so the panel only proxies and
// the typed confirmations still travel in ?confirm=. Build, load and push stay
// on the legacy /api/docker routes below until their v1 surface lands.
export function listDockerImages(options?: DockerListOptions): Promise<DockerImageList> {
  return v1<DockerImageList>(
    `/api/v1/images${queryFilter(options)}`,
    {},
    READ_TIMEOUT_MS,
  )
}

/** Pulls one image synchronously; the agent bounds the wait at its request timeout. */
export function pullDockerImage(reference: string): Promise<DockerPullResult> {
  return v1<DockerPullResult>(
    '/api/v1/images/pull',
    { method: 'POST', body: JSON.stringify({ reference }) },
    LONG_TIMEOUT_MS,
  )
}

export function removeDockerImage(
  reference: string,
  confirm: string,
  force = false,
): Promise<DockerImageRemoveResult> {
  // The agent requires the path reference and ?confirm= to name the same string
  // and resolves that reference itself. A repository name may contain "/", so
  // encodeURIComponent makes it the single %2F segment the BFF accepts.
  const target = confirm.trim() || reference
  const query = new URLSearchParams({ confirm: target })
  if (force) query.set('force', '1')
  return v1<DockerImageRemoveResult>(
    `/api/v1/images/${encodeURIComponent(target)}?${query.toString()}`,
    { method: 'DELETE' },
    LONG_TIMEOUT_MS,
  )
}

export function pruneDockerImages(all = false): Promise<DockerPruneResult> {
  // Prune has no single target, so its confirmation is the fixed literal. The
  // backend prunes dangling images only: all=1 is the agent's docker_unsupported.
  const query = new URLSearchParams({ confirm: 'prune', all: all ? '1' : '0' })
  return v1<DockerPruneResult>(
    `/api/v1/images/prune?${query.toString()}`,
    { method: 'POST' },
    LONG_TIMEOUT_MS,
  )
}

// Bulk cleanup routes added for daily maintenance. Every one is a destructive
// POST whose confirmation is the fixed literal `prune`; the result is the same
// DockerPruneResult shape as the image prune.
function postPrune(path: string, all = false): Promise<DockerPruneResult> {
  const query = new URLSearchParams({ confirm: 'prune' })
  if (all) query.set('all', '1')
  return v1<DockerPruneResult>(
    `${path}?${query.toString()}`,
    { method: 'POST' },
    LONG_TIMEOUT_MS,
  )
}

/** Removes stopped containers only; running ones are never touched. */
export function pruneDockerContainers(): Promise<DockerPruneResult> {
  return postPrune('/api/v1/containers/prune')
}

/** Removes unused anonymous volumes; all=true also removes unused named volumes. */
export function pruneDockerVolumes(all = false): Promise<DockerPruneResult> {
  return postPrune('/api/v1/volumes/prune', all)
}

/** Removes networks no container is attached to; Docker's built-ins survive. */
export function pruneDockerNetworks(): Promise<DockerPruneResult> {
  return postPrune('/api/v1/networks/prune')
}

/** Removes unused build cache; reclaimed space is the useful result. */
export function pruneDockerBuildCache(): Promise<DockerPruneResult> {
  return postPrune('/api/v1/build-cache/prune')
}

// Pull progress uses the agent's async v1 triple. POST
// /api/v1/images/pull/start starts one pull and answers 202 with its first
// DockerPullProgress; status is a read and cancel is docker.image.pull.cancel
// (write). The synchronous POST /api/v1/images/pull remains for AI tools that
// can wait for the final result. The composable and existing callers keep the
// original startImagePull/getImagePullStatus/cancelImagePull names.
/** Starts a pull on the agent; poll getDockerPullStatus() for progress. */
export function startDockerPull(reference: string): Promise<DockerPullProgress> {
  return v1<DockerPullProgress>(
    '/api/v1/images/pull/start',
    { method: 'POST', body: JSON.stringify({ reference }) },
    WRITE_TIMEOUT_MS,
  )
}

export function getDockerPullStatus(): Promise<DockerPullProgress> {
  return v1<DockerPullProgress>('/api/v1/images/pull/status', {}, READ_TIMEOUT_MS)
}

export function cancelDockerPull(): Promise<DockerPullProgress> {
  return v1<DockerPullProgress>(
    '/api/v1/images/pull/cancel',
    { method: 'POST' },
    WRITE_TIMEOUT_MS,
  )
}

/** The pull composable's import names; one implementation, v1 transport. */
export const startImagePull = startDockerPull
export const getImagePullStatus = getDockerPullStatus
export const cancelImagePull = cancelDockerPull

// Tagging now uses the agent's v1 route: POST /api/v1/images/tag with the
// {source,target} body is docker.image (write), and the agent validates both
// references before it touches the daemon. Push follows below on its own v1
// triple; build/load remain on the legacy /api/docker paths.
export function tagDockerImage(
  source: string,
  target: string,
): Promise<DockerImageTagResult> {
  return v1<DockerImageTagResult>(
    '/api/v1/images/tag',
    { method: 'POST', body: JSON.stringify({ source, target }) },
    WRITE_TIMEOUT_MS,
  )
}

/** The image row menu's import name; one implementation, v1 transport. */
export const tagImage = tagDockerImage

// P4a: networks and volumes read and write through the agent's v1 surface.
// Create is POST /api/v1/networks and POST /api/v1/volumes; a removal repeats
// the typed target in ?confirm= and, for a volume, may set force=1.
export function listDockerNetworks(options?: DockerListOptions): Promise<DockerNetworkList> {
  return v1<DockerNetworkList>(
    `/api/v1/networks${queryFilter(options)}`,
    {},
    READ_TIMEOUT_MS,
  )
}

// Push uses the agent's v1 triple. POST /api/v1/images/push starts one upload
// and answers 202 with its first DockerPushProgress; status is a read and
// cancel is docker.image.push.cancel (write). The credential appears only in
// the start body: the response and polled progress never carry it.
export function pushDockerImage(
  reference: string,
  username = '',
  password = '',
  registryId = '',
): Promise<DockerPushProgress> {
  // A saved registry sends only its id: the panel injects the credential before
  // the request reaches the agent, and the browser never held the password.
  const body = registryId
    ? { reference, registry_id: registryId }
    : { reference, username, password }
  return v1<DockerPushProgress>(
    '/api/v1/images/push',
    { method: 'POST', body: JSON.stringify(body) },
    WRITE_TIMEOUT_MS,
  )
}

/** The image row menu's import name; one implementation, v1 transport. */
export const pushImage = pushDockerImage

export function getDockerPushStatus(): Promise<DockerPushProgress> {
  return v1<DockerPushProgress>('/api/v1/images/push/status', {}, READ_TIMEOUT_MS)
}

/** The image row menu's import name; one implementation, v1 transport. */
export const getPushStatus = getDockerPushStatus

export function cancelDockerPush(): Promise<DockerPushProgress> {
  return v1<DockerPushProgress>(
    '/api/v1/images/push/cancel',
    { method: 'POST' },
    WRITE_TIMEOUT_MS,
  )
}

/** The image row menu's import name; one implementation, v1 transport. */
export const cancelPush = cancelDockerPush

// Saving runs on the agent's v1 route: POST /api/v1/images/save is
// docker.image (write), and the answer names the downloaded tar but never the
// node's local export path.
export function saveDockerImage(reference: string): Promise<DockerImageSaveResult> {
  return v1<DockerImageSaveResult>(
    '/api/v1/images/save',
    { method: 'POST', body: JSON.stringify({ reference }) },
    IMAGE_IO_TIMEOUT_MS,
  )
}

/** The image row menu's import name; one implementation, v1 transport. */
export const saveImage = saveDockerImage

/** Download URL for a tar the agent exported. */
export function dockerImageExportURL(name: string): string {
  return `/api/v1/images/exports/${encodeURIComponent(name)}/download`
}

/** The image row menu's import name; one implementation, v1 transport. */
export const imageExportUrl = dockerImageExportURL

// The archive is uploaded to the agent first; only the returned inbox path
// travels to build/load. The panel never stages the bytes, so these two calls
// carry metadata rather than a multipart body.
export function loadImage(path: string): Promise<DockerImageLoadResult> {
  return request<DockerImageLoadResult>(
    '/api/docker/images/load',
    {
      method: 'POST',
      body: JSON.stringify({ path }),
      headers: { 'Content-Type': 'application/json' },
    },
    IMAGE_IO_TIMEOUT_MS,
  )
}

export function buildImage(
  path: string,
  tag: string,
  dockerfile: string,
): Promise<DockerBuildProgress> {
  const query = new URLSearchParams({ tag, dockerfile })
  return request<DockerBuildProgress>(
    `/api/docker/images/build?${query.toString()}`,
    {
      method: 'POST',
      body: JSON.stringify({ path }),
      headers: { 'Content-Type': 'application/json' },
    },
    LONG_TIMEOUT_MS,
  )
}

// --- chunked image archive upload (/api/v1/images/uploads) -----------------
// init binds kind/filename/size and mints docker.image.upload; ordered 8 MiB
// chunks stream straight to the agent's inbox; complete returns the absolute
// agent path build/load must name. Nothing here reads the whole file.

export type DockerImageUploadKind = 'build' | 'load'

export interface DockerImageUploadResult {
  upload_id: string
  kind: DockerImageUploadKind
  path: string
  filename: string
  size: number
  sha256: string
}

interface V1ImageUploadInit {
  upload_id: string
  upload_url: string
  kind: DockerImageUploadKind
  filename: string
  size: number
  chunk_size: number
  chunks: number
  max_bytes: number
  expires_at: string
}

function unwrapImageUpload<T>(res: V1Envelope<T>, fallback: string): T {
  if (!res || res.ok !== true || res.data === undefined) {
    throw new ApiError(200, res?.error?.code ?? 'internal', res?.error?.message ?? fallback)
  }
  return res.data
}

function uploadCancelled(): ApiError {
  return new ApiError(0, 'upload_canceled', '上传已取消')
}

function idempotencyKey(): string {
  const cryptoObj = globalThis.crypto as Crypto | undefined
  if (cryptoObj && typeof cryptoObj.randomUUID === 'function') {
    return cryptoObj.randomUUID()
  }
  return `upload-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`
}

// uploadImageArchive runs init -> ordered chunks -> complete. A chunk retry is
// safe: the agent compares a repeated index with the bytes it already holds,
// so a lost answer is not a lost upload.
export async function uploadImageArchive(
  kind: DockerImageUploadKind,
  file: File,
  onProgress?: (percent: number) => void,
  signal?: AbortSignal,
): Promise<DockerImageUploadResult> {
  if (file.size <= 0) throw new ApiError(0, 'args_invalid', '镜像归档为空')
  let init: V1ImageUploadInit
  try {
    const res = await request<V1Envelope<V1ImageUploadInit>>(
      '/api/v1/images/uploads',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'Idempotency-Key': idempotencyKey() },
        body: JSON.stringify({ kind, filename: file.name, size: file.size }),
        signal,
      },
      LONG_TIMEOUT_MS,
    )
    init = unwrapImageUpload(res, '开始镜像上传失败')
  } catch (error) {
    if (signal?.aborted) throw uploadCancelled()
    throw error
  }
  try {
    for (let index = 0; index < init.chunks; index += 1) {
      if (signal?.aborted) throw uploadCancelled()
      const start = index * init.chunk_size
      const end = Math.min(start + init.chunk_size, file.size)
      await putUploadChunk(
        `/api/v1/images/uploads/${encodeURIComponent(init.upload_id)}/chunks/${index}`,
        file.slice(start, end),
        (loaded) => {
          if (!onProgress || file.size <= 0) return
          onProgress(Math.min(99, Math.round(((start + loaded) / file.size) * 100)))
        },
        signal,
      )
    }
    const done = await request<V1Envelope<DockerImageUploadResult>>(
      `/api/v1/images/uploads/${encodeURIComponent(init.upload_id)}/complete`,
      { method: 'POST', signal },
      LONG_TIMEOUT_MS,
    )
    const out = unwrapImageUpload(done, '提交镜像上传失败')
    onProgress?.(100)
    return out
  } catch (error) {
    void cancelImageUpload(init.upload_id)
    if (signal?.aborted) throw uploadCancelled()
    throw error
  }
}

// putUploadChunk is the shared ordered-chunk transport of both upload
// surfaces: image archives (/api/v1/images/uploads) and project bundles
// (/api/v1/docker/backups/imports). It takes the whole chunk URL because the
// two namespaces are different; the retry and abort rules are identical.
async function putUploadChunk(
  url: string,
  blob: Blob,
  onProgress: (loaded: number) => void,
  signal?: AbortSignal,
): Promise<void> {
  for (let attempt = 0; ; attempt += 1) {
    try {
      await putUploadChunkOnce(url, blob, onProgress, signal)
      return
    } catch (error) {
      if (signal?.aborted || attempt >= 2 || !retryableUpload(error)) throw error
      await new Promise((resolve) => setTimeout(resolve, 300 * (attempt + 1)))
    }
  }
}

function putUploadChunkOnce(
  url: string,
  blob: Blob,
  onProgress: (loaded: number) => void,
  signal?: AbortSignal,
): Promise<void> {
  return new Promise<void>((resolve, reject) => {
    if (signal?.aborted) {
      reject(uploadCancelled())
      return
    }
    const xhr = new XMLHttpRequest()
    xhr.open('PUT', url)
    xhr.withCredentials = true
    xhr.setRequestHeader('Content-Type', 'application/octet-stream')
    const onAbort = () => xhr.abort()
    signal?.addEventListener('abort', onAbort, { once: true })
    const cleanup = () => signal?.removeEventListener('abort', onAbort)
    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable) onProgress(event.loaded)
    }
    xhr.onabort = () => {
      cleanup()
      reject(uploadCancelled())
    }
    xhr.onerror = () => {
      cleanup()
      reject(new ApiError(0, 'network_error', '上传连接中断'))
    }
    xhr.onload = () => {
      cleanup()
      if (xhr.status === 401) {
        notifyUnauthorized()
        reject(new ApiError(401, 'unauthenticated', 'login required'))
        return
      }
      let body: V1Envelope<unknown> | null = null
      try {
        body = JSON.parse(xhr.responseText) as V1Envelope<unknown>
      } catch {
        body = null
      }
      if (xhr.status >= 200 && xhr.status < 300 && body?.ok) {
        resolve()
        return
      }
      reject(
        new ApiError(
          xhr.status,
          body?.error?.code ?? 'internal',
          body?.error?.message ?? `上传分片失败（HTTP ${xhr.status}）`,
        ),
      )
    }
    xhr.send(blob)
  })
}

function cancelImageUpload(uploadID: string): Promise<void> {
  return request<V1Envelope<unknown>>(
    `/api/v1/images/uploads/${encodeURIComponent(uploadID)}`,
    { method: 'DELETE' },
    WRITE_TIMEOUT_MS,
  )
    .then(() => undefined)
    .catch(() => undefined)
}

function retryableUpload(error: unknown): boolean {
  return error instanceof ApiError && (error.status === 0 || error.status >= 500)
}

export function getBuildStatus(): Promise<DockerBuildProgress> {
  return request<DockerBuildProgress>('/api/docker/images/build/status', {}, READ_TIMEOUT_MS)
}

export function cancelBuild(): Promise<DockerBuildProgress> {
  return request<DockerBuildProgress>(
    '/api/docker/images/build/cancel',
    { method: 'POST' },
    WRITE_TIMEOUT_MS,
  )
}

// P4a: the volume list and writes are proxied through the agent's v1 surface.
export function listDockerVolumes(options?: DockerListOptions): Promise<DockerVolumeList> {
  return v1<DockerVolumeList>(
    `/api/v1/volumes${queryFilter(options)}`,
    {},
    READ_TIMEOUT_MS,
  )
}

export function createVolume(name: string): Promise<DockerVolume> {
  return v1<DockerVolume>(
    '/api/v1/volumes',
    { method: 'POST', body: JSON.stringify({ name }) },
    WRITE_TIMEOUT_MS,
  )
}

export function removeVolume(
  name: string,
  confirm: string,
  force = false,
): Promise<DockerVolumeRemoveResult> {
  // The agent compares the path volume name and ?confirm=; the typed name is
  // the confirmation, so a wrong value is the agent's 422.
  const query = new URLSearchParams({ confirm })
  if (force) query.set('force', '1')
  return v1<DockerVolumeRemoveResult>(
    `/api/v1/volumes/${encodeURIComponent(name)}?${query.toString()}`,
    { method: 'DELETE' },
    LONG_TIMEOUT_MS,
  )
}

export function createNetwork(name: string, driver = ''): Promise<DockerNetworkCreateResult> {
  return v1<DockerNetworkCreateResult>(
    '/api/v1/networks',
    { method: 'POST', body: JSON.stringify({ name, driver }) },
    WRITE_TIMEOUT_MS,
  )
}

export function removeNetwork(id: string, confirm: string): Promise<DockerNetworkRemoveResult> {
  // The path may carry the network id while the typed confirmation is its
  // name; the agent resolves the id and compares both.
  const query = new URLSearchParams({ confirm })
  return v1<DockerNetworkRemoveResult>(
    `/api/v1/networks/${encodeURIComponent(id)}?${query.toString()}`,
    { method: 'DELETE' },
    LONG_TIMEOUT_MS,
  )
}

// P4a: the compose subset reads and writes through the agent's v1 surface
// (/api/v1/compose...). The project travels in the path, the document in a
// {"yaml"} body, and down's typed confirmation in ?confirm=, where the approval
// hash binds it. save and apply are docker.compose (write); down is
// docker.compose.down and remove is docker.compose.remove (both destructive);
// down is the member stop while remove deletes the project and its stored file.
export function listComposeProjects(): Promise<DockerComposeList> {
  return v1<DockerComposeList>('/api/v1/compose', {}, READ_TIMEOUT_MS)
}

/** P11: the agent's canonical Docker/Compose storage roots (read-only). */
export function getDockerComposeStorage(): Promise<DockerComposeStorage> {
  return v1<DockerComposeStorage>('/api/v1/compose/storage', {}, READ_TIMEOUT_MS)
}

/**
 * The plan's shorter name. The backend publishes only
 * GET /api/v1/compose/storage today (there is no /api/v1/docker/storage), so
 * this is deliberately an alias rather than a second, missing route.
 */
export const getDockerStorage = getDockerComposeStorage

export function getComposeFile(project: string): Promise<DockerComposeFile> {
  return v1<DockerComposeFile>(
    `/api/v1/compose/${encodeURIComponent(project)}/file`,
    {},
    READ_TIMEOUT_MS,
  )
}

/**
 * Saves the document. `up` defaults to true for backward compatibility: the
 * agent then runs `compose up -d`. The editor's save-only button sends false,
 * which writes the file without starting or recreating anything.
 *
 * P11 opts stay optional: without them the body is exactly the old
 * {yaml, up, env}. A custom project directory travels as `project_dir`; `pull`
 * asks the agent to run `compose pull` before `up` (a pull failure never runs
 * up).
 */
export function saveCompose(
  project: string,
  yaml: string,
  up = true,
  env = '',
  opts?: { projectDir?: string; pull?: boolean },
): Promise<DockerComposeSaveResult> {
  // An empty env means "keep the stored .env": the editor loads the current
  // body, so a blank field is not permission to erase secrets.
  const body: Record<string, unknown> = { yaml, up, env }
  if (opts?.projectDir) body.project_dir = opts.projectDir
  if (opts?.pull) body.pull = true
  return v1<DockerComposeSaveResult>(
    `/api/v1/compose/${encodeURIComponent(project)}`,
    { method: 'PUT', body: JSON.stringify(body) },
    LONG_TIMEOUT_MS,
  )
}

/** Starts a stored project's file without rewriting it. */
export function applyCompose(project: string): Promise<DockerComposeSaveResult> {
  return v1<DockerComposeSaveResult>(
    `/api/v1/compose/${encodeURIComponent(project)}/apply`,
    { method: 'POST', body: '{}' },
    LONG_TIMEOUT_MS,
  )
}

export function composeLogs(project: string, tail = 200): Promise<DockerComposeLogs> {
  const query = new URLSearchParams({ tail: String(tail) })
  return v1<DockerComposeLogs>(
    `/api/v1/compose/${encodeURIComponent(project)}/logs?${query.toString()}`,
    {},
    WRITE_TIMEOUT_MS,
  )
}

/**
 * Removes the project: `compose down --remove-orphans` plus the stored file.
 * Volumes survive unless removeVolumes is set, because the data is usually the
 * point of the project. The typed name and the volume switch travel in the
 * query, which the agent's approval hash and confirm gate both cover; the v1
 * /down verb is composeAction's member stop and is a different action.
 */
export function removeCompose(
  project: string,
  confirm: string,
  removeVolumes = false,
): Promise<DockerComposeRemoveResult> {
  const query = new URLSearchParams({ confirm })
  if (removeVolumes) query.set('remove_volumes', '1')
  return v1<DockerComposeRemoveResult>(
    `/api/v1/compose/${encodeURIComponent(project)}?${query.toString()}`,
    { method: 'DELETE' },
    LONG_TIMEOUT_MS,
  )
}

// Member start/stop goes through v1: start/up is compose.up (write) and
// stop/down is compose.down (destructive), both project-wide. The typed
// confirmation stays in ?confirm=, which the approval hash and the agent's §4.7
// gate both cover. Any other action is refused here instead of being sent to a
// route that cannot mean it.
const composeVerbs: Record<DockerComposeActionName, 'up' | 'down'> = {
  start: 'up',
  up: 'up',
  stop: 'down',
  down: 'down',
}

/**
 * One route, two answer shapes. A project with member containers answers the
 * member list (started / stopped / failed names). When a panel-managed project
 * has none, the agent's up applies the stored file instead and answers the
 * save shape (services plus started as a boolean), and down answers an empty
 * member result.
 */
export type DockerComposeActionResult = DockerComposeResult | DockerComposeSaveResult

export function composeAction(
  project: string,
  action: DockerComposeActionName,
  confirm: string,
): Promise<DockerComposeActionResult> {
  const verb = composeVerbs[action]
  if (!verb) {
    return Promise.reject(new Error(`不支持的 Compose 操作：${String(action)}`))
  }
  const query = new URLSearchParams({ confirm })
  return v1<DockerComposeActionResult>(
    `/api/v1/compose/${encodeURIComponent(project)}/${verb}?${query.toString()}`,
    { method: 'POST' },
    LONG_TIMEOUT_MS,
  )
}

// P10 T2: the four stack-update verbs. Pull and rebuild take the project as
// their typed confirmation; restart and backup need none. All four are writes
// (rebuild is destructive on the agent's route) and reuse the panel's compose
// proxy, so docker.enabled and the admin session still gate them.
//
// Pull and rebuild are the slowest compose paths: the agent bounds them at six
// minutes and the panel waits 6m05s, so the browser has to outlast that. The
// shared 150s would abort a real multi-GB image pull while the agent keeps
// pulling and starting the stack, and the operator would only see a timeout.
const COMPOSE_UPDATE_TIMEOUT_MS = 370_000

export function pullComposeProject(project: string): Promise<DockerComposeSaveResult> {
  return v1<DockerComposeSaveResult>(
    `/api/v1/compose/${encodeURIComponent(project)}/pull`,
    { method: 'POST' },
    COMPOSE_UPDATE_TIMEOUT_MS,
  )
}

export function rebuildComposeProject(
  project: string,
  confirm: string,
): Promise<DockerComposeSaveResult> {
  const query = new URLSearchParams({ confirm })
  return v1<DockerComposeSaveResult>(
    `/api/v1/compose/${encodeURIComponent(project)}/rebuild?${query.toString()}`,
    { method: 'POST' },
    COMPOSE_UPDATE_TIMEOUT_MS,
  )
}

export function restartComposeProject(project: string): Promise<DockerComposeSaveResult> {
  return v1<DockerComposeSaveResult>(
    `/api/v1/compose/${encodeURIComponent(project)}/restart`,
    { method: 'POST' },
    WRITE_TIMEOUT_MS,
  )
}

export function backupComposeProject(project: string): Promise<DockerComposeBackup> {
  return v1<DockerComposeBackup>(
    `/api/v1/compose/${encodeURIComponent(project)}/backup`,
    { method: 'POST' },
    WRITE_TIMEOUT_MS,
  )
}

// --- P12 project backup bundles (/api/v1/docker/backups) --------------------
//
// A project bundle is one whole compose stack: manifest.json, the compose-side
// files, `docker save` tars, local named-volume tars and the project-relative
// binds. The manifest is the contract — every byte in the archive has a
// SHA256 there, and everything the exporter could not carry (absolute binds,
// plugin volumes, build-only services) is named in `unsupported` instead of
// being silently dropped.
//
// The export body is optional: an empty password keeps the plain `.tar.gz`,
// and `stop` defaults to true so the bundle is a consistent snapshot (the agent
// stops only this project, exports, then starts it again). The archive is named
// `.tar.gz.enc` when a password was supplied, and `encrypted` says so without
// the client parsing the suffix.
//
// The restore request is additive: port overrides move a published host port of
// the *restored* compose file (the archive is never touched), and uid/gid (plus
// the per-target lists) change the owner of newly restored bind/volume data.
// Every field is optional; an empty body restores exactly what the manifest says.

// An export loads every image and packs every volume, so the agent bounds it at
// 30 minutes and the BFF waits 30m30s. There is no progress stream: the dialog
// can only say "running", never a percentage.
const BACKUP_TIMEOUT_MS = 31 * 60_000

export interface DockerBackupSource {
  hostname: string
  panel_version?: string
  docker_version?: string
  arch: string
}

export interface DockerBackupFile {
  path: string
  sha256: string
  bytes: number
}

/** One deduplicated image tar; `refs` keeps every tag that resolved to it. */
export interface DockerBackupImage {
  ref: string
  refs?: string[]
  id: string
  digest?: string
  platform?: string
  archive: string
  sha256: string
  bytes: number
}

export interface DockerBackupVolume {
  name: string
  driver: string
  archive: string
  sha256: string
  bytes: number
}

/** `source` is the compose spelling ("./data"); `archive` is the bundle prefix. */
export interface DockerBackupBind {
  source: string
  archive: string
  mode: string
  uid: number
  gid: number
  sha256: string
  bytes: number
  files: number
}

export interface DockerBackupManifest {
  format: string
  created_at: string
  source: DockerBackupSource
  project: string
  project_dir: string
  services: string[]
  files: DockerBackupFile[]
  images: DockerBackupImage[]
  volumes: DockerBackupVolume[]
  binds: DockerBackupBind[]
  compose_sha256: string
  // True when the exporter kept this compose project stopped while it read the
  // volumes and binds (or found nothing running). An online export leaves it
  // false and adds a warning, because the data may then be inconsistent.
  consistent: boolean
  // Empty or "project" is a compose project's own bundle; "container" marks one
  // synthesized from a single container's inspect. `container_name` is the
  // original container name, which the generated compose recreates.
  kind?: string
  container_name?: string
  warnings?: string[]
  unsupported?: string[]
}

export interface DockerBackupExportResult {
  project: string
  name: string
  bytes: number
  sha256: string
  // True when `name` ends in `.tar.gz.enc`, so the page never parses the suffix.
  encrypted: boolean
  manifest: DockerBackupManifest
}

/**
 * The container export answer. It mirrors the project result except for the
 * target: `container` is the resolved name (an export requested by id answers
 * the name), and it is both the archive directory and the download segment.
 */
export interface DockerContainerBackupExportResult {
  container: string
  name: string
  bytes: number
  sha256: string
  encrypted: boolean
  manifest: DockerBackupManifest
}

export type DockerBackupImportState =
  | 'open'
  | 'ready'
  | 'restoring'
  | 'done'
  | 'failed'
  | 'cancelled'

export type DockerBackupVolumePolicy = 'reject' | 'skip'

/** Kind is project, volume, bind, image, port or arch; a page must not guess. */
export interface DockerBackupConflict {
  kind: string
  name: string
  detail: string
  // A port conflict carries the mappings it found busy, so a port override can
  // be built without parsing `detail` (or the name's address:port/proto).
  ports?: DockerBackupPortMapping[]
}

/**
 * One published host port as the bundle writes it: the compose file and service
 * that publish it, the bind address, both port sides (a range stays one
 * mapping), and the compose spelling. Reported by the preflight and by the
 * restore answer.
 */
export interface DockerBackupPortMapping {
  file: string
  service: string
  host: string
  port: number
  proto: string
  container?: string
  raw?: string
}

/**
 * One host-port rewrite of the restored compose file. `old` names the mapping
 * (host port, optionally `host:container`, optionally `/tcp` or `/udp`) and
 * `new` is the replacement. Only the host side changes, and a range's new side
 * must keep its length.
 */
export interface DockerBackupPortOverride {
  file?: string
  service?: string
  old: string
  new: string
}

/**
 * The owner of one bind or volume. A missing uid or gid keeps the value the
 * restore would otherwise use. `name` is the manifest's bind source ("./data")
 * or the manifest's volume name.
 */
export interface DockerBackupPathOwnership {
  name: string
  uid?: number
  gid?: number
}

/** One applied rewrite: the mapping, and the host token before and after. */
export interface DockerBackupRestorePort {
  file: string
  service: string
  host: string
  proto: string
  container?: string
  old: string
  new: string
}

/**
 * The ownership applied to one restored bind or volume. `source` is manifest
 * (the bundle's own value), global (the request's uid/gid) or bind_ownership /
 * volume_ownership; `files` counts the entries whose owner this run changed.
 */
export interface DockerBackupRestoreOwnership {
  kind: string
  name: string
  source: string
  uid?: number
  gid?: number
  files?: number
}

export interface DockerBackupRestoreObject {
  name: string
  action: string
  detail?: string
}

export interface DockerBackupRestoreResult {
  import_id: string
  project: string
  project_dir: string
  started: boolean
  images?: DockerBackupRestoreObject[]
  volumes?: DockerBackupRestoreObject[]
  binds?: DockerBackupRestoreObject[]
  files?: string[]
  // The bundle's own port set before overrides, so a refused preflight still
  // says what the archive publishes.
  published_ports?: DockerBackupPortMapping[]
  // The rewrites this run actually wrote.
  port_changes?: DockerBackupRestorePort[]
  ownership?: DockerBackupRestoreOwnership[]
  conflicts?: DockerBackupConflict[]
  warnings?: string[]
  unsupported?: string[]
  rolled_back: boolean
  rollback_errors?: string[]
}

export interface DockerBackupImportStatus {
  import_id: string
  state: DockerBackupImportState
  filename: string
  size: number
  received: number
  sha256?: string
  encrypted: boolean
  // Present only after the agent validated the archive.
  manifest?: DockerBackupManifest
  // The last preflight result; a refused restore answers here as well as in
  // its own 409 body.
  conflicts?: DockerBackupConflict[]
  restore?: DockerBackupRestoreResult
  error?: string
  created_at: string
  expires_at: string
}

export interface DockerBackupRestoreRequest {
  project?: string
  start: boolean
  volume_policy?: DockerBackupVolumePolicy
  port_overrides?: DockerBackupPortOverride[]
  uid?: number
  gid?: number
  bind_ownership?: DockerBackupPathOwnership[]
  volume_ownership?: DockerBackupPathOwnership[]
}

/** The optional export body; an empty object restores the old defaults. */
export interface DockerBackupExportOptions {
  /** Empty keeps the plain `.tar.gz`; non-empty wraps it as `.tar.gz.enc`. */
  password?: string
  /** Default true: stop this project (or container), export, then start it again. */
  stop?: boolean
}

/** The 201 answer of the import init; `upload_url` is the agent-side path. */
export interface DockerBackupImportSession {
  import_id: string
  upload_url: string
  filename: string
  size: number
  chunk_size: number
  chunks: number
  max_bytes: number
  expires_at: string
}

function unwrapBackup<T>(res: V1Envelope<T> | null, fallback: string): T {
  if (!res || res.ok !== true || res.data === undefined) {
    throw new ApiError(200, res?.error?.code ?? 'internal', res?.error?.message ?? fallback)
  }
  return res.data
}

/**
 * POST /api/v1/docker/backups/projects/{project}/export (docker.backup, write).
 * The project directory is resolved by the agent; the panel never sends a path.
 * The body is always present and always names `stop`, because the default
 * (true) is the one that produces a consistent bundle. An empty password is
 * omitted rather than sent as `""`: both mean a plaintext archive, and the
 * agent's request body is capped at 8 KiB.
 *
 * The password exists only in this request and the agent's memory: it is not
 * written into the archive, the manifest, the result or the audit log.
 */
export function exportProjectBundle(
  project: string,
  options: DockerBackupExportOptions = {},
): Promise<DockerBackupExportResult> {
  const body: Record<string, unknown> = { stop: options.stop ?? true }
  if (options.password) body.password = options.password
  return v1<DockerBackupExportResult>(
    `/api/v1/docker/backups/projects/${encodeURIComponent(project)}/export`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    },
    BACKUP_TIMEOUT_MS,
  )
}

/**
 * The archive is streamed by the BFF (Range and HEAD included) and needs no
 * token beyond the session cookie, so a plain link is the whole download.
 */
export function projectBundleDownloadUrl(project: string, name: string): string {
  return `/api/v1/docker/backups/projects/${encodeURIComponent(project)}/archives/${encodeURIComponent(name)}/download`
}

/**
 * POST /api/v1/docker/backups/containers/{container}/export (docker.backup,
 * write). A standalone container has no project directory: the agent inspects
 * it, synthesizes a compose project and reuses the project export pipeline, so
 * the archive is the same `saopanel-docker-backup/v1` package with
 * `manifest.kind=container`.
 *
 * `container` is an id or a name. The agent normalizes it and answers the
 * resolved name in `container`, which the download route and every later call
 * must use: the archive directory is the container name, not the id. The body
 * has the project body's shape: `stop` always, `password` only when non-empty.
 */
export function exportContainerBundle(
  container: string,
  options: DockerBackupExportOptions = {},
): Promise<DockerContainerBackupExportResult> {
  const body: Record<string, unknown> = { stop: options.stop ?? true }
  if (options.password) body.password = options.password
  return v1<DockerContainerBackupExportResult>(
    `/api/v1/docker/backups/containers/${encodeURIComponent(container)}/export`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    },
    BACKUP_TIMEOUT_MS,
  )
}

/**
 * The container archive is streamed by the BFF like the project one, so the
 * link is the whole download. `container` must be the resolved name from the
 * export answer; `.tar.gz.enc` names are one encoded segment, not two.
 */
export function containerBundleDownloadUrl(container: string, name: string): string {
  return `/api/v1/docker/backups/containers/${encodeURIComponent(container)}/archives/${encodeURIComponent(name)}/download`
}

/**
 * POST /api/v1/docker/backups/imports (docker.backup, write): declares the
 * filename and size the agent will enforce at complete. No browser hash is
 * sent; the archive's own manifest hashes are checked by the agent, and a
 * declared SHA256 would only make a broken upload fail earlier.
 *
 * `uploadName` exists because the agent's filename grammar is
 * `*.tar.gz`/`*.tgz` while an encrypted bundle is named `.tar.gz.enc`. The
 * name is metadata (the archive is recognised by its own magic and validated
 * from its content), so the caller declares the plain name and the bytes stay
 * those of the encrypted file.
 */
export async function openBackupImport(
  file: File,
  uploadName: string = file.name,
  signal?: AbortSignal,
): Promise<DockerBackupImportSession> {
  if (file.size <= 0) throw new ApiError(0, 'args_invalid', '备份包为空')
  try {
    const res = await request<V1Envelope<DockerBackupImportSession>>(
      '/api/v1/docker/backups/imports',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'Idempotency-Key': idempotencyKey() },
        body: JSON.stringify({ filename: uploadName, size: file.size }),
        signal,
      },
      WRITE_TIMEOUT_MS,
    )
    return unwrapBackup(res, '开始导入失败')
  } catch (error) {
    if (signal?.aborted) throw uploadCancelled()
    throw error
  }
}

/**
 * Sends the archive in the order the init answer declared. The agent compares a
 * repeated index with the bytes it already holds, so a retry is safe; an abort
 * cancels the session, which deletes the staged bytes.
 */
export async function uploadBackupChunks(
  session: DockerBackupImportSession,
  file: File,
  onProgress?: (percent: number) => void,
  signal?: AbortSignal,
): Promise<void> {
  const base = `/api/v1/docker/backups/imports/${encodeURIComponent(session.import_id)}/chunks`
  try {
    for (let index = 0; index < session.chunks; index += 1) {
      if (signal?.aborted) throw uploadCancelled()
      const start = index * session.chunk_size
      const end = Math.min(start + session.chunk_size, file.size)
      await putUploadChunk(
        `${base}/${index}`,
        file.slice(start, end),
        (loaded) => {
          if (!onProgress || file.size <= 0) return
          onProgress(Math.min(99, Math.round(((start + loaded) / file.size) * 100)))
        },
        signal,
      )
    }
  } catch (error) {
    void cancelBackupImport(session.import_id)
    if (signal?.aborted) throw uploadCancelled()
    throw error
  }
}

/**
 * POST .../complete verifies size, hash and the whole archive. A password is
 * only sent for an encrypted bundle; on a missing or wrong password the agent
 * keeps the session and its bytes (code docker_backup_encrypted), so the page
 * retries this call instead of uploading again.
 */
export async function completeBackupImport(
  importId: string,
  password?: string,
): Promise<DockerBackupImportStatus> {
  const body: Record<string, unknown> = {}
  if (password) body.password = password
  const res = await request<V1Envelope<DockerBackupImportStatus>>(
    `/api/v1/docker/backups/imports/${encodeURIComponent(importId)}/complete`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    },
    BACKUP_TIMEOUT_MS,
  )
  return unwrapBackup(res, '校验备份包失败')
}

/** GET .../{id}: state, manifest after validation, conflicts, restore result. */
export function getBackupImport(importId: string): Promise<DockerBackupImportStatus> {
  return v1<DockerBackupImportStatus>(
    `/api/v1/docker/backups/imports/${encodeURIComponent(importId)}`,
    {},
    READ_TIMEOUT_MS,
  )
}

/**
 * POST .../restore (docker.backup.restore, write). The agent claims the session
 * first and restores once: a refused preflight ends the session, so a retry
 * needs a fresh upload. The 409 body's structured conflicts are re-read from
 * the session status, because a restore that fails here also records them.
 */
export function restoreBackupImport(
  importId: string,
  req: DockerBackupRestoreRequest,
): Promise<DockerBackupRestoreResult> {
  const body: Record<string, unknown> = { start: req.start }
  const project = req.project?.trim()
  if (project) body.project = project
  if (req.volume_policy) body.volume_policy = req.volume_policy
  // Only fields the caller actually set travel: an empty list would be sent as
  // `[]` and is the same request, but uid/gid are numbers where 0 is a real
  // owner (root), so presence — not truthiness — decides.
  if (req.port_overrides?.length) body.port_overrides = req.port_overrides
  if (typeof req.uid === 'number') body.uid = req.uid
  if (typeof req.gid === 'number') body.gid = req.gid
  if (req.bind_ownership?.length) body.bind_ownership = req.bind_ownership
  if (req.volume_ownership?.length) body.volume_ownership = req.volume_ownership
  return v1<DockerBackupRestoreResult>(
    `/api/v1/docker/backups/imports/${encodeURIComponent(importId)}/restore`,
    { method: 'POST', body: JSON.stringify(body) },
    BACKUP_TIMEOUT_MS,
  )
}

/** DELETE .../{id} cancels the session and deletes its staging bytes. */
export function cancelBackupImport(importId: string): Promise<void> {
  return request<V1Envelope<unknown>>(
    `/api/v1/docker/backups/imports/${encodeURIComponent(importId)}`,
    { method: 'DELETE' },
    WRITE_TIMEOUT_MS,
  )
    .then(() => undefined)
    .catch(() => undefined)
}
