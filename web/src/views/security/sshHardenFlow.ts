// Pure state rules for the SSH hardening dialog. A preview belongs to the
// exact parameters it was generated for: editing the form drops the plan and
// phrase, and a successful apply must be followed by a new preview before the
// apply button can be used again.
import type { SSHHardenInput, SSHHardenResult } from '../../api/security'

export interface SSHHardeningForm {
  port: number
  disable_root: boolean
  disable_password: boolean
  admin_user: string
  confirm: string
}

export interface SSHPlanRow {
  label: string
  value: string
}

export function hardenPlanRows(
  plan: SSHHardenResult,
  formatTime: (value?: string) => string,
): SSHPlanRow[] {
  return [
    { label: '主机', value: plan.hostname },
    { label: 'Agent 节点', value: plan.node_id || '—' },
    { label: 'SSH 单元', value: plan.unit || '—' },
    { label: '当前端口', value: plan.current_ports.join(', ') || '—' },
    { label: '目标端口', value: plan.target_ports.join(', ') || '—' },
    { label: '计划变更', value: plan.changed ? 'changed: true' : 'changed: false' },
    {
      label: '旧端口保护',
      value: plan.escape_ports.length
        ? `${plan.escape_ports.join(', ')} · 至 ${formatTime(plan.escape_until)}`
        : '无需保留',
    },
    {
      label: '公钥检查',
      value: plan.public_key.found
        ? `found: true · valid: ${plan.public_key.valid} · ${plan.public_key.user || '—'} · ${plan.public_key.keys} 把`
        : 'found: false',
    },
    { label: '配置', value: plan.config_path || '—' },
  ]
}

export interface SSHFieldRule {
  required?: boolean
  message?: string
  validator?: (value: unknown, callback: (error?: string) => void) => void
}

export function hardenInputOf(form: SSHHardeningForm): SSHHardenInput {
  return {
    port: Number(form.port),
    disable_root: form.disable_root,
    disable_password: form.disable_password,
    admin_user: form.admin_user.trim(),
  }
}

export function sameHardenInput(
  a: SSHHardenInput | null | undefined,
  b: SSHHardenInput | null | undefined,
): boolean {
  if (!a || !b) return false
  return (
    Number(a.port) === Number(b.port) &&
    Boolean(a.disable_root) === Boolean(b.disable_root) &&
    Boolean(a.disable_password) === Boolean(b.disable_password) &&
    (a.admin_user || '').trim() === (b.admin_user || '').trim()
  )
}

export function hardenApplyReady(
  plan: Pick<SSHHardenResult, 'changed' | 'hostname'> | null,
  previewed: SSHHardenInput | null,
  current: SSHHardenInput,
  confirm: string,
  busy: boolean,
  applied: boolean,
): boolean {
  if (!plan || !previewed || !plan.changed || busy || applied) return false
  if (!sameHardenInput(previewed, current)) return false
  const typed = confirm.trim()
  return typed !== '' && typed.toLowerCase() === plan.hostname.trim().toLowerCase()
}

export function hardenRules(
  form: SSHHardeningForm,
  hostname: () => string,
): Record<string, SSHFieldRule[]> {
  return {
    port: [
      {
        validator: (_value, callback) => {
          const port = Number(form.port)
          const ok = Number.isInteger(port) && port >= 1 && port <= 65535
          callback(ok ? undefined : 'SSH 端口必须是 1–65535 的整数')
        },
      },
    ],
    admin_user: [
      {
        validator: (_value, callback) => {
          if (!form.disable_root && !form.disable_password) return callback(undefined)
          const user = form.admin_user.trim()
          if (!user) return callback('请填写已有公钥的管理用户')
          if (!/^[a-z_][a-z0-9_-]{0,31}$/.test(user)) {
            return callback('用户名只能使用小写字母、数字、_ 和 -，且不能以数字开头')
          }
          if (form.disable_root && user === 'root') {
            return callback('禁用 root 直接登录时，管理用户不能是 root')
          }
          callback(undefined)
        },
      },
    ],
    confirm: [
      {
        validator: (_value, callback) => {
          const expected = hostname().trim()
          if (!expected) return callback(undefined)
          const typed = form.confirm.trim()
          if (!typed) return callback('请输入主机名确认')
          if (typed.toLowerCase() !== expected.toLowerCase()) {
            return callback(`请输入完整主机名 ${expected} 确认`)
          }
          callback(undefined)
        },
      },
    ],
  }
}
