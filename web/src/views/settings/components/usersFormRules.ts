// Inline validation rules for the account and API-key create dialogs. They
// mirror the server's username, password-policy and key-name checks so a bad
// field fails beside the input instead of after a round trip.
import { passwordPolicyError } from '../../../passwordPolicy'

export interface FieldRule {
  required?: boolean
  message?: string
  validator?: (value: unknown, callback: (error?: string) => void) => void
}

const text = (value: unknown): string =>
  typeof value === 'string' ? value : value === undefined || value === null ? '' : String(value)

const rule = (check: (value: unknown) => string): FieldRule => ({
  validator: (value, callback) => callback(check(value) || undefined),
})

export function usernameError(value: unknown): string {
  const name = text(value).trim()
  if (!name) return '请输入用户名'
  if (name.length < 3 || name.length > 32) return '用户名需为 3–32 位'
  if (!/^[A-Za-z0-9._-]+$/.test(name)) return '用户名只能包含字母、数字、点、下划线和短横线'
  return ''
}

export function userCreateRules(form: { username: string }): Record<string, FieldRule[]> {
  return {
    username: [rule(usernameError)],
    password: [
      rule((value) => {
        const password = text(value)
        if (!password) return '请输入初始密码'
        return passwordPolicyError(password, form.username)
      }),
    ],
    role: [{ required: true, message: '请选择角色' }],
  }
}

export function apiKeyCreateRules(): Record<string, FieldRule[]> {
  return {
    name: [
      rule((value) => {
        const name = text(value).trim()
        if (!name) return '请输入密钥名称'
        if (name.length > 64) return '密钥名称最多 64 个字符'
        return ''
      }),
    ],
    role: [{ required: true, message: '请选择角色' }],
    expires_days: [
      rule((value) => {
        const raw = text(value).trim()
        if (raw === '') return ''
        const days = Number(raw)
        if (!Number.isInteger(days) || days < 0) return '有效期应为不小于 0 的整数（0 表示长期有效）'
        return ''
      }),
    ],
  }
}
