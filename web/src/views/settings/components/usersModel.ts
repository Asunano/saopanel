// Shared presentation bits for the account and API-key tables. Keeping the
// labels in one place stops the two cards drifting apart.

export const ROLE_OPTIONS = [
  { label: '管理员（全权）', value: 'admin' },
  { label: '运维（可写，禁危险操作）', value: 'operator' },
  { label: '只读', value: 'viewer' },
]

export function roleLabel(role: string): string {
  return role === 'admin' ? '管理员' : role === 'operator' ? '运维' : '只读'
}

export function roleColor(role: string): string {
  return role === 'admin' ? 'red' : role === 'operator' ? 'blue' : 'gray'
}

export function roleTone(role: string): 'danger' | 'info' | 'neutral' {
  return role === 'admin' ? 'danger' : role === 'operator' ? 'info' : 'neutral'
}

export function formatTime(ts: number): string {
  return ts ? new Date(ts * 1000).toLocaleString('zh-CN', { hour12: false }) : '—'
}

export const USER_COLUMNS = [
  { title: '用户名', dataIndex: 'username', slotName: 'username' },
  { title: '角色', dataIndex: 'role', slotName: 'role' },
  { title: '状态', dataIndex: 'disabled', slotName: 'status' },
  { title: '最近登录', dataIndex: 'last_login_at', slotName: 'login' },
  { title: '操作', slotName: 'actions' },
]

export const KEY_COLUMNS = [
  { title: '名称', dataIndex: 'name' },
  { title: '前缀', dataIndex: 'prefix', slotName: 'prefix' },
  { title: '角色', dataIndex: 'role', slotName: 'role' },
  { title: '额外权限', dataIndex: 'scopes', slotName: 'scopes' },
  { title: '最近使用', dataIndex: 'last_used_at', slotName: 'used' },
  { title: '过期', dataIndex: 'expires_at', slotName: 'expires' },
  { title: '操作', slotName: 'actions' },
]
