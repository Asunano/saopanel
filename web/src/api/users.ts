// Multi-user accounts and script API keys. The create-key response is the only
// place the plaintext token ever appears; every list carries just the prefix.

import { request } from '../api'

export type UserRole = 'admin' | 'operator' | 'viewer'

export interface AdminUser {
  id: number
  username: string
  role: UserRole
  scopes: string[]
  disabled: boolean
  created_at: number
  updated_at: number
  last_login_at: number
  self?: boolean
  // Set by an administrator reset with force_change; the server blocks every
  // API except session/logout/self password change until the user clears it.
  must_change_password?: boolean
}

export interface APIKeyInfo {
  id: number
  name: string
  prefix: string
  role: UserRole
  scopes: string[]
  created_at: number
  last_used_at: number
  expires_at: number
}

export interface CreateUserBody {
  username: string
  password: string
  role: UserRole
  scopes?: string[]
}

export interface UpdateUserBody {
  role?: UserRole
  disabled?: boolean
  scopes?: string[]
}

export interface CreateAPIKeyBody {
  name: string
  role: UserRole
  scopes?: string[]
  expires_at?: number
}

export async function listUsers(): Promise<AdminUser[]> {
  const res = await request<{ users: AdminUser[] }>('/api/auth/users')
  return res.users
}

export async function createUser(body: CreateUserBody): Promise<AdminUser> {
  const res = await request<{ user: AdminUser }>('/api/auth/users', {
    method: 'POST',
    body: JSON.stringify(body),
  })
  return res.user
}

export async function updateUser(id: number, body: UpdateUserBody): Promise<AdminUser> {
  const res = await request<{ user: AdminUser }>(`/api/auth/users/${id}`, {
    method: 'PATCH',
    body: JSON.stringify(body),
  })
  return res.user
}

export interface AdminPasswordResetBody {
  // The acting administrator's own password, not the target user's.
  current_password: string
  password: string
  force_change?: boolean
}

export interface AdminPasswordResetResult {
  ok: boolean
  user_id: number
  sessions_revoked: number
  force_change: boolean
}

export interface PasswordResetTokenResult {
  ok: boolean
  username: string
  token: string
  expires_at: number
  expires_in: number
}

export async function resetUserPassword(
  id: number,
  body: AdminPasswordResetBody,
): Promise<AdminPasswordResetResult> {
  return request<AdminPasswordResetResult>(`/api/auth/users/${id}/password`, {
    method: 'POST',
    body: JSON.stringify(body),
  })
}

export async function issuePasswordResetToken(
  id: number,
  currentPassword: string,
): Promise<PasswordResetTokenResult> {
  return request<PasswordResetTokenResult>(`/api/auth/users/${id}/password-reset-token`, {
    method: 'POST',
    body: JSON.stringify({ current_password: currentPassword }),
  })
}

export async function deleteUser(id: number): Promise<void> {
  await request<{ deleted: number }>(`/api/auth/users/${id}`, { method: 'DELETE' })
}

export async function listAPIKeys(): Promise<APIKeyInfo[]> {
  const res = await request<{ keys: APIKeyInfo[] }>('/api/auth/api-keys')
  return res.keys
}

export async function createAPIKey(body: CreateAPIKeyBody): Promise<{
  key: APIKeyInfo
  token: string
}> {
  return request<{ key: APIKeyInfo; token: string }>('/api/auth/api-keys', {
    method: 'POST',
    body: JSON.stringify(body),
  })
}

export async function revokeAPIKey(id: number): Promise<void> {
  await request<{ revoked: number }>(`/api/auth/api-keys/${id}`, { method: 'DELETE' })
}
