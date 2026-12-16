// The read-only security center. One snapshot carries every section so the
// page cannot paint a port from one second and a certificate from another.
//
// P4a: the firewall rules/change and SSH hardening calls now use the node
// agent's v1 surface through the panel BFF (/api/v1/security/...), which answers
// the v1 envelope unwrapped by v1() below. The baseline, ports, SSH audit and
// firewall status reads still use the legacy /api/security routes: the agent has
// no v1 read surface for them yet.
import { ApiError, request } from '../api'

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

// P13-1: the read-only firewall inventory. The shapes below are a field-for-
// field copy of internal/firewallinventory/types.go (schema_version=1); the
// source-contract test in web/scripts/p13-firewall-inventory-ui.test.mjs reads
// both files and fails when a json tag and an interface field drift apart.
//
// A collection is always an array (never null) on the wire, so an empty
// section renders as empty instead of "unknown shape". Optional fields are the
// ones the DTO marks omitempty.
export interface FirewallInventoryBackend {
  name: string
  family: string
  installed: boolean
  version?: string
  implementation?: string
  service?: string
  service_active: boolean
  service_enabled: boolean
  persistence: string
  runtime_rules: boolean
  active: boolean
  rule_count: number
  reason?: string
}

export interface FirewallInventoryDefault {
  backend: string
  family: string
  table: string
  chain: string
  policy: string
  zone?: string
  default_zone?: boolean
}

export interface FirewallInventoryRule {
  ref: string
  backend: string
  family: string
  table: string
  chain: string
  direction: string
  action: string
  protocol: string
  ports?: string
  source?: string
  destination?: string
  in_interface?: string
  out_interface?: string
  comment?: string
  marker?: string
  managed: boolean
  docker?: boolean
  zone?: string
  default_zone?: boolean
  raw?: string
  // P13 metadata/status slice. These are panel facts about a managed marker;
  // an unmanaged rule carries none of them, and the page never fills a missing
  // time or status with a guess. created_at/updated_at/status_at are RFC3339.
  note?: string
  group_id?: string
  created_at?: string
  updated_at?: string
  status?: string
  status_at?: string
}

export interface FirewallInventoryForward {
  ref: string
  marker?: string
  backend: string
  family: string
  table: string
  chain: string
  protocol: string
  public_port?: string
  source?: string
  destination_ip?: string
  destination_port?: string
  comment?: string
  managed: boolean
  docker?: boolean
  raw?: string
  note?: string
  group_id?: string
  created_at?: string
  updated_at?: string
}

export interface FirewallInventoryDockerPort {
  container: string
  host_ip?: string
  host_port?: string
  container_port: string
  protocol: string
  published: boolean
  conflict: boolean
  rule_refs?: string[]
  warnings?: string[]
}

export interface FirewallInventoryConflict {
  code: string
  backends: string[]
  message: string
}

export interface FirewallInventory {
  schema_version: number
  generated_at: string
  hostname?: string
  available: boolean
  mode: string
  selected_backend?: string
  suggested_backend?: string
  configured_mode: string
  conflict: boolean
  conflicts: FirewallInventoryConflict[]
  backends: FirewallInventoryBackend[]
  defaults: FirewallInventoryDefault[]
  rules: FirewallInventoryRule[]
  forwards: FirewallInventoryForward[]
  docker_ports: FirewallInventoryDockerPort[]
  // The one local listener snapshot the status column was derived from. The
  // agent includes it only on an inventory that asked for it.
  scan?: FirewallPortScan
  warnings: string[]
}

