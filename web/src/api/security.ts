// The read-only security center. One snapshot carries every section so the
// page cannot paint a port from one second and a certificate from another.

export type Severity = 'high' | 'medium' | 'low' | 'info'
export type Overall = 'ok' | 'attention' | 'risk' | 'unknown'

export interface SecurityFinding {
  code: string
  title: string
  detail: string
  severity: Severity
  source: string
}

export interface PortListener {
  protocol: string
  family: string
  address: string
  port: number
  state: string
  pid?: number
  process?: string
  process_known: boolean
  inode?: number
}

export interface PortsResult {
  available: boolean
  reason?: string
  listeners: PortListener[]
  count: number
  scanned_at: string
}

export interface SSHCheck {
  key: string
  value: string
  source: string
  expected: string
  status: 'pass' | 'warning' | 'fail' | 'info' | string
  severity: Severity
  message: string
}

export interface SSHSettings {
  ports: number[]
  permit_root_login: string
  password_authentication: string
  pubkey_authentication: string
  allow_users: string[]
  includes: string[]
  match_blocks: number
}

export interface SSHAudit {
  available: boolean
  reason?: string
  config_path: string
  files: string[]
  settings: SSHSettings
  checks: SSHCheck[]
  overall: Overall
}

export interface FirewallBackend {
  name: string
  installed: boolean
  enabled: boolean
  active: 'active' | 'inactive' | 'unknown' | string
  binary?: string
  detail?: string
}

export interface FirewallStatus {
  available: boolean
  reason?: string
  backends: FirewallBackend[]
  active_backend?: string
  protection: 'active' | 'inactive' | 'unknown' | string
}

export interface FirewallRule {
  id?: string
  action: 'allow' | 'deny' | string
  proto: 'tcp' | 'udp' | string
  port: number
  source: string
}

export interface FirewallManagedRule {
  number: number
  id: string
  action: string
  proto: string
  port: number
  source: string
  direction?: string
}

export interface FirewallGuardCheck {
  port: number
  address?: string
  ok: boolean
  error?: string
}

export interface FirewallChange {
  change_id: string
  rule: FirewallRule
  status: string
  created_at: string
  effective_at: string
  undo_deadline: string
  applied_at?: string
  finished_at?: string
  rolled_back: boolean
  reason_code?: string
  reason?: string
  guard_ports: number[]
  guard_results?: FirewallGuardCheck[]
  steps: string[]
  warnings?: string[]
}

export interface FirewallPlan {
  hostname: string
  backend: string
  rule: FirewallRule
  guard_ports: number[]
  steps: string[]
  warnings?: string[]
  plan_token?: string
}

export interface FirewallResult {
  available: boolean
  node_id?: string
  reason_code?: string
  reason?: string
  hostname: string
  backend?: string
  active: boolean
  rules: FirewallManagedRule[]
  change?: FirewallChange
  plan?: FirewallPlan
  warnings?: string[]
}

export interface FirewallRuleInput {
  confirm?: string
  plan_token?: string
  action: string
  proto: string
  port: number
  source: string
}

export interface CertificateInfo {
  site_id: string
  domain: string
  status: string
  not_after?: string
  days_left: number
  severity: Severity
}

export interface CertificatesStatus {
  available: boolean
  reason?: string
  items: CertificateInfo[]
  expired: number
  expiring: number
}

export interface DiskStatus {
  available: boolean
  reason?: string
  path?: string
  total_bytes: number
  used_bytes: number
  free_bytes: number
  used_pct: number
  severity: Severity
}

export interface PanelStatus {
  listen: string
  address: string
  port: number
  exposure: 'loopback' | 'public' | 'specific' | 'unknown' | string
}

export interface TwoFactorStatus {
  available: boolean
  state: 'enabled' | 'disabled' | 'not_enabled' | 'unknown' | string
  enabled: boolean
  users_enabled: number
  reason?: string
}

export interface SecurityBaseline {
  generated_at: string
  overall: Overall
  findings: SecurityFinding[]
  panel: PanelStatus
  ssh: SSHAudit
  ports: PortsResult
  firewall: FirewallStatus
  certificates: CertificatesStatus
  disk: DiskStatus
  two_factor: TwoFactorStatus
}

export interface SSHHardenInput {
  confirm?: string
  port: number
  disable_root: boolean
  disable_password: boolean
  admin_user: string
}

export interface SSHPublicKeyCheck {
  user?: string
  path?: string
  found: boolean
  valid: boolean
  keys: number
  reason?: string
}

export interface SSHHardenResult {
  available: boolean
  reason?: string
  node_id?: string
  dry_run: boolean
  hostname: string
  config_path: string
  managed_path: string
  unit: string
  current_ports: number[]
  target_ports: number[]
  escape_ports: number[]
  escape_until?: string
  public_key: SSHPublicKeyCheck
  backup_dir?: string
  backup_files?: string[]
  changed: boolean
  reloaded: boolean
  rolled_back: boolean
  steps: string[]
  warnings?: string[]
}

async function read<T>(response: Response): Promise<T> {
  if (!response.ok) {
    let code = `http_${response.status}`
    let message = response.statusText
    try {
      const body = (await response.json()) as {
        error?: { code?: string; message?: string; msg?: string }
      }
      if (body.error?.code) code = body.error.code
      message = body.error?.message ?? body.error?.msg ?? message
    } catch {
      // A proxy answered with HTML; the status is all we have.
    }
    throw new Error(`${code}: ${message}`)
  }
  return (await response.json()) as T
}

export async function getSecurityBaseline(): Promise<SecurityBaseline> {
  return read<SecurityBaseline>(await fetch('/api/security/baseline'))
}

export async function getSecurityPorts(): Promise<PortsResult> {
  return read<PortsResult>(await fetch('/api/security/ports'))
}

export async function getSSHAudit(): Promise<SSHAudit> {
  return read<SSHAudit>(await fetch('/api/security/ssh/audit'))
}

export async function getFirewallStatus(): Promise<FirewallStatus> {
  return read<FirewallStatus>(await fetch('/api/security/firewall/status'))
}

export async function hardenSSH(
  input: SSHHardenInput,
  dryRun: boolean,
): Promise<SSHHardenResult> {
  const query = dryRun ? '?dry_run=1' : ''
  return read<SSHHardenResult>(
    await fetch(`/api/security/ssh/harden${query}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
  )
}

export async function getFirewallRules(): Promise<FirewallResult> {
  return read<FirewallResult>(await fetch('/api/security/firewall/rules'))
}

export async function planFirewallRule(input: FirewallRuleInput): Promise<FirewallResult> {
  return read<FirewallResult>(
    await fetch('/api/security/firewall/rules?dry_run=1', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
  )
}

export async function scheduleFirewallRule(input: FirewallRuleInput): Promise<FirewallResult> {
  return read<FirewallResult>(
    await fetch('/api/security/firewall/rules', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
  )
}

export async function getFirewallChange(id: string): Promise<FirewallResult> {
  return read<FirewallResult>(
    await fetch(`/api/security/firewall/changes/${encodeURIComponent(id)}`),
  )
}

export async function undoFirewallChange(id: string): Promise<FirewallResult> {
  return read<FirewallResult>(
    await fetch(`/api/security/firewall/changes/${encodeURIComponent(id)}/undo`, {
      method: 'POST',
    }),
  )
}
