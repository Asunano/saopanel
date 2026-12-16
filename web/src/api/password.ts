// Password-management endpoints that act on the signed-in account or on a
// public reset token. Administrator resets live in api/users.ts because they
// are scoped to a target user id.

import { request } from '../api'

export interface ChangeOwnPasswordResult {
  ok: boolean
  // Other sessions deleted; the current browser session is kept.
  sessions_revoked: number
  must_change_password: boolean
}

export interface ResetPasswordWithTokenBody {
  username: string
  token: string
  new_password: string
}

export interface ResetPasswordWithTokenResult {
  ok: boolean
}

export function changeOwnPassword(
  currentPassword: string,
  newPassword: string,
): Promise<ChangeOwnPasswordResult> {
  return request<ChangeOwnPasswordResult>('/api/auth/password', {
    method: 'POST',
    body: JSON.stringify({
      current_password: currentPassword,
      new_password: newPassword,
    }),
  })
}

export function resetPasswordWithToken(
  username: string,
  token: string,
  newPassword: string,
): Promise<ResetPasswordWithTokenResult> {
  return request<ResetPasswordWithTokenResult>('/api/auth/password/reset', {
    method: 'POST',
    body: JSON.stringify({
      username: username.trim(),
      token: token.trim(),
      new_password: newPassword,
    }),
  })
}