// P13-2: the write capability probe. A P13-1 agent has no write routes and
// answers 404 here; the page keeps every write control disabled with that
// reason instead of guessing or pretending a request succeeded.
//
// P13 firewalld/nftables keeps the same shape: backends[] and management_modes[]
// now name five write targets. The agent's domain feature list also carries
// rules.firewalld, rules.nftables and forwards.nftables; the writes map is open
// on the wire, so the page honors a per-backend "rules.<backend>" or
// "forwards.<backend>" key if a later build publishes one, and otherwise falls
// back to the documented semantics of the backends named in backends[].
export interface FirewallCapabilities {
  schema_version: number
  // P13-3/P13-4 add the read/write maps, the management modes and the typed
  // confirm phrases. A P13-2 build has neither, so every add-on stays optional
  // and the page disables the matching control with a visible reason instead of
  // falling back to a guessed phrase.
  reads?: {
    inventory?: boolean
    capabilities?: boolean
    'persist.status'?: boolean
    export?: boolean
    scan?: boolean
    sync?: boolean
    'import.preview'?: boolean
    'takeover.preview'?: boolean
  }
  writes: {
    rules: boolean
    forwards: boolean
    persist: boolean
    enable?: boolean
    disable?: boolean
    ping?: boolean
    import?: boolean
    'backend.switch'?: boolean
    // P13 system takeover: a host-changing destructive write. It is not the
    // management-backend switch and the two controls stay separate.
    takeover?: boolean
    // Open map: optional per-backend feature keys ("rules.firewalld",
    // "forwards.nftables", ...) win over the documented backend semantics.
    [feature: string]: boolean | undefined
  }
  backends: string[]
  families: string[]
  directions: string[]
  actions: string[]
  protocols: string[]
  management_modes?: string[]
  configured_mode?: string
  management_backend?: string
  confirms?: {
    enable?: string
    disable?: string
    import?: string
    // "TAKE OVER <target>": a template, not a literal phrase. The page fills
    // in the chosen target and the agent checks the result exactly.
    takeover?: string
  }
  // The closed target set of POST /takeover. A build without takeover has no
  // key, and the page then never offers a target.
  takeover_targets?: string[]
  max_expansion: number
  max_import_groups?: number
  max_import_rules?: number
}

// P13 firewalld/nftables: both are real write targets. firewalld writes one
// dedicated policy per rule group; nftables writes its own inet saopanel table.
export type FirewallWriteBackend =
  | 'ufw'
  | 'iptables'
  | 'ip6tables'
  | 'firewalld'
  | 'nftables'
  | string
export type FirewallWriteFamily = 'ipv4' | 'ipv6' | 'both' | string
export type FirewallWriteDirection = 'in' | 'out' | string
export type FirewallWriteAction = 'allow' | 'deny' | string
export type FirewallWriteProtocol = 'tcp' | 'udp' | 'icmp' | 'all' | string

export interface FirewallRuleWriteInput {
  backend: FirewallWriteBackend
  family: FirewallWriteFamily
  direction: FirewallWriteDirection
  action: FirewallWriteAction
  protocol: FirewallWriteProtocol
  ports: string
  sources?: string[]
  note?: string
}

// One expanded host rule. The marker/id belongs to the whole group: DELETE
// takes the group id, never one expanded row.
export interface FirewallExpandedRule {
  family: string
  direction: string
  action: string
  protocol: string
  chain: string
  port?: string
  source: string
}

export interface FirewallPersistInput {
  backend: FirewallWriteBackend
}

// PersistResult is the honest persistence outcome embedded in every write
// response. saved=false means the rule is live but may vanish on reboot; the
// UI must not render it as success.
export interface FirewallPersistOutcome {
  attempted: boolean
  saved: boolean
  tool?: string
  path?: string
  detail?: string
}

// PersistResponse is the explicit POST /persist answer: the outcome is nested.
export interface FirewallPersistResult {
  schema_version: number
  backend: string
  persist: FirewallPersistOutcome
  warnings: string[]
}

export interface FirewallRuleWriteResult {
  schema_version: number
  id: string
  marker: string
  backend: string
  family: string
  direction: string
  action: string
  protocol: string
  ports: string
  sources: string[]
  note: string
  count: number
  rules: FirewallExpandedRule[]
  native?: string
  persist: FirewallPersistOutcome
  warnings: string[]
}

export interface FirewallRuleDeleteResult {
  schema_version: number
  id: string
  marker: string
  backend: string
  backends: string[]
  deleted: number
  persist: FirewallPersistOutcome
  warnings: string[]
}

export interface FirewallForwardWriteInput {
  // DNAT backends are iptables, ip6tables and nftables; firewalld and UFW
  // answer firewall_backend_unsupported, so the dialog never offers them.
  backend: 'iptables' | 'ip6tables' | 'nftables' | string
  family: 'ipv4' | 'ipv6' | string
  protocol: 'tcp' | 'udp' | string
  public_port: number
  destination_ip: string
  destination_port: number
  forward_rule?: boolean
  note?: string
}

export interface FirewallForwardWriteResult {
  schema_version: number
  id: string
  marker: string
  backend: string
  family: string
  protocol: string
  public_port: number
  destination_ip: string
  destination_port: number
  forward_rule: boolean
  ip_forward: boolean
  count: number
  rules: FirewallExpandedRule[]
  native?: string
  persist: FirewallPersistOutcome
  warnings: string[]
}

