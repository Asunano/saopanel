// Pure model for the P13-3/P13-4 firewall operations. Everything here is
// derived from a real response or from the capability probe: an unavailable
// endpoint, a missing typed-confirm phrase or an unreadable ICMP setting turns
// the matching control off with a reason. Nothing in this file calls the API or
// invents a host state, so the script tests can execute it directly.
import type { StatusTone } from '../../components/ui'
import type {
  FirewallCapabilities,
  FirewallExportDoc,
  FirewallExportSettings,
  FirewallImportAdoption,
  FirewallImportForward,
  FirewallImportGroupPreview,
  FirewallImportRequest,
  FirewallImportRule,
  FirewallImportSettings,
  FirewallImportSummary,
  FirewallInventory,
  FirewallPingResult,
  FirewallPersistBackend,
  FirewallPersistStatusRecord,
  FirewallPersistStatusResponse,
  FirewallPortListener,
  FirewallPortRuleMatch,
  FirewallPortScan,
  FirewallSyncIssue,
  FirewallSyncReport,
  FirewallToggleResult,
} from '../../api/security'

export type FirewallConfirmKey = 'enable' | 'disable' | 'import'

// The agent publishes these phrases in capabilities. The constants are only a
// documented cross-check for tests and copy; the UI submits the capability
// value and stays disabled when the capability does not carry one.
export const FIREWALL_CONFIRMS: Record<FirewallConfirmKey, string> = {
  enable: 'ENABLE FIREWALL',
  disable: 'DISABLE FIREWALL',
  import: 'IMPORT FIREWALL RULES',
}

export const IMPORT_MAX_BYTES = 512 * 1024
export const IMPORT_MAX_GROUPS = 256
export const IMPORT_MAX_RULES = 1024

export const MANAGEMENT_MODES = [
  'auto',
  'ufw',
  'iptables',
  'ip6tables',
  'firewalld',
  'nftables',
]

/** confirmPhrase returns '' when the capability does not publish the phrase. */
export function confirmPhrase(
  capacities: FirewallCapabilities | null | undefined,
  key: FirewallConfirmKey,
): string {
  const value = capacities?.confirms?.[key]
  return typeof value === 'string' ? value.trim() : ''
}

export function readCapability(
  capacities: FirewallCapabilities | null | undefined,
  key: keyof NonNullable<FirewallCapabilities['reads']>,
): boolean {
  return capacities?.reads?.[key] === true
}

export function writeCapability(
  capacities: FirewallCapabilities | null | undefined,
  key: keyof FirewallCapabilities['writes'],
): boolean {
  return capacities?.writes?.[key] === true
}

/** gatedReason is the single shape every disabled control explains itself with. */
export function gatedReason(capError: string, allowed: boolean, message: string): string {
  if (capError) return capError
  if (!allowed) return message
  return ''
}

export interface FirewallToggleState {
  backend: string
  installed: boolean
  active: boolean
  action: 'enable' | 'disable' | ''
  expected: string
  reason: string
  guardWarning: string
  danger: boolean
}

/** firewallToggleState decides the one UFW switch the backend actually supports. */
export function firewallToggleState(
  inventory: FirewallInventory | null | undefined,
  capacities: FirewallCapabilities | null | undefined,
  capError = '',
): FirewallToggleState {
  const ufw = inventory?.backends.find((backend) => backend.name === 'ufw')
  const installed = ufw?.installed === true
  const active = ufw?.active === true
  const action = active ? 'disable' : 'enable'
  const expected = confirmPhrase(capacities, action)
  let reason = ''
  if (capError) reason = capError
  else if (!inventory) reason = '防火墙清单未加载'
  else if (!inventory.available) reason = '清单探测不可用；不能依据不完整结果启用或停用防火墙'
  else if (!ufw) reason = '清单没有 UFW 后端信息；本版本只支持 UFW 启用/停用'
  else if (!installed) reason = '主机没有安装 UFW；iptables/ip6tables 的启用会返回 422，本版本不修改默认策略'
  else if (ufw.reason && ufw.reason !== 'inactive') reason = `UFW 状态不可读（${ufw.reason}），不能安全切换`
  else if (!writeCapability(capacities, action)) reason = `后端能力没有声明 ${action} 写操作`
  else if (!expected) reason = '后端能力没有公布 typed confirm 短语，不能提交'
  const management = inventory?.configured_mode || 'auto'
  const outside = management !== 'auto' && management !== 'ufw'
  const guardWarning =
    action === 'enable'
      ? '启用前服务端会先读取 UFW 已配置规则，并要求面板端口与 22 端口已有放行规则；缺失时返回 firewall_guard_failed，不会执行 ufw --force enable。BFF 会注入 guard_ports=[面板端口,22]。仍请确认当前 SSH 端口不会被锁死。'
      : '停用只执行 ufw disable：现有规则保留但不再生效，主机会失去当前防护。不会删除规则，也不会修改默认策略。'
  return {
    backend: 'ufw',
    installed,
    active,
    action: reason ? '' : action,
    expected,
    reason,
    guardWarning: outside
      ? `${guardWarning} 当前管理后端是 ${management}；此开关只操作 UFW，不会切换管理后端，启用后检测可能报告后端冲突。`
      : guardWarning,
    danger: true,
  }
}

