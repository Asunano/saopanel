// The API speaks a stable machine code plus an English message written for
// logs and `curl`. A response body is diagnostic data, not UI copy: this module
// is the one place that turns the pair into something an operator can act on.
// An unknown code keeps its original message, so a bug report still carries the
// backend detail that the panel could not explain.

const CJK = /[\u3400-\u9fff]/

const CODE_TEXT: Record<string, string> = {
  node_offline: '节点未接入，请先在目标主机启动 agent',
  unauthenticated: '登录已过期，请重新登录',
  timeout: '请求超时，请稍后重试',
  upstream_timeout: '节点 agent 响应超时，请稍后重试',
  appstore_index_download_failed: '索引下载失败，请检查网络或索引源',
  appstore_index_signature_invalid: '索引签名校验失败',
  appstore_index_config_invalid: '索引配置无效',
  appstore_index_unconfigured: '签名索引尚未配置',
  not_found: '目标不存在或已被删除',
  app_conflict: '与其他已安装应用冲突，请先卸载冲突应用',
  app_requires_missing: '缺少安装前依赖，请先安装所需应用',
  invalid_credentials: '用户名或密码不正确',
  invalid_current_password: '当前密码不正确',
  invalid_reset_token: '用户名、令牌不正确或令牌已失效',
  password_policy:
    '密码不符合要求：至少 10 位，且包含大小写、数字、符号中的至少三类，不能包含用户名',
  password_unchanged: '新密码不能与当前密码相同',
  password_change_required: '请先修改密码',
  session_required: '该操作需要登录会话，API 密钥不能执行',
  two_factor_setup_required: '当前会话受限，请先完成两步验证设置',
  admin_required: '当前账号没有管理员权限',
  user_not_found: '该用户不存在或已被删除',
  rate_limited: '尝试过于频繁，请稍后再试',
  firewall_ufw_missing: '当前主机没有可用的 ufw',
  ssh_config_missing: '没有找到 sshd_config',
  systemd_unavailable: '当前主机没有可用的 systemd',
  docker_unavailable: 'Docker daemon 不可用',
  docker_disabled: 'Docker 功能未启用',
  docker_unsupported: '后端不支持这个 Docker 操作',
  docker_backup_invalid: '备份包无效',
  docker_backup_not_found: '导入任务不存在或已过期',
  docker_backup_conflict: '目标主机存在冲突，恢复已拒绝',
  docker_backup_encrypted: '备份包需要密码，或密码不正确',
  database_server_managed: '面板管理的数据库服务器不能解除纳管',
  database_program_not_found: '没有找到该数据库程序',
  database_program_not_managed: '该程序关联的数据库服务器不是应用商店管理的，不能在这里改凭据',
  database_program_credential_refused: '数据库拒绝了这组管理凭据，请检查账号、密码与 socket/主机',
  database_secret_unavailable: '节点没有配置数据根，无法保存管理凭据',
  cannot_revoke_current_session: '不能撤销当前登录会话',
  invalid_relay_host: 'relay_host 必须是纯域名（可带端口），不能包含协议、路径或凭据',
  relay_host_conflict: '该 relay_host 已被其他节点占用',
  relay_path_proxy_removed: 'Relay-Panel 已改用独立子域，旧的路径前缀入口不再可用',
  relay_panel_unavailable: '该节点还没有可用的 Relay-Panel 入口',
  node_write_lease_conflict: '节点写租约由其他面板持有，请等待到期或先强制接管',
  overview_requires_direct: '只有直连节点可以拉取次面板总览',
  overview_public_url_missing: '该直连节点还没有公开 URL',
  overview_session_unavailable: '次面板总览需要当前登录会话',
  secondary_panel_auth_failed: '次面板拒绝了当前会话；直连总览需要两个面板共享同一数据库和认证密钥',
  secondary_panel_overview_unavailable: '次面板没有 /api/nodes 接口或版本过旧',
  secondary_panel_redirected: '次面板重定向了总览请求，已拒绝跟随',
  secondary_panel_unavailable: '次面板暂时不可用',
  secondary_panel_url_invalid: '次面板公开 URL 不安全或不可用',
  secondary_panel_response_invalid: '次面板返回的不是有效的 JSON',
  secondary_panel_response_too_large: '次面板响应超过总览大小限制',
  secondary_panel_node_not_found: '次面板没有返回该节点',
  secondary_panel_timeout: '次面板响应超时',
  secondary_panel_request_failed: '无法连接次面板',
  ssh_unavailable: '面板没有启用外部 SSH 目标',
  ssh_key_missing: 'SSH 凭据密钥文件丢失，请恢复 state/secrets/ssh.key',
  ssh_target_not_found: '该 SSH 目标不存在或已被删除',
  ssh_target_conflict: 'SSH 目标名称已存在',
  ssh_target_invalid: 'SSH 目标参数不合法',
  ssh_target_host_key_unconfirmed: '主机密钥未确认，请先在“SSH 目标”中探测并确认指纹',
  ssh_target_host_key_mismatch: '主机密钥与已确认的指纹不一致，连接已拒绝',
  ssh_target_unreachable: '无法连接该 SSH 目标',
  ssh_target_auth_failed: 'SSH 目标拒绝了已保存的凭据',
  ssh_target_limit: '该 SSH 目标的终端数已达上限',
  redis_unavailable: 'Redis 服务不可用',
  redis_cli_missing: '主机缺少 redis-cli，无法执行 Redis 操作',
  redis_auth_failed: 'Redis 认证失败，请检查密码配置',
  redis_admin_required: '需要管理员权限才能管理 Redis',
  redis_timeout: 'Redis 请求超时，请稍后重试',
  redis_error: 'Redis 操作失败',
  redis_confirm_invalid: '确认内容不正确，请按提示输入确认文本',
  redis_key_exists: '该 key 已存在，请更换键名或编辑已有 key',
  redis_key_invalid: 'key 名称不合法（不能包含控制字符，最多 1024 字节）',
  redis_key_not_found: 'key 不存在或已被删除',
  redis_type_mismatch: 'key 类型不匹配，无法按当前类型编辑',
  redis_request_invalid: 'Redis 请求参数无效',
  redis_unsupported: '不支持对该 key 类型执行此操作',
  redis_busy: 'Redis 正在执行其他操作，请稍后重试',
  redis_backup_failed: 'Redis 备份失败，请稍后重试',
  redis_backup_invalid: '备份名称不合法',
  redis_backup_not_found: '备份不存在或已被删除',
  redis_connection_failed: '连接远程 Redis 失败，请检查地址、端口和密码',
  redis_connection_not_found: '远程 Redis 连接不存在或已被删除',
  redis_connection_exists: '该连接 ID 已存在',
  redis_connection_invalid: '远程连接参数不合法',
  ssh_terminal_ticket_invalid: 'SSH 终端票据已失效，请重新连接',
}