// P13-3/P13-4 wire shapes. Each interface is a field-for-field copy of the Go
// struct named in the comment; web/scripts/p13-firewall-ops-ui.test.mjs compares
// the json tags (including omitempty -> `?`) so the page cannot drift.
//
// FirewallToggleInput / ToggleRequest. guard_ports is optional: when the browser
// omits it the BFF injects the panel port plus 22 into the approval hash. The UI
// never guesses a port.
export interface FirewallToggleInput {
  backend: string
  confirm: string
  guard_ports?: number[]
}

export interface FirewallRollback {
  attempted: boolean
  ok: boolean
  detail?: string
}

export interface FirewallToggleResult {
  schema_version: number
  backend: string
  action: string
  was_enabled: boolean
  enabled: boolean
  changed: boolean
  guard_ports: number[]
  snapshot?: string
  snapshot_path?: string
  rollback: FirewallRollback
  warnings: string[]
}

// PingRequest / PingResult. enabled is a required pointer server-side: the UI
// always sends an explicit boolean.
export interface FirewallPingInput {
  enabled: boolean
}

export interface FirewallPingFamily {
  path: string
  before: string
  after: string
  changed: boolean
}

export interface FirewallSysctlPersist {
  attempted: boolean
  saved: boolean
  path?: string
  detail?: string
}

export interface FirewallPingResult {
  schema_version: number
  enabled: boolean
  ipv4: FirewallPingFamily
  ipv6?: FirewallPingFamily
  persist: FirewallSysctlPersist
  warnings: string[]
}

// BackendSwitchRequest / BackendSwitchResult. host_changed=false is the only
// value this phase produces: the selection changes the panel's write target and
// nothing else.
export interface FirewallBackendSwitchResult {
  schema_version: number
  previous: string
  mode: string
  host_changed: boolean
  warnings: string[]
}

// P13 system takeover: a field-for-field copy of internal/firewallrules/
// takeover_types.go. It is a different operation from the switch above: the
// host itself changes (snapshot, migrate marked rules, persist, enable the
// target, disable the active source, verify, roll back on failure). The target
// is never inferred, and apply needs the exact typed "TAKE OVER <target>".
export interface FirewallTakeoverRequest {
  // target is required on the wire (no omitempty); preview is the one caller
  // that may omit it, and then only reports blockers.target_required.
  target: string
  confirm?: string
  include_all?: boolean
  guard_ports?: number[]
}

export interface FirewallTakeoverCurrent {
  mode: string
  selected_backend?: string
  suggested_backend?: string
  configured_mode: string
  conflict: boolean
  active_backends: string[]
  conflicts: FirewallInventoryConflict[]
}

export interface FirewallTakeoverSnapshot {
  backend: string
  kind: string
  bytes: number
  path?: string
  ok: boolean
  detail?: string
}

export interface FirewallTakeoverGroup {
  marker: string
  group_id?: string
  source: string
  backend: string
  family: string
  direction: string
  action: string
  protocol: string
  ports?: string
  sources: string[]
  note?: string
  count: number
  unmanaged: boolean
  outcome: string
  reason?: string
}

// One DNAT row this build lists but does not migrate.
export interface FirewallTakeoverForward {
  marker?: string
  backend: string
  family: string
  public_port?: string
  managed: boolean
  reason: string
}

export interface FirewallTakeoverSummary {
  groups: number
  migrate: number
  skip_exists: number
  unsupported: number
  invalid: number
  rules: number
  unmanaged: number
  forwards_unsupported: number
}

export interface FirewallTakeoverGuard {
  ports: number[]
  ok: boolean
  missing: number[]
  source?: string
  detail?: string
}

export interface FirewallTakeoverPreview {
  schema_version: number
  generated_at: string
  target?: string
  supported: boolean
  valid: boolean
  current: FirewallTakeoverCurrent
  source_backends: string[]
  target_backend?: string
  target_active: boolean
  conflicts: FirewallInventoryConflict[]
  snapshots: FirewallTakeoverSnapshot[]
  snapshot_total_bytes: number
  groups: FirewallTakeoverGroup[]
  forwards: FirewallTakeoverForward[]
  summary: FirewallTakeoverSummary
  guard: FirewallTakeoverGuard
  persistence?: string
  blockers: string[]
  warnings: string[]
}