export interface FirewallToggleOutcome {
  tone: StatusTone
  text: string
  notes: string[]
}

export function toggleOutcome(result: FirewallToggleResult): FirewallToggleOutcome {
  const notes = [...(result.warnings ?? [])]
  if (result.snapshot_path) notes.push(`快照：${result.snapshot_path}`)
  if (result.rollback?.attempted) {
    notes.push(
      result.rollback.ok
        ? `已回滚：${result.rollback.detail || '状态已恢复'}`
        : `回滚失败：${result.rollback.detail || '需要人工检查 UFW'}`,
    )
  }
  let tone: StatusTone = 'success'
  let text = result.enabled ? 'UFW 已启用' : 'UFW 已停用'
  if (!result.changed) {
    tone = 'neutral'
    text = 'UFW 状态未变化（幂等）'
  }
  if (result.action === 'enable' && !result.enabled) {
    tone = 'danger'
    text = '启用未生效'
  }
  if (result.action === 'disable' && result.enabled) {
    tone = 'danger'
    text = '停用未生效'
  }
  return { tone, text, notes }
}

export interface FirewallPingView {
  allowed: boolean | null
  ipv6: boolean | null
  canToggle: boolean
  reason: string
  label: string
  detail: string
}

/** firewallPingView is built from the export snapshot, the only read that
 * carries the two ICMP sysctl values in this backend. */
export function firewallPingView(
  capacities: FirewallCapabilities | null | undefined,
  capError: string,
  allowed: boolean | null,
  ipv6: boolean | null,
): FirewallPingView {
  let reason = ''
  if (capError) reason = capError
  else if (!capacities) reason = 'P13-3 后端能力未加载'
  else if (!writeCapability(capacities, 'ping')) reason = '后端能力没有声明 ping 写操作'
  else if (allowed === null || allowed === undefined) {
    reason = '导出快照没有可读的 IPv4 ICMP 设置；不能猜测当前 ping 状态'
  }
  return {
    allowed,
    ipv6,
    canToggle: !reason,
    reason,
    label: allowed === null ? 'ping 状态未知' : allowed ? 'ping 已允许' : 'ping 已禁止',
    detail:
      allowed === null
        ? 'IPv4 不可读'
        : `IPv4 ${allowed ? '允许' : '禁止'} · IPv6 ${
            ipv6 === null ? '不可读' : ipv6 ? '允许' : '禁止'
          }`,
  }
}

export interface FirewallPingOutcome {
  tone: StatusTone
  text: string
  notes: string[]
}

export function pingOutcome(result: FirewallPingResult): FirewallPingOutcome {
  const notes = [...(result.warnings ?? [])]
  if (result.persist.attempted && !result.persist.saved) {
    notes.push(`未持久化：${result.persist.detail || '/etc/sysctl.d 写入失败'}`)
  }
  const ipv4 = `IPv4 ${result.ipv4.before}→${result.ipv4.after}`
  const ipv6 = result.ipv6
    ? ` · IPv6 ${result.ipv6.before}→${result.ipv6.after}`
    : ' · IPv6 未切换'
  return {
    tone: result.persist.attempted && !result.persist.saved ? 'danger' : 'success',
    text: `ping 已${result.enabled ? '允许' : '禁止'}（${ipv4}${ipv6}）`,
    notes,
  }
}