const MESSAGE_TEXT: Record<string, string> = {
  'no node is connected': '节点未接入，请先在目标主机启动 agent',
  'administrator role required': '当前账号没有管理员权限',
  'login required': '登录已过期，请重新登录',
  'permission denied': '没有访问权限',
  'no such file or directory': '路径不存在',
  'not a directory': '路径不是目录',
  'connection refused': '连接被拒绝',
  'i/o timeout': '连接超时',
  'context deadline exceeded': '请求超时',
  'docker daemon is not available': 'Docker daemon 不可用',
}

// Go's os errors carry the path inside the message. Keep the path: it is the
// useful half of "no such file or directory", and operators paste it back into
// the file jump box.
const PATH_PATTERNS: Array<[RegExp, (path: string) => string]> = [
  [/^open (.+?): no such file or directory$/i, (path) => `路径不存在：${path}`],
  [/^open (.+?): not a directory$/i, (path) => `路径不是目录：${path}`],
  [/^open (.+?): permission denied$/i, (path) => `没有访问权限：${path}`],
]

export function localizeApiMessage(code: string, message: string): string {
  const raw = (message ?? '').trim()
  if (!raw) return CODE_TEXT[code] ?? code
  if (CJK.test(raw)) return raw
  const exact = MESSAGE_TEXT[raw.toLowerCase()]
  if (exact) return exact
  for (const [pattern, text] of PATH_PATTERNS) {
    const match = raw.match(pattern)
    if (match) return text(match[1])
  }
  if (code.endsWith('_admin_required')) return '当前账号没有管理员权限'
  return CODE_TEXT[code] ?? raw
}

/** describeApiError is the inline counterpart of reportError. */
export function describeApiError(e: unknown, hint = ''): string {
  const coded = e as { code?: unknown; message?: unknown }
  let text = ''
  if (typeof coded?.code === 'string' && typeof coded?.message === 'string') {
    text = localizeApiMessage(coded.code, coded.message)
  } else if (e instanceof Error) {
    text = e.message
  } else if (e !== undefined && e !== null) {
    text = String(e)
  }
  if (!text) text = '请求失败'
  return hint ? `${hint}：${text}` : text
}