export interface FirewallTakeoverStep {
  step: string
  backend?: string
  ok: boolean
  detail?: string
}

// Partial=true means at least one inverse step failed or cannot be expressed;
// the page must never paint that as a clean rollback.
export interface FirewallTakeoverRollback {
  attempted: boolean
  ok: boolean
  partial: boolean
  steps: FirewallTakeoverStep[]
  detail?: string
}

export interface FirewallTakeoverResult {
  schema_version: number
  target: string
  previous_mode: string
  mode: string
  changed: boolean
  current: FirewallTakeoverCurrent
  snapshots: FirewallTakeoverSnapshot[]
  snapshot_total_bytes: number
  summary: FirewallTakeoverSummary
  created: string[]
  skipped: number
  persist: FirewallPersistOutcome
  steps: FirewallTakeoverStep[]
  rollback: FirewallTakeoverRollback
  warnings: string[]
}

// PersistStatusResponse / PersistStatus / PersistBackend. last_save is absent
// until the panel has attempted one save.
export interface FirewallPersistStatusRecord {
  backend: string
  attempted: boolean
  saved: boolean
  tool?: string
  path?: string
  detail?: string
  at: string
}

export interface FirewallPersistBackend {
  backend: string
  installed: boolean
  available: boolean
  tool?: string
  path?: string
  detail?: string
}

export interface FirewallPersistStatusResponse {
  schema_version: number
  last_save?: FirewallPersistStatusRecord
  backends: FirewallPersistBackend[]
  warnings: string[]
}

// PortScan / PortListener / PortRuleMatch. rules lists only managed rules whose
// port range covers the listener; an empty array means no managed rule matched.
export interface FirewallPortRuleMatch {
  ref: string
  marker?: string
  backend: string
  chain?: string
  direction: string
  action: string
}

export interface FirewallPortListener {
  protocol: string
  family: string
  address: string
  port: number
  process?: string
  docker?: boolean
  rules: FirewallPortRuleMatch[]
}

export interface FirewallPortScan {
  schema_version: number
  generated_at: string
  available: boolean
  tool?: string
  listeners: FirewallPortListener[]
  warnings: string[]
}

// ExportDoc / ExportRule / ExportForward / ExportSettings. GET /export wraps
// this in the v1 envelope; the browser downloads it as JSON.
export interface FirewallExportRule {
  marker?: string
  managed: boolean
  backend: string
  family: string
  table?: string
  chain?: string
  direction: string
  action: string
  protocol: string
  ports?: string
  source?: string
  destination?: string
  comment?: string
  note?: string
  ref?: string
  group_id?: string
  created_at?: string
  updated_at?: string
  status?: string
}

export interface FirewallExportForward {
  marker?: string
  managed: boolean
  backend: string
  family: string
  table?: string
  chain?: string
  protocol: string
  public_port?: string
  source?: string
  destination_ip?: string
  destination_port?: string
  comment?: string
  note?: string
  ref?: string
  forward_rule?: boolean
  group_id?: string
  created_at?: string
  updated_at?: string
}

export interface FirewallExportSettings {
  ping?: boolean
  ping_ipv6?: boolean
}

export interface FirewallExportDoc {
  format: string
  schema_version: number
  backend?: string
  configured_mode: string
  exported_at: string
  include_all: boolean
  rules: FirewallExportRule[]
  forwards: FirewallExportForward[]
  settings: FirewallExportSettings
  warnings: string[]
}

// ImportRequest and its nested rows. The apply request is the exported document
// with schema_version removed (ImportRequest has no such field) and confirm
// added; the UI's importPayload() performs that projection.
export interface FirewallImportRule {
  marker: string
  backend: string
  family: string
  table?: string
  chain?: string
  direction: string
  action: string
  protocol: string
  ports?: string
  source?: string
  sources?: string[]
  destination?: string
  note?: string
  comment?: string
  ref?: string
  managed?: boolean
  group_id?: string
  created_at?: string
  updated_at?: string
}

export interface FirewallImportForward {
  marker?: string
  backend: string
  family: string
  protocol: string
  public_port?: string
  destination_ip?: string
  destination_port?: string
  comment?: string
  note?: string
  forward_rule?: boolean
  managed?: boolean
  ref?: string
  group_id?: string
  created_at?: string
  updated_at?: string
}

export interface FirewallImportSettings {
  ping?: boolean
  ping_ipv6?: boolean
}

