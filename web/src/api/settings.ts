// Panel settings are a human-only subset of panel.yaml. The response never
// contains tokens, passwords or key material; certificate entries are paths.

import { request } from '../api'

export interface PanelTLSSettings {
  enabled: boolean
  listen: string
  self_signed: boolean
  cert_file: string
  key_file: string
}

export interface DockerSettings {
  enabled: boolean
  allowed_containers: string[]
  allow_all_containers: boolean
}

export interface PanelSettings {
  log_level: 'debug' | 'info' | 'warn' | 'error' | string
  http_port: number
  allowed_ips: string[]
  trusted_proxies: string[]
  require_2fa_on_public: boolean
  memory_profile: 'standard' | 'tiny' | string
  panel_tls: PanelTLSSettings
  docker: DockerSettings
}

export interface PanelSettingsResponse extends PanelSettings {
  config_path: string
  current_client_ip: string
  restart_required: boolean
}

export type PanelSettingsUpdate = PanelSettings

// toPanelSettingsUpdate turns a response (which also carries config_path and
// the caller's IP) into the document PUT /api/settings/panel expects. The whole
// document is replaced, so every section this helper does not copy would be
// silently reset; both the access form and the Docker access form use it.
export function toPanelSettingsUpdate(
  view: PanelSettingsResponse | PanelSettings,
): PanelSettingsUpdate {
  return {
    log_level: view.log_level || 'info',
    http_port: view.http_port,
    allowed_ips: [...view.allowed_ips],
    trusted_proxies: [...view.trusted_proxies],
    require_2fa_on_public: view.require_2fa_on_public,
    memory_profile: view.memory_profile || 'standard',
    panel_tls: { ...view.panel_tls },
    docker: {
      enabled: view.docker.enabled,
      allowed_containers: [...view.docker.allowed_containers],
      allow_all_containers: view.docker.allow_all_containers,
    },
  }
}

export function getPanelSettings(): Promise<PanelSettingsResponse> {
  return request<PanelSettingsResponse>('/api/settings/panel')
}

export function savePanelSettings(body: PanelSettingsUpdate): Promise<PanelSettingsResponse> {
  return request<PanelSettingsResponse>('/api/settings/panel', {
    method: 'PUT',
    body: JSON.stringify(body),
  })
}

export interface UpdateAsset {
  sha256: string
  url: string
}

export interface UpdateStatus {
  current: string
  arch: string
  channel: 'stable' | 'beta' | string
  enabled: boolean
  auto_install: boolean
  available: boolean
  latest: string
  checked_at: string
  last_success_at: string
  error: string
  notes: string
  released_at: string
  url: string
  resolved_url: string
  pubkey: string
  pubkey_set: boolean
  interval_hours: number
  assets: Record<string, UpdateAsset>
  downgrade_blocked: boolean
  upgrade_command: string
  restart_required?: boolean
}

export interface UpdateSettingsUpdate {
  enabled: boolean
  auto_install: boolean
  channel: string
  url: string
  pubkey: string
}

export function getUpdateSettings(): Promise<UpdateStatus> {
  return request<UpdateStatus>('/api/settings/update')
}

export function saveUpdateSettings(body: UpdateSettingsUpdate): Promise<UpdateStatus> {
  return request<UpdateStatus>('/api/settings/update', {
    method: 'PUT',
    body: JSON.stringify(body),
  })
}

export function checkUpdate(): Promise<UpdateStatus> {
  return request<UpdateStatus>('/api/settings/update/check', { method: 'POST' })
}

export interface UpdateApplyResult {
  started: boolean
  version: string
  task_id?: string
}

export function applyUpdate(version: string): Promise<UpdateApplyResult> {
  return request<UpdateApplyResult>('/api/settings/update/apply', {
    method: 'POST',
    body: JSON.stringify({ version }),
  })
}

export type MirrorMode = 'auto' | 'direct' | 'mirror'

export interface MirrorSettings {
  mode: MirrorMode | string
  mirrors: string[]
  default_mode: string
}

export function getMirrorSettings(): Promise<MirrorSettings> {
  return request<MirrorSettings>('/api/settings/mirror')
}

export function saveMirrorSettings(mode: string): Promise<MirrorSettings> {
  return request<MirrorSettings>('/api/settings/mirror', {
    method: 'PUT',
    body: JSON.stringify({ mode }),
  })
}

export interface RemoteBackupLocalView {
  root: string
  prefix: string
}

export interface RemoteBackupS3View {
  endpoint_host: string
  region: string
  bucket: string
  path_style: boolean
  prefix: string
  access_key_set: boolean
  secret_key_set: boolean
}

export interface RemoteBackupWebDAVView {
  endpoint_host: string
  username: string
  prefix: string
  password_set: boolean
}

export interface RemoteBackupRcloneView {
  rc_url_host: string
  remote: string
  prefix: string
  username_set: boolean
  password_set: boolean
}

export interface RemoteBackupView {
  provider: 'local' | 's3' | 'webdav' | string
  enabled: boolean
  auto_upload: boolean
  retention: number
  keep: number
  max_bytes: number
  configured: boolean
  local: RemoteBackupLocalView
  s3: RemoteBackupS3View
  webdav: RemoteBackupWebDAVView
  rclone: RemoteBackupRcloneView
}

export interface RemoteBackupResponse extends RemoteBackupView {
  restart_required?: boolean
}

export interface RemoteBackupLocalUpdate {
  root: string
  prefix: string
}

export interface RemoteBackupS3Update {
  endpoint: string
  region: string
  bucket: string
  access_key: string
  secret_key: string
  path_style: boolean
  prefix: string
}

export interface RemoteBackupWebDAVUpdate {
  base_url: string
  username: string
  password: string
  prefix: string
}

export interface RemoteBackupRcloneUpdate {
  rc_url: string
  username: string
  password: string
  remote: string
  prefix: string
}

export interface RemoteBackupUpdate {
  provider: string
  enabled: boolean
  auto_upload: boolean
  retention: number
  keep: number
  max_bytes: number
  local: RemoteBackupLocalUpdate
  s3: RemoteBackupS3Update
  webdav: RemoteBackupWebDAVUpdate
  rclone: RemoteBackupRcloneUpdate
}

export interface RemoteObject {
  key: string
  size: number
  modified?: string
  etag?: string
}

export interface RemoteObjectList {
  prefix: string
  limit: number
  count: number
  total: number
  truncated: boolean
  objects: RemoteObject[]
}

export interface RemoteBackupTestResult {
  ok: boolean
  provider: string
  message: string
}

export function getRemoteBackup(): Promise<RemoteBackupView> {
  return request<RemoteBackupView>('/api/settings/backup/remote')
}

export function saveRemoteBackup(body: RemoteBackupUpdate): Promise<RemoteBackupResponse> {
  return request<RemoteBackupResponse>('/api/settings/backup/remote', {
    method: 'PUT',
    body: JSON.stringify(body),
  })
}

export function testRemoteBackup(): Promise<RemoteBackupTestResult> {
  return request<RemoteBackupTestResult>('/api/settings/backup/remote/test', {
    method: 'POST',
  })
}

export function listRemoteObjects(prefix: string, limit: number): Promise<RemoteObjectList> {
  const query = new URLSearchParams({ prefix, limit: String(limit) })
  return request<RemoteObjectList>(`/api/settings/backup/remote/objects?${query}`)
}
