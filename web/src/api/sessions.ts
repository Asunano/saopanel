// Administrator device inventory. The server never returns a token or token
// hash; the id is an opaque public identifier owned by the session row.

import { request } from '../api'

export interface AuthSession {
  id: string
  created_at: number
  last_seen: number
  expires_at: number
  ip: string
  user_agent: string
  restricted: boolean
  current: boolean
}

export interface SessionsResponse {
  sessions: AuthSession[]
}

export function listAuthSessions(): Promise<SessionsResponse> {
  return request<SessionsResponse>('/api/auth/sessions')
}

export function revokeAuthSession(id: string): Promise<{ revoked: string }> {
  return request<{ revoked: string }>(`/api/auth/sessions/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  })
}
