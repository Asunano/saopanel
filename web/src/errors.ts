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
  not_found: '目标不存在或已被删除',
  invalid_credentials: '用户名或密码不正确',
  rate_limited: '尝试过于频繁，请稍后再试',
  firewall_ufw_missing: '当前主机没有可用的 ufw',
  ssh_config_missing: '没有找到 sshd_config',
  systemd_unavailable: '当前主机没有可用的 systemd',
  docker_unavailable: 'Docker daemon 不可用',
  docker_disabled: 'Docker 功能未启用',
  docker_unsupported: '后端不支持这个 Docker 操作',
  database_server_managed: '面板管理的数据库服务器不能解除纳管',
  cannot_revoke_current_session: '不能撤销当前登录会话',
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