export function pingValueAllowed(value?: string): boolean | null {
  if (value === '0') return true
  if (value === '1') return false
  return null
}

export interface FirewallPersistView {
  tone: StatusTone
  text: string
  notes: string[]
}

export function persistRecordView(
  record: FirewallPersistStatusRecord | undefined,
): FirewallPersistView {
  if (!record) {
    return {
      tone: 'neutral',
      text: '尚无面板发起的保存记录',
      notes: ['saved=false 表示规则已生效但未持久化；重启后可能丢失。'],
    }
  }
  const where = record.path || record.tool || record.backend
  const notes = record.detail ? [record.detail] : []
  if (!record.saved) notes.push('规则已生效但未持久化，重启后可能丢失')
  return {
    tone: record.saved ? 'success' : 'danger',
    text: record.saved ? `已持久化 · ${where}` : `未持久化 · ${where}`,
    notes,
  }
}

export function persistBackendView(backend: FirewallPersistBackend): {
  tone: StatusTone
  text: string
} {
  if (!backend.installed) return { tone: 'neutral', text: '未安装保存工具；本版本不自动安装' }
  if (!backend.available) {
    return { tone: 'warning', text: backend.detail || '保存工具不可用' }
  }
  const target = [backend.tool, backend.path].filter(Boolean).join(' → ')
  return { tone: 'success', text: target || '可用' }
}

export function persistStatusWarnings(status: FirewallPersistStatusResponse | null): string[] {
  return status?.warnings ?? []
}

export interface FirewallSwitchView {
  modes: string[]
  configured: string
  canSwitch: boolean
  reason: string
  note: string
}

export function managementModeLabel(mode: string): string {
  switch (mode) {
    case '':
    case 'auto':
      return '自动识别'
    case 'ufw':
      return 'UFW'
    case 'iptables':
      return 'iptables'
    case 'ip6tables':
      return 'ip6tables'
    case 'firewalld':
      return 'firewalld'
    case 'nftables':
      return 'nftables'
    default:
      return mode || '未知'
  }
}

/** managementModeNote is the per-mode boundary shown next to the selection.
 * firewalld/nftables change the write target only: no service is started, no
 * ruleset is loaded and no existing rule is migrated. */
export function managementModeNote(mode: string): string {
  switch (mode) {
    case 'firewalld':
      return 'firewalld 模式只把面板写入目标改为 firewall-cmd 专用 policy；不会启动或 reload firewalld 服务，也不会修改 zone 默认策略。主机缺少 firewall-cmd 时，写入返回不支持。'
    case 'nftables':
      return 'nftables 模式只把面板写入目标改为 inet saopanel 表；不会加载 nft 规则集、不会 flush 或迁移现有表。主机缺少 nft 时，写入返回不支持。'
    default:
      return ''
  }
}

/** firewallSwitchView gates the management-backend dialog. It never offers a
 * system takeover: the backend result carries host_changed=false. */
export function firewallSwitchView(
  capacities: FirewallCapabilities | null | undefined,
  capError: string,
  inventory: FirewallInventory | null | undefined,
): FirewallSwitchView {
  const modes = (capacities?.management_modes ?? []).filter((mode) =>
    MANAGEMENT_MODES.includes(mode),
  )
  let reason = ''
  if (capError) reason = capError
  else if (!capacities) reason = 'P13-3 后端能力未加载'
  else if (!writeCapability(capacities, 'backend.switch')) {
    reason = '后端能力没有声明管理后端切换'
  } else if (modes.length === 0) {
    reason = '后端能力没有 management_modes'
  }
  return {
    modes,
    configured: inventory?.configured_mode || capacities?.configured_mode || 'auto',
    canSwitch: !reason,
    reason,
    note: '仅切换管理目标；不会停用或启用任何系统防火墙，不会 flush、迁移规则或修改默认策略。系统接管切换不在本阶段。firewalld/nftables 只改写入目标，不启动服务。',
  }
}

export function switchOutcome(result: {
  mode: string
  host_changed: boolean
  warnings: string[]
}): FirewallToggleOutcome {
  return {
    tone: result.host_changed ? 'warning' : 'success',
    text: result.host_changed
      ? `管理后端已切换为 ${managementModeLabel(result.mode)}；后端报告 host_changed=true，本阶段不提供系统接管，请人工核对主机防火墙。`
      : `管理后端已切换为 ${managementModeLabel(result.mode)}；host_changed=false，主机防火墙未变更。`,
    notes: [...(result.warnings ?? [])],
  }
}

