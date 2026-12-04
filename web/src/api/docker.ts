// Docker Engine management over the node agent's fixed docker.manage tool.
// The panel never talks to docker.sock; every call here is an administrator
// session request to /api/docker and the backend re-checks enablement,
// allowlists and typed confirmations.

import { ApiError, request } from '../api'

const READ_TIMEOUT_MS = 30_000
const WRITE_TIMEOUT_MS = 120_000
const LONG_TIMEOUT_MS = 150_000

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

export interface DockerContainerDetail extends DockerContainer {
  entrypoint?: string[]
  cmd?: string[]
  restart_policy?: string
  restart_max_retry?: number
  mounts?: DockerMount[]
  networks?: string[]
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
  path: string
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

export interface DockerNetwork {
  id: string
  name: string
  driver: string
  scope?: string
  internal: boolean
  attachable: boolean
  containers?: string[]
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
  container: string
  shell: string
}

export interface DockerComposeContainer {
  id: string
  name: string
  service?: string
  state: string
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
  source?: string
}

export interface DockerComposeList {
  projects: DockerComposeProject[]
  count: number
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
}

export interface DockerComposeSaveResult {
  project: string
  path: string
  bytes: number
  services: string[]
  output?: string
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
export type DockerComposeActionName = 'up' | 'down'

/** The closed create vocabulary the backend accepts; no HostConfig passthrough. */
export interface DockerCreateRequest {
  image: string
  name?: string
  ports?: string[]
  env?: string[]
  binds?: string[]
  restart?: string
  cmd?: string[]
}

export interface DockerCreateResult {
  id: string
  name: string
  image: string
  started: boolean
  warning?: string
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
}

export interface DockerListOptions {
  q?: string
  state?: 'all' | 'running' | 'stopped'
  limit?: number
  offset?: number
}

function applyListOptions(query: URLSearchParams, options?: DockerListOptions) {
  const q = options?.q?.trim()
  if (q) query.set('q', q)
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
  docker_request_invalid: 'Docker 请求参数无效',
  docker_container_invalid: '容器名称或 ID 无效',
  docker_container_not_found: '容器不存在或已被删除',
  docker_image_invalid: '镜像引用无效',
  docker_image_not_found: '镜像不存在或已被删除',
  docker_compose_invalid: 'Compose 项目名无效',
  docker_compose_not_found: '未找到该 Compose 项目',
  docker_confirm_invalid: '确认内容与目标不一致，操作已拒绝',
  permission_denied:
    'permission_denied：该容器未在 docker.allowed_containers 白名单内（或当前账号无权执行），写操作/日志/资源已拒绝。请管理员在 panel.yaml 中加入容器名后重启面板',
  docker_conflict: 'Docker 当前状态不允许这个操作，请刷新后再试',
  docker_unsupported: '后端不支持这个 Docker 操作',
  docker_timeout: 'Docker 操作超时，请稍后重试',
  node_offline: '节点离线，无法访问 Docker daemon',
  docker_error: 'Docker daemon 返回了未分类错误',
  timeout: '请求超时，请检查网络或 Docker 负载',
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

export function getDockerHost(): Promise<DockerHostStatus> {
  return request<DockerHostStatus>('/api/docker/host', {}, READ_TIMEOUT_MS)
}

/** Starts the agent's fixed install plan; poll getDockerHost() for progress. */
export function installDocker(confirm: string): Promise<DockerHostStatus> {
  return request<DockerHostStatus>(
    '/api/docker/install',
    { method: 'POST', body: JSON.stringify({ confirm }) },
    WRITE_TIMEOUT_MS,
  )
}

/** The docker module checks the allowlist before minting the ticket. */
export function containerTerminalTicket(
  id: string,
  shell: string,
): Promise<DockerTerminalTicket> {
  return request<DockerTerminalTicket>(
    `/api/docker/containers/${encodeURIComponent(id)}/terminal`,
    { method: 'POST', body: JSON.stringify({ shell }) },
    WRITE_TIMEOUT_MS,
  )
}

export function getDockerStatus(): Promise<DockerStatus> {
  return request<DockerStatus>('/api/docker/status', {}, READ_TIMEOUT_MS)
}

export function listContainers(
  all = true,
  options?: DockerListOptions,
): Promise<DockerContainerList> {
  const query = new URLSearchParams({ all: all ? '1' : '0' })
  applyListOptions(query, options)
  return request<DockerContainerList>(
    `/api/docker/containers?${query.toString()}`,
    {},
    READ_TIMEOUT_MS,
  )
}

export function inspectContainer(id: string): Promise<DockerContainerDetail> {
  return request<DockerContainerDetail>(
    `/api/docker/containers/${encodeURIComponent(id)}`,
    {},
    READ_TIMEOUT_MS,
  )
}

export function createContainer(body: DockerCreateRequest): Promise<DockerCreateResult> {
  return request<DockerCreateResult>(
    '/api/docker/containers',
    { method: 'POST', body: JSON.stringify(body) },
    LONG_TIMEOUT_MS,
  )
}

export function renameContainer(id: string, name: string): Promise<DockerRenameResult> {
  return request<DockerRenameResult>(
    `/api/docker/containers/${encodeURIComponent(id)}/rename`,
    { method: 'POST', body: JSON.stringify({ name }) },
    WRITE_TIMEOUT_MS,
  )
}

export function runContainerAction(
  id: string,
  action: DockerContainerActionName,
): Promise<DockerContainerAction> {
  return request<DockerContainerAction>(
    `/api/docker/containers/${encodeURIComponent(id)}/${action}`,
    { method: 'POST' },
    WRITE_TIMEOUT_MS,
  )
}

export function removeContainer(
  id: string,
  confirm: string,
  force = false,
): Promise<DockerRemoveResult> {
  const query = new URLSearchParams({ confirm })
  if (force) query.set('force', '1')
  return request<DockerRemoveResult>(
    `/api/docker/containers/${encodeURIComponent(id)}?${query.toString()}`,
    { method: 'DELETE' },
    LONG_TIMEOUT_MS,
  )
}

export function getContainerLogs(id: string, tail = 200): Promise<DockerLogs> {
  const query = new URLSearchParams({ tail: String(tail) })
  return request<DockerLogs>(
    `/api/docker/containers/${encodeURIComponent(id)}/logs?${query.toString()}`,
    {},
    WRITE_TIMEOUT_MS,
  )
}

export function getContainerStats(id: string): Promise<DockerStats> {
  return request<DockerStats>(
    `/api/docker/containers/${encodeURIComponent(id)}/stats`,
    {},
    READ_TIMEOUT_MS,
  )
}

export function listImages(): Promise<DockerImageList> {
  return request<DockerImageList>('/api/docker/images', {}, READ_TIMEOUT_MS)
}

export function listImagesPage(options?: DockerListOptions): Promise<DockerImageList> {
  const query = new URLSearchParams()
  applyListOptions(query, options)
  const suffix = query.toString()
  return request<DockerImageList>(
    `/api/docker/images${suffix ? `?${suffix}` : ''}`,
    {},
    READ_TIMEOUT_MS,
  )
}

export function pullImage(reference: string): Promise<DockerPullResult> {
  return request<DockerPullResult>(
    '/api/docker/images/pull',
    { method: 'POST', body: JSON.stringify({ reference }) },
    LONG_TIMEOUT_MS,
  )
}

/** Starts a pull on the agent; poll getImagePullStatus() for progress. */
export function startImagePull(reference: string): Promise<DockerPullProgress> {
  return request<DockerPullProgress>(
    '/api/docker/images/pull/async',
    { method: 'POST', body: JSON.stringify({ reference }) },
    WRITE_TIMEOUT_MS,
  )
}

export function getImagePullStatus(): Promise<DockerPullProgress> {
  return request<DockerPullProgress>('/api/docker/images/pull/status', {}, READ_TIMEOUT_MS)
}

export function cancelImagePull(): Promise<DockerPullProgress> {
  return request<DockerPullProgress>(
    '/api/docker/images/pull/cancel',
    { method: 'POST' },
    WRITE_TIMEOUT_MS,
  )
}

export function removeImage(
  reference: string,
  confirm: string,
  force = false,
): Promise<DockerImageRemoveResult> {
  const query = new URLSearchParams({ confirm })
  if (force) query.set('force', '1')
  return request<DockerImageRemoveResult>(
    `/api/docker/images/${encodeURIComponent(reference)}?${query.toString()}`,
    { method: 'DELETE' },
    LONG_TIMEOUT_MS,
  )
}

export function pruneImages(confirm: string): Promise<DockerPruneResult> {
  const query = new URLSearchParams({ confirm })
  return request<DockerPruneResult>(
    `/api/docker/images/prune?${query.toString()}`,
    { method: 'POST' },
    LONG_TIMEOUT_MS,
  )
}

export function listNetworks(): Promise<DockerNetworkList> {
  return request<DockerNetworkList>('/api/docker/networks', {}, READ_TIMEOUT_MS)
}

export function listNetworksPage(options?: DockerListOptions): Promise<DockerNetworkList> {
  const query = new URLSearchParams()
  applyListOptions(query, options)
  const suffix = query.toString()
  return request<DockerNetworkList>(
    `/api/docker/networks${suffix ? `?${suffix}` : ''}`,
    {},
    READ_TIMEOUT_MS,
  )
}

export function tagImage(source: string, target: string): Promise<DockerImageTagResult> {
  return request<DockerImageTagResult>(
    '/api/docker/images/tag',
    { method: 'POST', body: JSON.stringify({ source, target }) },
    WRITE_TIMEOUT_MS,
  )
}

export function pushImage(
  reference: string,
  username = '',
  password = '',
): Promise<DockerPushProgress> {
  return request<DockerPushProgress>(
    '/api/docker/images/push',
    { method: 'POST', body: JSON.stringify({ reference, username, password }) },
    WRITE_TIMEOUT_MS,
  )
}

export function getPushStatus(): Promise<DockerPushProgress> {
  return request<DockerPushProgress>('/api/docker/images/push/status', {}, READ_TIMEOUT_MS)
}

export function cancelPush(): Promise<DockerPushProgress> {
  return request<DockerPushProgress>(
    '/api/docker/images/push/cancel',
    { method: 'POST' },
    WRITE_TIMEOUT_MS,
  )
}

export function saveImage(reference: string): Promise<DockerImageSaveResult> {
  return request<DockerImageSaveResult>(
    '/api/docker/images/save',
    { method: 'POST', body: JSON.stringify({ reference }) },
    LONG_TIMEOUT_MS,
  )
}

/** Download URL for a tar the agent exported. */
export function imageExportUrl(name: string): string {
  return `/api/docker/images/export?name=${encodeURIComponent(name)}`
}

export function loadImage(file: Blob): Promise<DockerImageLoadResult> {
  return request<DockerImageLoadResult>(
    '/api/docker/images/load',
    {
      method: 'POST',
      body: file,
      headers: { 'Content-Type': 'application/octet-stream' },
    },
    0,
  )
}

export function buildImage(
  file: Blob,
  tag: string,
  dockerfile: string,
): Promise<DockerBuildProgress> {
  const query = new URLSearchParams({ tag, dockerfile })
  return request<DockerBuildProgress>(
    `/api/docker/images/build?${query.toString()}`,
    {
      method: 'POST',
      body: file,
      headers: { 'Content-Type': 'application/octet-stream' },
    },
    LONG_TIMEOUT_MS,
  )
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

export function listVolumesPage(options?: DockerListOptions): Promise<DockerVolumeList> {
  const query = new URLSearchParams()
  applyListOptions(query, options)
  const suffix = query.toString()
  return request<DockerVolumeList>(
    `/api/docker/volumes${suffix ? `?${suffix}` : ''}`,
    {},
    READ_TIMEOUT_MS,
  )
}

export function createVolume(name: string): Promise<DockerVolume> {
  return request<DockerVolume>(
    '/api/docker/volumes',
    { method: 'POST', body: JSON.stringify({ name }) },
    WRITE_TIMEOUT_MS,
  )
}

export function removeVolume(
  name: string,
  confirm: string,
  force = false,
): Promise<DockerVolumeRemoveResult> {
  const query = new URLSearchParams({ confirm })
  if (force) query.set('force', '1')
  return request<DockerVolumeRemoveResult>(
    `/api/docker/volumes/${encodeURIComponent(name)}?${query.toString()}`,
    { method: 'DELETE' },
    LONG_TIMEOUT_MS,
  )
}

export function createNetwork(name: string, driver = ''): Promise<DockerNetworkCreateResult> {
  return request<DockerNetworkCreateResult>(
    '/api/docker/networks',
    { method: 'POST', body: JSON.stringify({ name, driver }) },
    WRITE_TIMEOUT_MS,
  )
}

export function removeNetwork(id: string, confirm: string): Promise<DockerNetworkRemoveResult> {
  const query = new URLSearchParams({ confirm })
  return request<DockerNetworkRemoveResult>(
    `/api/docker/networks/${encodeURIComponent(id)}?${query.toString()}`,
    { method: 'DELETE' },
    LONG_TIMEOUT_MS,
  )
}

export function listComposeProjects(): Promise<DockerComposeList> {
  return request<DockerComposeList>('/api/docker/compose', {}, READ_TIMEOUT_MS)
}

export function getComposeFile(project: string): Promise<DockerComposeFile> {
  return request<DockerComposeFile>(
    `/api/docker/compose/${encodeURIComponent(project)}/file`,
    {},
    READ_TIMEOUT_MS,
  )
}

export function saveCompose(project: string, yaml: string): Promise<DockerComposeSaveResult> {
  return request<DockerComposeSaveResult>(
    '/api/docker/compose',
    { method: 'POST', body: JSON.stringify({ project, yaml }) },
    LONG_TIMEOUT_MS,
  )
}

export function applyCompose(project: string): Promise<DockerComposeSaveResult> {
  return request<DockerComposeSaveResult>(
    `/api/docker/compose/${encodeURIComponent(project)}/apply`,
    { method: 'POST' },
    LONG_TIMEOUT_MS,
  )
}

export function composeLogs(project: string, tail = 200): Promise<DockerComposeLogs> {
  const query = new URLSearchParams({ tail: String(tail) })
  return request<DockerComposeLogs>(
    `/api/docker/compose/${encodeURIComponent(project)}/logs?${query.toString()}`,
    {},
    WRITE_TIMEOUT_MS,
  )
}

export function removeCompose(
  project: string,
  confirm: string,
  removeVolumes = false,
): Promise<DockerComposeRemoveResult> {
  const query = new URLSearchParams({ confirm })
  if (removeVolumes) query.set('remove_volumes', '1')
  return request<DockerComposeRemoveResult>(
    `/api/docker/compose/${encodeURIComponent(project)}?${query.toString()}`,
    { method: 'DELETE' },
    LONG_TIMEOUT_MS,
  )
}

export function composeAction(
  project: string,
  action: DockerComposeActionName,
  confirm: string,
): Promise<DockerComposeResult> {
  const query = new URLSearchParams({ confirm })
  return request<DockerComposeResult>(
    `/api/docker/compose/${encodeURIComponent(project)}/${action}?${query.toString()}`,
    { method: 'POST' },
    LONG_TIMEOUT_MS,
  )
}
