// Per-account TOTP endpoints. The server resolves the session user; no call
// carries a target user id. The secret and recovery codes exist only in the
// setup responses; every other call returns the safe status model.

import { request } from '../api'

export interface TwoFactorStatus {
  enabled: boolean
  enabled_at?: number
  pending: boolean
  recovery_codes_remaining: number
  required_by_policy: boolean
  account?: string
}

export interface TwoFactorSetup {
  secret: string
  otpauth_uri: string
  issuer: string
  account: string
}

export interface TwoFactorEnableResult {
  enabled: boolean
  enabled_at: number
  recovery_codes: string[]
}

export interface RecoveryCodesResult {
  recovery_codes: string[]
  remaining: number
  regenerated_at: number
}

export function getTwoFactorStatus(): Promise<TwoFactorStatus> {
  return request<TwoFactorStatus>('/api/auth/2fa/status')
}

export function beginTwoFactorSetup(): Promise<TwoFactorSetup> {
  return request<TwoFactorSetup>('/api/auth/2fa/setup', { method: 'POST' })
}

export function confirmTwoFactor(code: string): Promise<TwoFactorEnableResult> {
  return request<TwoFactorEnableResult>('/api/auth/2fa/enable', {
    method: 'POST',
    body: JSON.stringify({ code: code.trim() }),
  })
}

export function disableTwoFactor(password: string, code: string): Promise<{ enabled: boolean }> {
  return request<{ enabled: boolean }>('/api/auth/2fa/disable', {
    method: 'POST',
    body: JSON.stringify({ password, code: code.trim() }),
  })
}

export function regenerateRecoveryCodes(
  password: string,
  code: string,
): Promise<RecoveryCodesResult> {
  return request<RecoveryCodesResult>('/api/auth/2fa/recovery-codes', {
    method: 'POST',
    body: JSON.stringify({ password, code: code.trim() }),
  })
}