// ---- export -------------------------------------------------------------

function pad(value: number, width = 2): string {
  return String(value).padStart(width, '0')
}

function utcStamp(date: Date): string {
  return (
    `${date.getUTCFullYear()}${pad(date.getUTCMonth() + 1)}${pad(date.getUTCDate())}` +
    `-${pad(date.getUTCHours())}${pad(date.getUTCMinutes())}${pad(date.getUTCSeconds())}`
  )
}

export function exportFileName(doc: FirewallExportDoc | null, now = new Date()): string {
  const exported = doc?.exported_at ? new Date(doc.exported_at) : null
  const date = exported && !Number.isNaN(exported.getTime()) ? exported : now
  return `saopanel-firewall-${utcStamp(date)}.json`
}

export function exportPingText(settings: FirewallExportSettings | undefined): string {
  if (!settings || settings.ping === undefined) return 'ping 状态未知'
  const v4 = settings.ping ? '允许' : '禁止'
  const v6 =
    settings.ping_ipv6 === undefined ? '不可读' : settings.ping_ipv6 ? '允许' : '禁止'
  return `ping IPv4 ${v4} · IPv6 ${v6}`
}

export interface FirewallExportSummary {
  rules: number
  managed: number
  unmanaged: number
  forwards: number
  ping: string
  includeAll: boolean
}

export function exportSummary(doc: FirewallExportDoc): FirewallExportSummary {
  const managed = doc.rules.filter((rule) => rule.managed).length
  return {
    rules: doc.rules.length,
    managed,
    unmanaged: doc.rules.length - managed,
    forwards: doc.forwards.length,
    ping: exportPingText(doc.settings),
    includeAll: doc.include_all,
  }
}

// ---- import -------------------------------------------------------------

export interface FirewallImportDoc {
  format: string
  schema_version?: number
  backend?: string
  configured_mode?: string
  exported_at?: string
  include_all?: boolean
  rules: FirewallImportRule[]
  forwards?: FirewallImportForward[]
  settings?: FirewallImportSettings
  warnings?: string[]
}

export interface FirewallImportParsed {
  doc: FirewallImportDoc | null
  error: string
}

