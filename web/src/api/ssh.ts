// External SSH targets (P9-4). The credential is write-only: create/update
// accept a password or private key, every read returns has_secret instead. A
// target cannot be connected until its host key has been probed and confirmed.

import { request } from '../api'

export interface SshTarget {
  id: string
  name: string
  host: string
  port: number
  user: string
  auth_type: 'password' | 'key'
  has_secret: boolean
  known_hosts: string
  host_fingerprint: string
  proxy_jump: string
  created_by: string
  created_at: string
  updated_at: string
  last_used_at?: string
}

export interface SshTargetInput {
  name: string
  host: string
  port: number
  user: string
  auth_type: 'password' | 'key'
  password?: string
  private_key?: string
  known_hosts?: string
  proxy_jump?: string
}

export interface SshProbe {
  host: string
  port: number
  fingerprint: string
  known_hosts_line: string
  already_confirmed: boolean
}

export interface SshTerminalTicket {
  ticket: string
  expires_in: number
  ws_path: string
}

export async function listSshTargets(): Promise<SshTarget[]> {
  const body = await request<{ targets: SshTarget[] }>('/api/v1/ssh-targets')
  return body.targets ?? []
}

export async function createSshTarget(input: SshTargetInput): Promise<SshTarget> {
  const body = await request<{ target: SshTarget }>('/api/v1/ssh-targets', {
    method: 'POST',
    body: JSON.stringify(input),
  })
  return body.target
}

export async function updateSshTarget(id: string, input: SshTargetInput): Promise<SshTarget> {
  const body = await request<{ target: SshTarget }>(
    `/api/v1/ssh-targets/${encodeURIComponent(id)}`,
    { method: 'PUT', body: JSON.stringify(input) },
  )
  return body.target
}

export async function deleteSshTarget(id: string): Promise<void> {
  await request<null>(`/api/v1/ssh-targets/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

export async function probeSshTarget(id: string): Promise<SshProbe> {
  const body = await request<{ probe: SshProbe }>(
    `/api/v1/ssh-targets/${encodeURIComponent(id)}/probe`,
    { method: 'POST' },
  )
  return body.probe
}

export async function confirmSshHostKey(id: string, fingerprint: string): Promise<SshProbe> {
  const body = await request<{ probe: SshProbe }>(
    `/api/v1/ssh-targets/${encodeURIComponent(id)}/host-key`,
    { method: 'POST', body: JSON.stringify({ fingerprint }) },
  )
  return body.probe
}

export async function sshTerminalTicket(
  id: string,
  cols: number,
  rows: number,
): Promise<SshTerminalTicket> {
  return request<SshTerminalTicket>(
    `/api/v1/ssh-targets/${encodeURIComponent(id)}/tickets`,
    { method: 'POST', body: JSON.stringify({ cols, rows }) },
  )
}