export interface FirewallImportRequest {
  format: string
  backend?: string
  confirm?: string
  include_unmanaged?: boolean
  include_all?: boolean
  // Turn an exported unmanaged iptables/ip6tables filter row into a managed
  // panel rule. Only the rows preview marks adoptable are written.
  adopt_unmanaged?: boolean
  configured_mode?: string
  exported_at?: string
  rules: FirewallImportRule[]
  forwards?: FirewallImportForward[]
  settings?: FirewallImportSettings
}

export interface FirewallImportGroupPreview {
  marker: string
  backend: string
  family: string
  direction: string
  action: string
  protocol: string
  ports: string
  sources: string[]
  note?: string
  count: number
  outcome: string
  reason?: string
  // "rule" (default) or "forward"; a forward group carries the DNAT
  // destination instead of a source list.
  kind?: string
  group_id?: string
  created_at?: string
  destination_ip?: string
  destination_port?: string
}

export interface FirewallImportSkip {
  marker?: string
  backend?: string
  ref?: string
  reason: string
}

// One unmanaged filter row and whether it can be adopted. A non-empty reason
// is the exact boundary, e.g. "不能接管：..." on the skipped list.
export interface FirewallImportAdoption {
  ref?: string
  backend: string
  family: string
  direction: string
  action: string
  protocol: string
  ports?: string
  source?: string
  adoptable: boolean
  reason?: string
}

export interface FirewallImportSummary {
  groups: number
  create: number
  skip_exists: number
  unmanaged: number
  unsupported: number
  invalid: number
  created?: number
  skipped?: number
  failed?: number
  forwards?: number
  forwards_out?: number
  adopt?: number
  adopted?: number
  companion?: number
}

export interface FirewallImportPreviewResult {
  schema_version: number
  format: string
  backend?: string
  valid: boolean
  groups: FirewallImportGroupPreview[]
  skipped?: FirewallImportSkip[]
  adoptions?: FirewallImportAdoption[]
  summary: FirewallImportSummary
  warnings: string[]
}

export interface FirewallImportResult {
  schema_version: number
  format: string
  backend?: string
  groups: FirewallImportGroupPreview[]
  skipped?: FirewallImportSkip[]
  summary: FirewallImportSummary
  persist: FirewallPersistOutcome
  warnings: string[]
}

// SyncReport / ManagedMarker / SyncIssue. Sync is a read-only reconciliation:
// it never rewrites, migrates or deletes a host rule.
export interface FirewallSyncManagedMarker {
  marker: string
  backends: string[]
  count: number
  rule_refs: string[]
  forward_refs?: string[]
}

export interface FirewallSyncIssue {
  code: string
  marker?: string
  ref?: string
  detail: string
}