export interface ImportLimits {
  maxGroups?: number
  maxRules?: number
  maxBytes?: number
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

/** parseImportDocument mirrors the importer's closed document format. Deeper
 * row validation stays on the server: the preview names each invalid row. */
export function parseImportDocument(raw: string, limits: ImportLimits = {}): FirewallImportParsed {
  const text = raw.trim()
  if (!text) return { doc: null, error: 'JSON 文件为空' }
  const maxBytes = limits.maxBytes ?? IMPORT_MAX_BYTES
  if (new TextEncoder().encode(raw).length > maxBytes) {
    return { doc: null, error: `文件超过 ${Math.round(maxBytes / 1024)} KiB 导入上限` }
  }
  let parsed: unknown
  try {
    parsed = JSON.parse(text)
  } catch {
    return { doc: null, error: '文件不是合法 JSON' }
  }
  if (!isObject(parsed)) return { doc: null, error: '导入文档必须是 JSON 对象' }
  if (parsed.format !== 'saopanel-firewall/v1') {
    return { doc: null, error: 'format 必须是 saopanel-firewall/v1' }
  }
  if (!Array.isArray(parsed.rules)) return { doc: null, error: '文档缺少 rules 数组' }
  for (const [index, rule] of parsed.rules.entries()) {
    if (!isObject(rule)) return { doc: null, error: `rules[${index}] 不是对象` }
  }
  if (parsed.forwards !== undefined && !Array.isArray(parsed.forwards)) {
    return { doc: null, error: 'forwards 必须是数组' }
  }
  for (const [index, forward] of (parsed.forwards ?? []).entries()) {
    if (!isObject(forward)) return { doc: null, error: `forwards[${index}] 不是对象` }
  }
  if (parsed.settings !== undefined && !isObject(parsed.settings)) {
    return { doc: null, error: 'settings 必须是对象' }
  }
  const doc = parsed as unknown as FirewallImportDoc
  const maxRules = limits.maxRules ?? IMPORT_MAX_RULES
  if (doc.rules.length > maxRules) {
    return { doc: null, error: `文档含 ${doc.rules.length} 条规则，超过单次 ${maxRules} 条上限` }
  }
  const groups = new Set(
    doc.rules.map((rule) => (typeof rule.marker === 'string' ? rule.marker.trim() : '')),
  )
  groups.delete('')
  const maxGroups = limits.maxGroups ?? IMPORT_MAX_GROUPS
  if (groups.size > maxGroups) {
    return { doc: null, error: `文档含 ${groups.size} 个标记组，超过单次 ${maxGroups} 组上限` }
  }
  return { doc, error: '' }
}

function defined<T extends object>(source: T, keys: Array<keyof T>): Partial<T> {
  const out: Partial<T> = {}
  for (const key of keys) {
    if (source[key] !== undefined) out[key] = source[key]
  }
  return out
}

const RULE_KEYS: Array<keyof FirewallImportRule> = [
  'marker',
  'backend',
  'family',
  'table',
  'chain',
  'direction',
  'action',
  'protocol',
  'ports',
  'source',
  'sources',
  'destination',
  'note',
  'comment',
  'ref',
  'managed',
  'group_id',
  'created_at',
  'updated_at',
]

const FORWARD_KEYS: Array<keyof FirewallImportForward> = [
  'marker',
  'backend',
  'family',
  'protocol',
  'public_port',
  'destination_ip',
  'destination_port',
  'comment',
  'note',
  'forward_rule',
  'managed',
  'ref',
  'group_id',
  'created_at',
  'updated_at',
]

/** importPayload projects a downloaded document onto ImportRequest: the Go
 * decoder is strict and ImportRequest has no schema_version/warnings field, so
 * sending the download verbatim would 422 on its own export. */
export function importPayload(
  doc: FirewallImportDoc,
  confirm = '',
  includeUnmanaged = false,
  adoptUnmanaged = false,
): FirewallImportRequest {
  const request: FirewallImportRequest = {
    format: doc.format,
    rules: doc.rules.map((rule) => defined(rule, RULE_KEYS) as FirewallImportRule),
  }
  if (doc.backend) request.backend = doc.backend
  if (confirm) request.confirm = confirm
  if (doc.configured_mode) request.configured_mode = doc.configured_mode
  if (doc.exported_at) request.exported_at = doc.exported_at
  if (doc.include_all) request.include_all = true
  if (includeUnmanaged) request.include_unmanaged = true
  if (adoptUnmanaged) request.adopt_unmanaged = true
  if (doc.forwards?.length) {
    request.forwards = doc.forwards.map(
      (forward) => defined(forward, FORWARD_KEYS) as FirewallImportForward,
    )
  }
  if (doc.settings) {
    const settings: FirewallImportSettings = {}
    if (doc.settings.ping !== undefined) settings.ping = doc.settings.ping
    if (doc.settings.ping_ipv6 !== undefined) settings.ping_ipv6 = doc.settings.ping_ipv6
    request.settings = settings
  }
  return request
}

export function importOutcomeLabel(outcome: string): string {
  switch (outcome) {
    case 'create':
      return '将创建'
    case 'created':
      return '已创建'
    case 'adopted':
      return '已接管'
    case 'skip_exists':
      return '已存在，跳过'
    case 'invalid':
      return '无效'
    case 'unknown':
      return '无法确认'
    case 'unsupported':
      return '不支持'
    default:
      return outcome || '未知'
  }
}

export function importOutcomeTone(outcome: string): StatusTone {
  switch (outcome) {
    case 'create':
    case 'created':
    case 'adopted':
      return 'success'
    case 'skip_exists':
      return 'info'
    case 'invalid':
      return 'danger'
    case 'unknown':
    case 'unsupported':
      return 'warning'
    default:
      return 'neutral'
  }
}

export interface ImportCountChip {
  key: string
  label: string
  value: number
  tone: StatusTone
}

export function importCountChips(summary: FirewallImportSummary): ImportCountChip[] {
  const chips: ImportCountChip[] = [
    { key: 'create', label: '将创建', value: summary.create, tone: 'success' },
    { key: 'skip_exists', label: '已存在', value: summary.skip_exists, tone: 'info' },
    { key: 'adopt', label: '可接管', value: summary.adopt ?? 0, tone: 'success' },
    { key: 'forwards', label: 'DNAT 转发', value: summary.forwards_out ?? 0, tone: 'info' },
    { key: 'invalid', label: '无效', value: summary.invalid, tone: 'danger' },
    { key: 'unmanaged', label: '未管理只读', value: summary.unmanaged, tone: 'warning' },
    { key: 'unsupported', label: '不支持', value: summary.unsupported, tone: 'warning' },
  ]
  return chips.filter((chip) => chip.key !== 'adopt' || chip.value > 0)
}

export function importPreviewBlocked(preview: {
  valid: boolean
  summary: FirewallImportSummary
  warnings: string[]
}): string {
  if (preview.valid) return ''
  if (preview.summary.invalid > 0 && preview.warnings.length) {
    return preview.warnings.join('；')
  }
  if (preview.summary.create + preview.summary.skip_exists + (preview.summary.adopt ?? 0) === 0) {
    return '预览没有可导入的受管规则'
  }
  return preview.warnings.length ? preview.warnings.join('；') : '预览未通过，应用会被拒绝'
}

export function importApplyOutcome(result: {
  summary: FirewallImportSummary
  persist: { attempted: boolean; saved: boolean; detail?: string }
  warnings: string[]
}): FirewallToggleOutcome {
  const notes = [...result.warnings]
  if (result.persist.attempted && !result.persist.saved) {
    notes.push(`未持久化：${result.persist.detail || '保存失败'}；重启后可能丢失`)
  }
  const created = result.summary.created ?? 0
  const skipped = result.summary.skipped ?? 0
  const failed = result.summary.failed ?? 0
  const adopted = result.summary.adopted ?? 0
  const forwardsIn = result.summary.forwards ?? 0
  if (adopted > 0) notes.push(`已接管 ${adopted} 条未管理规则为面板规则`)
  if (forwardsIn > 0) notes.push(`已写入 ${forwardsIn} 条 DNAT 转发`)
  let tone: StatusTone = 'success'
  if (failed > 0 || (result.persist.attempted && !result.persist.saved)) tone = 'danger'
  else if (created === 0 && adopted === 0 && forwardsIn === 0) tone = 'neutral'
  const parts: string[] = []
  if (created > 0) parts.push(`创建 ${created} 组`)
  if (adopted > 0) parts.push(`接管 ${adopted} 条`)
  if (forwardsIn > 0) parts.push(`转发 ${forwardsIn} 条`)
  return {
    tone,
    text:
      parts.length === 0
        ? `没有新建规则（跳过 ${skipped} 组）`
        : `${parts.join('，')}，跳过 ${skipped} 组${failed ? `，失败 ${failed} 组` : ''}`,
    notes,
  }
}

// ---- port scan ----------------------------------------------------------

export type FirewallPortFamily = 'ipv4' | 'ipv6' | 'both' | string

export function listenerFamilyLabel(family: FirewallPortFamily): string {
  if (family === 'ipv4') return 'IPv4'
  if (family === 'ipv6') return 'IPv6'
  if (family === 'both') return '双栈'
  return family || '未知'
}

export function listenerEndpoint(listener: FirewallPortListener): string {
  if (listener.address === '*' || listener.address === '0.0.0.0') {
    return `*:${listener.port}`
  }
  if (listener.family === 'ipv6' || listener.address.includes(':')) {
    return `[${listener.address}]:${listener.port}`
  }
  return `${listener.address}:${listener.port}`
}

export function listenerRuleText(rule: FirewallPortRuleMatch): string {
  const chain = rule.chain ? `/${rule.chain}` : ''
  const marker = rule.marker ? ` · ${rule.marker}` : ''
  return `${rule.backend}${chain} · ${rule.direction} · ${rule.action}${marker}`
}

export interface FirewallScanSummary {
  total: number
  ipv4: number
  ipv6: number
  both: number
  tcp: number
  udp: number
  docker: number
  matched: number
}

export function scanSummary(scan: FirewallPortScan | null): FirewallScanSummary {
  const listeners = scan?.listeners ?? []
  return {
    total: listeners.length,
    ipv4: listeners.filter((listener) => listener.family === 'ipv4').length,
    ipv6: listeners.filter((listener) => listener.family === 'ipv6').length,
    both: listeners.filter((listener) => listener.family === 'both').length,
    tcp: listeners.filter((listener) => listener.protocol === 'tcp').length,
    udp: listeners.filter((listener) => listener.protocol === 'udp').length,
    docker: listeners.filter((listener) => listener.docker).length,
    matched: listeners.filter((listener) => listener.rules.length > 0).length,
  }
}

export function scanToolText(scan: FirewallPortScan | null): string {
  if (!scan) return '尚未扫描'
  if (!scan.available) return '扫描不可用'
  return scan.tool === 'ss' ? 'ss -lntup' : '/proc/net 回退'
}

// ---- sync ---------------------------------------------------------------

export function syncIssueLabel(code: string): string {
  switch (code) {
    case 'malformed_marker':
      return '注释含 saopanel: 但标识不合法（按只读处理）'
    case 'marker_multi_backend':
      return '同一 marker 出现在多个逻辑后端'
    default:
      return code || '未知问题'
  }
}

export function syncIssueTone(issue: FirewallSyncIssue): StatusTone {
  return issue.code === 'malformed_marker' ? 'warning' : 'danger'
}

export interface FirewallSyncSummary {
  markers: number
  rules: number
  issues: number
  malformed: number
  multiBackend: number
}

export function syncSummary(report: FirewallSyncReport | null): FirewallSyncSummary {
  const markers = report?.markers ?? []
  const issues = report?.issues ?? []
  return {
    markers: markers.length,
    rules: markers.reduce((sum, marker) => sum + marker.count, 0),
    issues: issues.length,
    malformed: issues.filter((issue) => issue.code === 'malformed_marker').length,
    multiBackend: issues.filter((issue) => issue.code === 'marker_multi_backend').length,
  }
}

export function importGroupLabel(group: FirewallImportGroupPreview): string {
  const ports = group.ports || 'any'
  const sources = group.sources.length ? group.sources.join(', ') : '所有来源'
  return `${group.protocol}/${ports} · ${group.direction} · ${group.action} · ${sources}`
}

// ---- P13 metadata import: forwards, adoption, created time --------------

/** importRuleGroups keeps marker rows apart from DNAT forward rows; a forward
 * group carries destination_ip/destination_port instead of a source list. */
export function importRuleGroups(
  preview: { groups: FirewallImportGroupPreview[] },
): FirewallImportGroupPreview[] {
  return preview.groups.filter((group) => group.kind !== 'forward')
}

export function importForwardGroups(
  preview: { groups: FirewallImportGroupPreview[] },
): FirewallImportGroupPreview[] {
  return preview.groups.filter((group) => group.kind === 'forward')
}

/** importForwardLabel renders the DNAT destination the agent returned. */
export function importForwardLabel(group: FirewallImportGroupPreview): string {
  const host = group.destination_ip || '—'
  const target = group.destination_port ? `${host}:${group.destination_port}` : host
  return `${group.protocol}/${group.ports || 'any'} → ${target}`
}

/** importGroupMeta shows the metadata the document carried. A missing
 * created_at or note prints nothing; the page never fills one in. */
export function importGroupMeta(group: FirewallImportGroupPreview): string[] {
  const out: string[] = []
  if (group.note) out.push(`备注 ${group.note}`)
  if (group.created_at) out.push(`创建 ${timestampValue(group.created_at)}`)
  return out
}

function timestampValue(value: string): string {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString('zh-CN', { hour12: false })
}

export interface ImportAdoptionRow {
  key: string
  ref: string
  text: string
  adoptable: boolean
}

/** importAdoptionRows lists the rows preview marked adoptable. The skipped
 * list still carries every row it could not adopt, with the agent's reason. */
export function importAdoptionRows(preview: {
  adoptions?: FirewallImportAdoption[]
}): ImportAdoptionRow[] {
  return (preview.adoptions ?? []).map((adoption, index) => ({
    key: `${adoption.ref || adoption.backend}-${index}`,
    ref: adoption.ref || `${adoption.backend}:${adoption.direction}`,
    text: `${adoption.backend}/${adoption.direction} · ${adoption.protocol}/${
      adoption.ports || 'any'
    } · ${adoption.action} · ${adoption.source || '所有来源'}`,
    adoptable: adoption.adoptable,
  }))
}
