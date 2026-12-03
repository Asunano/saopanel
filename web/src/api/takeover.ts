// Host runtime detection and Nginx adoption. These endpoints are admin-only;
// the browser never receives a shell, argv, or arbitrary path.
import { ApiError, request } from '../api'

export interface RuntimeUnit {
  name: string
  load_state?: string
  active_state?: string
  fragment_path?: string
}

export interface RuntimeConfigPath {
  path: string
  exists: boolean
}

export interface RuntimeStatus {
  name: string
  available: boolean
  binary?: string
  version?: string
  version_code?: string
  managed_by_panel: boolean
  units?: RuntimeUnit[]
  config_paths?: RuntimeConfigPath[]
}

export interface RuntimeDetectResult {
  systemd: boolean
  systemd_code?: string
  runtimes: RuntimeStatus[]
}

export interface NginxAdoptResult {
  hostname: string
  state: 'pending' | 'adopted' | 'unavailable' | 'failed' | string
  nginx_bin?: string
  nginx_version?: string
  conf_path?: string
  include_path?: string
  symlink_path?: string
  symlink_target?: string
  symlink_ok: boolean
  body_ok: boolean
  host_include: boolean
  managed_by_panel: boolean
  changed: boolean
  plan_token?: string
  backup_target?: string
  diff?: string
  steps?: string[]
  warnings?: string[]
  applied: boolean
  reloaded: boolean
  rolled_back: boolean
  test_output?: string
  reload_output?: string
}

const TAKEOVER_ERROR_HINTS: Record<string, string> = {
  takeover_agent_unavailable: '没有可用的节点 agent，无法探测或接管宿主运行时。',
  takeover_admin_required: '当前账号不是管理员，不能执行宿主接管。',
  takeover_plan_invalid: '预演计划已失效，请重新预演。',
  takeover_confirm_invalid: '主机名确认不一致，未执行接管。',
  takeover_request_invalid: '接管请求参数无效。',
  takeover_not_root: 'agent 不是 root，不能修改宿主 Nginx 配置。',
  takeover_unsupported_os: '当前宿主系统不支持该接管流程。',
  takeover_unavailable: '宿主接管当前不可用。',
  runtime_detect_failed: '运行时探测失败。',
  systemd_unavailable: 'systemd 不可用，无法读取 unit 状态。',
  nginx_unavailable: '宿主未检测到可用的 Nginx。',
  nginx_already_managed: 'Nginx 已由面板管理，无需重复接管。',
  nginx_conf_unavailable: '未找到安全的 Nginx 主配置。',
  nginx_config_invalid: 'Nginx 配置结构不满足接管条件。',
  nginx_include_conflict: 'Nginx 主配置存在冲突的 include，接管未写入。',
  nginx_test_failed: 'nginx -t 校验失败，接管已中止或已回滚。',
  nginx_reload_failed: 'Nginx reload 失败，已尝试回滚。',
  nginx_rollback_failed: '接管失败且回滚未完成，请立即人工检查 Nginx 配置。',
  nginx_busy: 'Nginx 接管任务正在执行，请稍后重试。',
  node_offline: '节点离线，无法执行宿主接管。',
}

export function takeoverErrorHint(code?: string, status?: number): string {
  if (code && TAKEOVER_ERROR_HINTS[code]) return TAKEOVER_ERROR_HINTS[code]
  if (status === 404) {
    return '宿主接管接口尚未部署；请部署包含 takeover 模块的新后端后重新探测。'
  }
  if (status === 403) return '当前账号没有管理员权限，不能执行宿主接管。'
  if (status === 503) return '宿主 agent 或接管能力当前不可用。'
  return '宿主接管请求失败，请查看错误详情后重试。'
}

export function describeTakeoverError(error: unknown): string {
  if (error instanceof ApiError) {
    // Every known takeover code already has a complete sentence; appending the
    // backend code and English detail only made the card longer.
    if (TAKEOVER_ERROR_HINTS[error.code]) return TAKEOVER_ERROR_HINTS[error.code]
    const hint = takeoverErrorHint(error.code, error.status)
    return `${hint}（${error.code}${error.status ? ` / HTTP ${error.status}` : ''}）：${error.message}`
  }
  if (error instanceof Error) return error.message
  return String(error)
}

export function getTakeoverRuntimes(): Promise<RuntimeDetectResult> {
  return request<RuntimeDetectResult>('/api/takeover/runtimes')
}

export function previewNginxTakeover(): Promise<NginxAdoptResult> {
  return request<NginxAdoptResult>('/api/takeover/nginx?dry_run=1', { method: 'POST' })
}

export function applyNginxTakeover(planToken: string, confirm: string): Promise<NginxAdoptResult> {
  return request<NginxAdoptResult>('/api/takeover/nginx', {
    method: 'POST',
    body: JSON.stringify({ plan_token: planToken, confirm }),
  })
}