export interface FirewallSyncReport {
  schema_version: number
  generated_at: string
  management_backend?: string
  configured_mode: string
  markers: FirewallSyncManagedMarker[]
  issues: FirewallSyncIssue[]
  warnings: string[]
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

const READ_TIMEOUT_MS = 30_000
// A firewall change and an SSH hardening pass may reload host services; the
// agent's own timeouts are shorter, so this only stops a stalled socket.
const WRITE_TIMEOUT_MS = 120_000

interface V1Error {
  code?: string
  message?: string
}

interface V1Envelope<T> {
  ok?: boolean
  data?: T
  error?: V1Error | null
}

// v1 keeps the ApiError contract of request(): a non-2xx is an ApiError, and a
// 200 that carries ok:false becomes the same error instead of empty data.
async function v1<T>(path: string, init: RequestInit = {}, timeoutMs = READ_TIMEOUT_MS): Promise<T> {
  const body = await request<V1Envelope<T>>(path, init, timeoutMs)
  if (!body || body.ok !== true || body.data === undefined) {
    throw new ApiError(
      200,
      body?.error?.code ?? 'internal',
      body?.error?.message ?? '安全请求失败',
    )
  }
  return body.data
}

// firewallRequestBody is the agent's closed request shape. confirm and
// plan_token stay in the browser: the signed approval replaces the panel's
// typed confirmation, and the agent's decoder rejects unknown fields. The agent
// also expects the panel-generated rule id and the guard ports it self-checks
// after applying; selecting those is a panel-side decision and is not wired
// here yet, so a plan or schedule today answers firewall_rule_invalid.
function firewallRequestBody(input: FirewallRuleInput): unknown {
  return {
    rule: {
      action: input.action,
      proto: input.proto,
      port: input.port,
      source: input.source,
    },
  }
}

export async function hardenSSH(
  input: SSHHardenInput,
  dryRun: boolean,
): Promise<SSHHardenResult> {
  // dry_run travels in the body: the agent reads it there, and the BFF only
  // mints an approval when the body says this is an apply. confirm is the
  // browser's typed gate and never crosses.
  return v1<SSHHardenResult>(
    '/api/v1/security/ssh',
    {
      method: 'POST',
      body: JSON.stringify({
        dry_run: dryRun,
        port: input.port,
        disable_root: input.disable_root,
        disable_password: input.disable_password,
        admin_user: input.admin_user,
      }),
    },
    WRITE_TIMEOUT_MS,
  )
}

export async function getFirewallRules(): Promise<FirewallResult> {
  return v1<FirewallResult>('/api/v1/security/firewall')
}

// The inventory is a separate read surface from the ufw-only managed rules:
// it answers on a host with no ufw, reading iptables/ip6tables, firewalld and
// nftables instead. It is read-only, so it stays on the ordinary read timeout
// and never asks for an approval.
export async function getFirewallInventory(): Promise<FirewallInventory> {
  return v1<FirewallInventory>('/api/v1/firewall/inventory')
}

// P13-2 writes. These are the exact agent contract as published by the
// firewall write slice; a panel without it answers 404 at capabilities and
// every control below stays disabled.
export async function getFirewallCapabilities(): Promise<FirewallCapabilities> {
  return v1<FirewallCapabilities>('/api/v1/firewall/capabilities')
}

export async function addFirewallRule(
  input: FirewallRuleWriteInput,
): Promise<FirewallRuleWriteResult> {
  return v1<FirewallRuleWriteResult>(
    '/api/v1/firewall/rules',
    { method: 'POST', body: JSON.stringify(input) },
    WRITE_TIMEOUT_MS,
  )
}

// confirm must equal id on the query: approval alone is not enough, and the
// browser never sends an approval token itself (the BFF mints it).
export async function deleteFirewallRule(
  id: string,
  confirm: string,
): Promise<FirewallRuleDeleteResult> {
  return v1<FirewallRuleDeleteResult>(
    `/api/v1/firewall/rules/${encodeURIComponent(id)}?confirm=${encodeURIComponent(confirm)}`,
    { method: 'DELETE' },
    WRITE_TIMEOUT_MS,
  )
}

export async function addFirewallForward(
  input: FirewallForwardWriteInput,
): Promise<FirewallForwardWriteResult> {
  return v1<FirewallForwardWriteResult>(
    '/api/v1/firewall/forwards',
    { method: 'POST', body: JSON.stringify(input) },
    WRITE_TIMEOUT_MS,
  )
}

export async function deleteFirewallForward(
  id: string,
  confirm: string,
): Promise<FirewallRuleDeleteResult> {
  return v1<FirewallRuleDeleteResult>(
    `/api/v1/firewall/forwards/${encodeURIComponent(id)}?confirm=${encodeURIComponent(confirm)}`,
    { method: 'DELETE' },
    WRITE_TIMEOUT_MS,
  )
}

export async function saveFirewallPersistence(
  backend: FirewallWriteBackend,
): Promise<FirewallPersistResult> {
  return v1<FirewallPersistResult>(
    '/api/v1/firewall/persist',
    { method: 'POST', body: JSON.stringify({ backend }) },
    WRITE_TIMEOUT_MS,
  )
}

// P13-3/P13-4 operations. Every path is the documented agent route proxied at
// the same shape by the BFF. The typed confirm phrases come from capabilities;
// the browser never mints or supplies an approval token.
export async function enableFirewall(
  input: FirewallToggleInput,
): Promise<FirewallToggleResult> {
  return v1<FirewallToggleResult>(
    '/api/v1/firewall/enable',
    { method: 'POST', body: JSON.stringify(input) },
    WRITE_TIMEOUT_MS,
  )
}

export async function disableFirewall(
  input: FirewallToggleInput,
): Promise<FirewallToggleResult> {
  return v1<FirewallToggleResult>(
    '/api/v1/firewall/disable',
    { method: 'POST', body: JSON.stringify(input) },
    WRITE_TIMEOUT_MS,
  )
}

// The ping switch is two fixed ICMP sysctls, never a UFW rule. The body carries
// an explicit boolean because the agent rejects a missing field.
export async function setFirewallPing(input: FirewallPingInput): Promise<FirewallPingResult> {
  return v1<FirewallPingResult>(
    '/api/v1/firewall/ping',
    { method: 'POST', body: JSON.stringify(input) },
    WRITE_TIMEOUT_MS,
  )
}

export async function getFirewallPersistStatus(): Promise<FirewallPersistStatusResponse> {
  return v1<FirewallPersistStatusResponse>('/api/v1/firewall/persist')
}

// scan/sync/import preview are POST reads: no approval token and no write.
export async function scanFirewallPorts(): Promise<FirewallPortScan> {
  return v1<FirewallPortScan>('/api/v1/firewall/scan', { method: 'POST' }, WRITE_TIMEOUT_MS)
}

export async function syncFirewall(): Promise<FirewallSyncReport> {
  return v1<FirewallSyncReport>('/api/v1/firewall/sync', { method: 'POST' }, WRITE_TIMEOUT_MS)
}

// The export GET takes the closed include_all flag; true adds unmanaged rows as
// read-only evidence, which the importer still refuses to apply.
export async function getFirewallExport(includeAll = false): Promise<FirewallExportDoc> {
  const query = includeAll ? 'true' : 'false'
  return v1<FirewallExportDoc>(`/api/v1/firewall/export?include_all=${query}`)
}

export async function previewFirewallImport(
  input: FirewallImportRequest,
): Promise<FirewallImportPreviewResult> {
  return v1<FirewallImportPreviewResult>(
    '/api/v1/firewall/import/preview',
    { method: 'POST', body: JSON.stringify(input) },
    WRITE_TIMEOUT_MS,
  )
}

export async function importFirewallRules(
  input: FirewallImportRequest,
): Promise<FirewallImportResult> {
  return v1<FirewallImportResult>(
    '/api/v1/firewall/import',
    { method: 'POST', body: JSON.stringify(input) },
    WRITE_TIMEOUT_MS,
  )
}

// The switch persists the panel's write target only; host_changed=false is the
// honest answer and the UI renders it as "management backend only".
export async function switchFirewallBackend(mode: string): Promise<FirewallBackendSwitchResult> {
  return v1<FirewallBackendSwitchResult>(
    '/api/v1/firewall/backend/switch',
    { method: 'POST', body: JSON.stringify({ mode }) },
    WRITE_TIMEOUT_MS,
  )
}

// System takeover. Preview is a read-shaped POST (no approval token, no host
// write); apply is destructive and carries the exact typed phrase the caller
// already validated. The browser never sends an approval token or guard_ports:
// the BFF injects the panel port plus 22 into the approval hash.
export async function previewFirewallTakeover(
  input: FirewallTakeoverRequest,
): Promise<FirewallTakeoverPreview> {
  return v1<FirewallTakeoverPreview>(
    '/api/v1/firewall/takeover/preview',
    { method: 'POST', body: JSON.stringify(input) },
    WRITE_TIMEOUT_MS,
  )
}

export async function takeOverFirewall(
  input: FirewallTakeoverRequest,
): Promise<FirewallTakeoverResult> {
  return v1<FirewallTakeoverResult>(
    '/api/v1/firewall/takeover',
    { method: 'POST', body: JSON.stringify(input) },
    WRITE_TIMEOUT_MS,
  )
}

export async function planFirewallRule(input: FirewallRuleInput): Promise<FirewallResult> {
  return v1<FirewallResult>(
    '/api/v1/security/firewall/plan',
    { method: 'POST', body: JSON.stringify(firewallRequestBody(input)) },
    WRITE_TIMEOUT_MS,
  )
}

export async function scheduleFirewallRule(input: FirewallRuleInput): Promise<FirewallResult> {
  return v1<FirewallResult>(
    '/api/v1/security/firewall/changes',
    { method: 'POST', body: JSON.stringify(firewallRequestBody(input)) },
    WRITE_TIMEOUT_MS,
  )
}

export async function getFirewallChange(id: string): Promise<FirewallResult> {
  return v1<FirewallResult>(
    `/api/v1/security/firewall/changes/${encodeURIComponent(id)}`,
  )
}

export async function undoFirewallChange(id: string): Promise<FirewallResult> {
  return v1<FirewallResult>(
    `/api/v1/security/firewall/changes/${encodeURIComponent(id)}/undo`,
    { method: 'POST' },
    WRITE_TIMEOUT_MS,
  )
}
