// Pure model for the P13-2 write dialogs. The browser shows the expansion the
// agent will perform (ports x sources x families), refuses anything over the
// backend cap, and turns the backend's own safety rules into visible warnings.
// Nothing here calls the API, so the script tests can execute it directly.
import type {
  FirewallCapabilities,
  FirewallForwardWriteInput,
  FirewallInventoryDockerPort,
  FirewallInventoryForward,
  FirewallInventoryRule,
  FirewallRuleWriteInput,
} from '../../api/security'

export const MAX_EXPANSION = 128
export const NOTE_MAX = 200
export const NOTE_MAX_BYTES = 200

// The five write targets of this build. firewalld and nftables are not aliases:
// each has its own marker carrier and its own persistence story.
export const FIREWALL_BACKENDS = ['ufw', 'iptables', 'ip6tables', 'firewalld', 'nftables']

export const BACKEND_LABELS: Record<string, string> = {
  ufw: 'UFW',
  iptables: 'iptables',
  ip6tables: 'ip6tables',
  firewalld: 'firewalld',
  nftables: 'nftables',
}

export interface FirewallRuleDraft {
  backend: string
  family: string
  direction: string
  action: string
  protocol: string
  ports: string
  sources: string
  note: string
}

export interface FirewallForwardDraft {
  backend: string
  family: string
  protocol: string
  public_port: string
  destination_ip: string
  destination_port: string
  forward_rule: boolean
  note: string
}

export interface FirewallRulePreview {
  valid: boolean
  submitBlocked: boolean
  error: string
  warnings: string[]
  portItems: string[]
  sourceItems: string[]
  sourceFamilies: Array<'ipv4' | 'ipv6' | ''>
  families: string[]
  count: number
  maxExpansion: number
}

export interface FirewallForwardPreview {
  valid: boolean
  submitBlocked: boolean
  error: string
  warnings: string[]
}

export interface RulePreviewOptions {
  maxExpansion?: number
  dockerPorts?: FirewallInventoryDockerPort[]
  // When supplied, the capability probe gates every option before the backend
  // semantics table does.
  capabilities?: FirewallCapabilities | null
}

// ---- per-backend capability model ---------------------------------------
//
// Availability comes from GET /v1/firewall/capabilities: a backend that the
// probe does not name is never offered. What an advertised backend can express
// comes from the P13 firewalld/nftables slice and is summarized here:
//
//   ufw        outbound no   DNAT no
//   iptables   outbound yes  DNAT yes (IPv4)
//   ip6tables  outbound yes  DNAT yes (IPv6)
//   firewalld  outbound yes  DNAT no
//   nftables   outbound yes  DNAT yes
//
// The writes map is an open map on the wire, so a future capability that adds
// "rules.<backend>" / "forwards.<backend>" wins over this table. Absent keys
// fall back to the semantics above instead of guessing support.
interface BackendSemantics {
  outbound: boolean
  forward: boolean
  families: string[]
  forwardFamilies: string[]
  warnings: string[]
}

const BACKEND_SEMANTICS: Record<string, BackendSemantics> = {
  ufw: {
    outbound: false,
    forward: false,
    families: ['ipv4', 'ipv6', 'both'],
    forwardFamilies: [],
    warnings: [
      'UFW 不支持出站规则；出站请选择 iptables、firewalld 或 nftables。',
      'UFW 不支持 DNAT；端口转发请选择 iptables、ip6tables 或 nftables。',
    ],
  },
  iptables: {
    outbound: true,
    forward: true,
    families: ['ipv4', 'ipv6', 'both'],
    forwardFamilies: ['ipv4'],
    warnings: ['iptables DNAT 只写 IPv4；IPv6 请选择 ip6tables 或 nftables。'],
  },
  ip6tables: {
    outbound: true,
    forward: true,
    families: ['ipv6'],
    forwardFamilies: ['ipv6'],
    warnings: ['ip6tables 只写 IPv6 规则。'],
  },
  firewalld: {
    outbound: true,
    forward: false,
    families: ['ipv4', 'ipv6', 'both'],
    forwardFamilies: [],
    warnings: [
      'firewalld 使用专用 policy（名字 s<16 hex>，target CONTINUE，priority -1）；不修改任何 zone 的默认策略，也不写 --direct。',
      'firewalld 不支持 DNAT（服务端返回 firewall_backend_unsupported）；端口转发请选择 nftables、iptables 或 ip6tables。',
    ],
  },
  nftables: {
    outbound: true,
    forward: true,
    families: ['ipv4', 'ipv6', 'both'],
    forwardFamilies: ['ipv4', 'ipv6'],
    warnings: [
      'nftables 写入专用 inet saopanel 表（input/output/forward/prerouting 链，policy accept）；不读取、不 flush 其他表，也不改默认策略。',
      'nftables 持久化片段写到 /etc/nftables.d/99-saopanel.nft；/etc/nftables.conf 未 include 该目录时响应 saved=false，重启后可能丢失。',
    ],
  },
}

export interface FirewallBackendCapability {
  backend: string
  label: string
  known: boolean
  advertised: boolean
  rules: boolean
  forward: boolean
  outbound: boolean
  families: string[]
  warnings: string[]
  ruleReason: string
  forwardReason: string
}

function backendKey(value: string): string {
  return (value || '').trim().toLowerCase()
}

function featureFlag(
  capabilities: FirewallCapabilities | null | undefined,
  key: string,
): boolean | undefined {
  const value = capabilities?.writes?.[key]
  return typeof value === 'boolean' ? value : undefined
}

/** backendCapability resolves one backend from the probe plus its semantics. */
export function backendCapability(
  capabilities: FirewallCapabilities | null | undefined,
  backend: string,
): FirewallBackendCapability {
  const key = backendKey(backend)
  const semantics = BACKEND_SEMANTICS[key]
  const known = Boolean(semantics)
  const advertised = capabilities ? capabilities.backends.map(backendKey).includes(key) : true
  const capsFamilies = capabilities?.families ?? []
  const capsDirections = capabilities?.directions ?? []
  const families = semantics
    ? semantics.families.filter(
        (family) => capsFamilies.length === 0 || capsFamilies.includes(family),
      )
    : []
  const rulesOverride = featureFlag(capabilities, `rules.${key}`)
  const forwardOverride = featureFlag(capabilities, `forwards.${key}`)
  const rules =
    known &&
    advertised &&
    (rulesOverride ?? (capabilities?.writes?.rules !== false))
  const forward =
    known &&
    advertised &&
    (forwardOverride ??
      (Boolean(semantics?.forward) && capabilities?.writes?.forwards !== false))
  const outbound =
    Boolean(semantics?.outbound) &&
    (capsDirections.length === 0 || capsDirections.includes('out'))
  const label = BACKEND_LABELS[key] ?? (key || '未知')
  let ruleReason = ''
  if (!known) ruleReason = `未知后端 ${key || '（空）'}；面板只支持 ${FIREWALL_BACKENDS.join('、')}`
  else if (!advertised) ruleReason = `后端能力没有声明 ${key}；规则不会发给它`
  else if (!rules) ruleReason = `后端能力没有声明 ${key} 规则写入`
  let forwardReason = ''
  if (!known) forwardReason = ruleReason
  else if (!advertised) forwardReason = `后端能力没有声明 ${key}；转发不会发给它`
  else if (!forward) {
    forwardReason = semantics?.forward
      ? '后端能力没有声明 DNAT 写入'
      : `${label} 不支持 DNAT；可用 iptables、ip6tables 或 nftables`
  } else if (capsDirections.length > 0 && !capsDirections.includes('in')) {
    forwardReason = '后端能力没有声明入站方向'
  }
  return {
    backend: key,
    label,
    known,
    advertised,
    rules,
    forward,
    outbound,
    families,
    warnings: semantics?.warnings ?? [],
    ruleReason,
    forwardReason,
  }
}

/** ruleBackendOptions offers only backends the probe advertises for rules. */
export function ruleBackendOptions(
  capabilities: FirewallCapabilities | null | undefined,
): FirewallBackendCapability[] {
  if (!capabilities || capabilities.writes?.rules === false) return []
  return capabilities.backends
    .map((name) => backendCapability(capabilities, name))
    .filter((capability) => capability.known && capability.rules)
}

/** forwardBackendOptions offers only DNAT-capable advertised backends. */
export function forwardBackendOptions(
  capabilities: FirewallCapabilities | null | undefined,
): FirewallBackendCapability[] {
  if (!capabilities || capabilities.writes?.forwards === false) return []
  return capabilities.backends
    .map((name) => backendCapability(capabilities, name))
    .filter((capability) => capability.known && capability.forward)
}

/** familyOptionsFor intersects the capability families with backend limits. */
export function familyOptionsFor(
  capabilities: FirewallCapabilities | null | undefined,
  backend: string,
): string[] {
  return backendCapability(capabilities, backend).families
}

export function directionOptionsFor(
  capabilities: FirewallCapabilities | null | undefined,
  backend: string,
): string[] {
  const capability = backendCapability(capabilities, backend)
  const directions = capabilities?.directions?.length ? capabilities.directions : ['in', 'out']
  return ['in', 'out'].filter(
    (direction) => directions.includes(direction) && (direction === 'in' || capability.outbound),
  )
}

export function actionOptionsFor(
  capabilities: FirewallCapabilities | null | undefined,
): string[] {
  const actions = capabilities?.actions?.length ? capabilities.actions : ['allow', 'deny']
  return ['allow', 'deny'].filter((action) => actions.includes(action))
}

export function protocolOptionsFor(
  capabilities: FirewallCapabilities | null | undefined,
): string[] {
  const protocols = capabilities?.protocols?.length
    ? capabilities.protocols
    : ['tcp', 'udp', 'icmp', 'all']
  return ['tcp', 'udp', 'icmp', 'all'].filter((protocol) => protocols.includes(protocol))
}

/** forwardFamilies lists the families a DNAT backend accepts, narrowed by the
 * capability probe when it supplies a families list. */
export function forwardFamilies(
  backend: string,
  capabilities?: FirewallCapabilities | null,
): string[] {
  const semantics = BACKEND_SEMANTICS[backendKey(backend)]
  if (!semantics?.forward) return []
  const capsFamilies = capabilities?.families ?? []
  return semantics.forwardFamilies.filter(
    (family) => capsFamilies.length === 0 || capsFamilies.includes(family),
  )
}

export function familyOptionLabel(family: string): string {
  switch (family) {
    case 'ipv4':
      return 'IPv4'
    case 'ipv6':
      return 'IPv6'
    case 'both':
      return '双栈（IPv4 + IPv6）'
    default:
      return family || '未知'
  }
}

export function directionOptionLabel(direction: string): string {
  return direction === 'out' ? '出站（高风险）' : '入站'
}

export interface FirewallSelectOption {
  label: string
  value: string
}

function selectOptions(values: string[], label: (value: string) => string): FirewallSelectOption[] {
  return values.map((value) => ({ label: label(value), value }))
}

/** The five builders below are the dialogs' option lists: capability first,
 * backend semantics second, no hardcoded fallback list in the component. */
export function ruleBackendSelectOptions(
  capabilities: FirewallCapabilities | null | undefined,
): FirewallSelectOption[] {
  return ruleBackendOptions(capabilities).map((capability) => ({
    label: capability.label,
    value: capability.backend,
  }))
}

export function familySelectOptions(
  capabilities: FirewallCapabilities | null | undefined,
  backend: string,
): FirewallSelectOption[] {
  return selectOptions(familyOptionsFor(capabilities, backend), familyOptionLabel)
}

export function directionSelectOptions(
  capabilities: FirewallCapabilities | null | undefined,
  backend: string,
): FirewallSelectOption[] {
  return selectOptions(directionOptionsFor(capabilities, backend), directionOptionLabel)
}

export function actionSelectOptions(
  capabilities: FirewallCapabilities | null | undefined,
): FirewallSelectOption[] {
  return selectOptions(actionOptionsFor(capabilities), actionOptionLabel)
}

export function protocolSelectOptions(
  capabilities: FirewallCapabilities | null | undefined,
): FirewallSelectOption[] {
  return selectOptions(protocolOptionsFor(capabilities), protocolOptionLabel)
}

export function forwardBackendSelectOptions(
  capabilities: FirewallCapabilities | null | undefined,
): FirewallSelectOption[] {
  return forwardBackendOptions(capabilities).map((capability) => ({
    label: capability.label,
    value: capability.backend,
  }))
}

export function actionOptionLabel(action: string): string {
  return action === 'deny' ? '拒绝' : '放行'
}

export function protocolOptionLabel(protocol: string): string {
  switch (protocol) {
    case 'tcp':
      return 'TCP'
    case 'udp':
      return 'UDP'
    case 'icmp':
      return 'ICMP'
    case 'all':
      return '全部协议'
    default:
      return protocol || '未知'
  }
}

function splitList(raw: string): string[] {
  return raw
    .split(/[\n,;]+/)
    .map((item) => item.trim())
    .filter(Boolean)
}

function isIPv4Address(value: string): boolean {
  const parts = value.split('.')
  if (parts.length !== 4) return false
  return parts.every((part) => /^\d{1,3}$/.test(part) && Number(part) <= 255)
}

function isIPv6Address(value: string): boolean {
  if (!value.includes(':') || !/^[0-9a-fA-F:.]+$/.test(value)) return false
  const halves = value.split('::')
  if (halves.length > 2) return false
  const head = halves[0] ? halves[0].split(':') : []
  const tail = halves[1] ? halves[1].split(':') : []
  const groups = [...head, ...tail].filter(Boolean)
  if (groups.some((group) => !/^[0-9a-fA-F]{1,4}$/.test(group))) return false
  if (halves.length === 2) return groups.length < 8
  return groups.length === 8
}

function addressFamily(value: string): 'ipv4' | 'ipv6' | '' {
  if (isIPv4Address(value)) return 'ipv4'
  if (isIPv6Address(value)) return 'ipv6'
  return ''
}

/** normalizeSource accepts one IP or CIDR and reports the family it belongs to. */
export function normalizeSource(raw: string): { value: string; family: 'ipv4' | 'ipv6' | '' } {
  const value = raw.trim()
  if (!value) return { value: '', family: '' }
  const slash = value.lastIndexOf('/')
  if (slash >= 0) {
    const address = value.slice(0, slash)
    const prefix = value.slice(slash + 1)
    const family = addressFamily(address)
    if (!family || !/^\d{1,3}$/.test(prefix)) return { value, family: '' }
    const limit = family === 'ipv4' ? 32 : 128
    if (Number(prefix) > limit) return { value, family: '' }
    return { value, family }
  }
  return { value, family: addressFamily(value) }
}

function splitPortToken(token: string): { from: number; to: number } | null {
  const match = token.match(/^(\d{1,5})(?:-(\d{1,5}))?$/)
  if (!match) return null
  const from = Number(match[1])
  const to = match[2] ? Number(match[2]) : from
  if (from < 1 || from > 65535 || to < 1 || to > 65535 || from > to) return null
  return { from, to }
}

/** parsePorts keeps range tokens as one item: the backend applies a range as
 * one host rule, and the expansion budget counts rule items, not each port. */
export function parsePorts(raw: string): { items: string[]; error: string } {
  const items = splitList(raw)
  if (items.length === 0) return { items: [], error: 'TCP/UDP 规则至少需要一个端口或端口范围' }
  for (const item of items) {
    if (!splitPortToken(item)) {
      return { items: [], error: `端口项 ${item} 不合法；示例 80,443,8000-8010` }
    }
  }
  return { items: [...new Set(items)], error: '' }
}

function blank(value: string): boolean {
  return !value.trim()
}

/** noteError mirrors the backend's normalizeNote: trim, 200 runes, 200 bytes,
 * no marker prefix, no quote/backslash/control characters. */
export function noteError(raw: string): string {
  const note = raw.trim()
  if (!note) return ''
  if ([...note].length > NOTE_MAX) return `备注最多 ${NOTE_MAX} 个字符`
  if (new TextEncoder().encode(note).length > NOTE_MAX_BYTES) {
    return `备注最多 ${NOTE_MAX_BYTES} 字节（UTF-8）；请缩短中文或符号`
  }
  if (note.toLowerCase().includes('saopanel:')) return '备注不能包含 saopanel: 标记前缀'
  if (/["\\\u0000-\u001f\u007f-\u009f]/.test(note)) {
    return '备注不能包含引号、反斜杠或控制字符'
  }
  return ''
}

function ruleBlocked(
  error: string,
  maxExpansion: number,
  warnings: string[] = [],
  families: string[] = [],
  portItems: string[] = [],
  sourceItems: string[] = [],
  sourceFamilies: Array<'ipv4' | 'ipv6' | ''> = [],
): FirewallRulePreview {
  return {
    valid: false,
    submitBlocked: true,
    error,
    warnings,
    portItems,
    sourceItems,
    sourceFamilies,
    families,
    count: 0,
    maxExpansion,
  }
}

/** previewRuleDraft is the dialog's single source of truth for validity. */
export function previewRuleDraft(
  draft: FirewallRuleDraft,
  options: RulePreviewOptions = {},
): FirewallRulePreview {
  const maxExpansion = options.maxExpansion ?? MAX_EXPANSION
  const warnings: string[] = []
  const capabilities = options.capabilities
  const capability = backendCapability(capabilities, draft.backend)
  const families =
    draft.family === 'both' ? ['ipv4', 'ipv6'] : draft.family ? [draft.family] : []
  const anyPort = draft.protocol === 'icmp' || draft.protocol === 'all'
  if (!capability.known) {
    return ruleBlocked(capability.ruleReason || '未知后端', maxExpansion)
  }
  if (!capability.advertised) {
    return ruleBlocked(capability.ruleReason, maxExpansion)
  }
  if (!capability.rules) {
    return ruleBlocked(capability.ruleReason || '后端声明规则写入不可用', maxExpansion)
  }
  if (!['ipv4', 'ipv6', 'both'].includes(draft.family)) {
    return ruleBlocked('地址族必须是 ipv4、ipv6 或 both', maxExpansion)
  }
  if (capabilities?.families?.length && !capabilities.families.includes(draft.family)) {
    return ruleBlocked(`后端能力没有声明地址族 ${draft.family}`, maxExpansion)
  }
  if (!capability.families.includes(draft.family)) {
    if (draft.backend === 'ip6tables') {
      return ruleBlocked(
        'ip6tables 只接受 family=ipv6；IPv4/双栈请选择 iptables、firewalld 或 nftables',
        maxExpansion,
      )
    }
    return ruleBlocked(`后端 ${draft.backend} 不支持地址族 ${draft.family}`, maxExpansion)
  }
  if (!['in', 'out'].includes(draft.direction)) {
    return ruleBlocked('方向必须是 in 或 out', maxExpansion)
  }
  if (capabilities?.directions?.length && !capabilities.directions.includes(draft.direction)) {
    return ruleBlocked(`后端能力没有声明方向 ${draft.direction}`, maxExpansion)
  }
  if (draft.direction === 'out' && !capability.outbound) {
    return ruleBlocked(
      'UFW 后端不支持出站规则（服务端会返回 422）；请改用 iptables、firewalld 或 nftables，或仅入站',
      maxExpansion,
    )
  }
  if (!['allow', 'deny'].includes(draft.action)) {
    return ruleBlocked('策略必须是 allow 或 deny', maxExpansion)
  }
  if (capabilities?.actions?.length && !capabilities.actions.includes(draft.action)) {
    return ruleBlocked(`后端能力没有声明策略 ${draft.action}`, maxExpansion)
  }
  if (!['tcp', 'udp', 'icmp', 'all'].includes(draft.protocol)) {
    return ruleBlocked('协议必须是 tcp、udp、icmp 或 all', maxExpansion)
  }
  if (capabilities?.protocols?.length && !capabilities.protocols.includes(draft.protocol)) {
    return ruleBlocked(`后端能力没有声明协议 ${draft.protocol}`, maxExpansion)
  }

  let portItems: string[] = []
  if (anyPort) {
    if (!blank(draft.ports)) {
      return ruleBlocked('ICMP / 全部协议不接受端口；请清空端口字段', maxExpansion, warnings, families)
    }
  } else {
    const parsed = parsePorts(draft.ports)
    if (parsed.error) {
      return ruleBlocked(parsed.error, maxExpansion, warnings, families)
    }
    portItems = parsed.items
  }

  const rawSources = [...new Set(splitList(draft.sources))]
  const explicitSources = rawSources.length > 0
  const sourceItems = explicitSources ? rawSources : ['']
  const sourceFamilies: Array<'ipv4' | 'ipv6' | ''> = []
  for (const source of sourceItems) {
    if (!source) {
      sourceFamilies.push('')
      continue
    }
    if (source.toLowerCase() === 'any') {
      return ruleBlocked('来源不能使用 any；留空表示任意地址', maxExpansion, warnings, families, portItems, sourceItems)
    }
    const normalized = normalizeSource(source)
    if (!normalized.family) {
      return ruleBlocked(
        `来源 ${source} 不是合法的 IPv4/IPv6 地址或 CIDR`,
        maxExpansion, warnings, families, portItems, sourceItems,
      )
    }
    sourceFamilies.push(normalized.family)
    if (draft.family === 'ipv4' && normalized.family !== 'ipv4') {
      return ruleBlocked(
        `来源 ${source} 是 IPv6，与地址族 IPv4 不匹配`,
        maxExpansion, warnings, families, portItems, sourceItems,
      )
    }
    if (draft.family === 'ipv6' && normalized.family !== 'ipv6') {
      return ruleBlocked(
        `来源 ${source} 是 IPv4，与地址族 IPv6 不匹配`,
        maxExpansion, warnings, families, portItems, sourceItems,
      )
    }
  }

  const noteProblem = noteError(draft.note)
  if (noteProblem) {
    return ruleBlocked(noteProblem, maxExpansion, warnings, families, portItems, sourceItems, sourceFamilies)
  }

  if (draft.direction === 'out') {
    warnings.push('出站规则可能切断面板、SSH、DNS 或系统更新；请先确认管理通道仍被放行。')
  }
  if (draft.action === 'deny') {
    warnings.push('拒绝规则会阻断匹配流量；确认没有覆盖 SSH、面板或健康检查端口。')
  }
  if (anyPort && draft.action === 'deny') {
    warnings.push('拒绝 ICMP/全部协议会影响范围外的所有端口，风险高于按端口拒绝。')
  }

  const ports = new Set(portItems.map((item) => splitPortToken(item)))
  for (const port of options.dockerPorts ?? []) {
    if (!port.published || !port.host_port) continue
    if (port.protocol && port.protocol !== draft.protocol) continue
    const target = Number(port.host_port)
    const hit = [...ports].some(
      (range) => range && target >= range.from && target <= range.to,
    )
    if (hit) {
      warnings.push(
        `端口 ${port.host_port}/${port.protocol} 已由 Docker 容器 ${port.container} 发布；INPUT 规则可能无法限制 Docker 流量。`,
      )
    }
  }

  const familyCounts = families.map((family) => {
    if (!explicitSources) return 1
    return sourceFamilies.filter((sourceFamily) => sourceFamily === family).length
  })
  const count = Math.max(1, portItems.length) * familyCounts.reduce((sum, value) => sum + value, 0)
  if (count > maxExpansion) {
    return {
      valid: false,
      submitBlocked: true,
      error: `预计展开 ${count} 条，超过后端上限 ${maxExpansion}；请减少端口或来源`,
      warnings,
      portItems,
      sourceItems,
      sourceFamilies,
      families,
      count,
      maxExpansion,
    }
  }

  return {
    valid: true,
    submitBlocked: false,
    error: '',
    warnings,
    portItems,
    sourceItems,
    sourceFamilies,
    families,
    count,
    maxExpansion,
  }
}

/** expansionRows shows what will be created, capped for the dialog preview. */
export function expansionRows(
  draft: FirewallRuleDraft,
  preview: FirewallRulePreview,
  limit = 16,
): string[] {
  if (!preview.valid) return []
  const families = preview.families.length ? preview.families : ['ipv4']
  const ports = preview.portItems.length ? preview.portItems : ['any']
  const explicitSources = preview.sourceItems.some(Boolean)
  const rows: string[] = []
  for (const family of families) {
    const matching = preview.sourceItems.filter(
      (_, index) => preview.sourceFamilies[index] === family,
    )
    const list = matching.length ? matching : explicitSources ? [] : ['']
    for (const source of list) {
      for (const port of ports) {
        const where = source || (family === 'ipv6' ? '::/0' : '0.0.0.0/0')
        rows.push(`${draft.action} ${draft.protocol}/${port} ${draft.direction} ${family} from ${where}`)
        if (rows.length >= limit) return rows
      }
    }
  }
  return rows
}

// ---- DNAT -----------------------------------------------------------------

/** previewForwardDraft validates the DNAT dialog. UFW and firewalld are not
 * DNAT backends; nftables and both iptables families are. */
export function previewForwardDraft(
  draft: FirewallForwardDraft,
  options: { maxExpansion?: number; capabilities?: FirewallCapabilities | null } = {},
): FirewallForwardPreview {
  const warnings: string[] = []
  const capabilities = options.capabilities
  const capability = backendCapability(capabilities, draft.backend)
  if (!capability.known || !capability.advertised || !capability.forward) {
    return {
      valid: false,
      submitBlocked: true,
      error:
        capability.forwardReason ||
        '端口转发只支持 iptables、ip6tables 或 nftables；UFW 与 firewalld 不支持 DNAT',
      warnings,
    }
  }
  if (capabilities?.families?.length && !capabilities.families.includes(draft.family)) {
    return {
      valid: false,
      submitBlocked: true,
      error: `后端能力没有声明地址族 ${draft.family}`,
      warnings,
    }
  }
  if (draft.destination_ip.includes('/')) {
    return {
      valid: false,
      submitBlocked: true,
      error: '目标 IP 必须是单个地址，不能是 CIDR',
      warnings,
    }
  }
  const destination = normalizeSource(draft.destination_ip)
  if (!destination.family) {
    return {
      valid: false,
      submitBlocked: true,
      error: '目标 IP 不是合法的 IPv4/IPv6 地址',
      warnings,
    }
  }
  if (draft.backend === 'iptables' && draft.family !== 'ipv4') {
    return {
      valid: false,
      submitBlocked: true,
      error: 'iptables 只接受 IPv4；IPv6 请选择 ip6tables 或 nftables',
      warnings,
    }
  }
  if (draft.backend === 'ip6tables' && draft.family !== 'ipv6') {
    return {
      valid: false,
      submitBlocked: true,
      error: 'ip6tables 只接受 IPv6；IPv4 请选择 iptables 或 nftables',
      warnings,
    }
  }
  if (
    draft.backend === 'nftables' &&
    draft.family !== 'ipv4' &&
    draft.family !== 'ipv6'
  ) {
    return {
      valid: false,
      submitBlocked: true,
      error: 'nftables DNAT 的地址族必须是 ipv4 或 ipv6',
      warnings,
    }
  }
  if (draft.family !== destination.family) {
    return {
      valid: false,
      submitBlocked: true,
      error: `目标 IP 是 ${destination.family}，地址族必须选择 ${destination.family}`,
      warnings,
    }
  }
  const publicPort = Number(draft.public_port)
  const destinationPort = Number(draft.destination_port)
  if (!Number.isInteger(publicPort) || publicPort < 1 || publicPort > 65535) {
    return {
      valid: false,
      submitBlocked: true,
      error: '公网端口必须在 1..65535',
      warnings,
    }
  }
  if (!Number.isInteger(destinationPort) || destinationPort < 1 || destinationPort > 65535) {
    return {
      valid: false,
      submitBlocked: true,
      error: '目标端口必须在 1..65535',
      warnings,
    }
  }
  if (draft.protocol !== 'tcp' && draft.protocol !== 'udp') {
    return {
      valid: false,
      submitBlocked: true,
      error: 'DNAT 只支持 TCP 或 UDP',
      warnings,
    }
  }
  const noteProblem = noteError(draft.note)
  if (noteProblem) {
    return {
      valid: false,
      submitBlocked: true,
      error: noteProblem,
      warnings,
    }
  }
  if (draft.backend === 'nftables') {
    warnings.push(
      'nftables DNAT 写入专用 inet saopanel 表的 nat prerouting 链和可选 forward 链；需要内核 >= 5.2 的 inet NAT，不支持时服务端返回 firewall_apply_failed。',
    )
    warnings.push(
      'nft forward accept 只在本表 forward 链生效；其他表的 FORWARD DROP 或默认策略仍可能拦截转发。',
    )
  }
  if (!draft.forward_rule) {
    warnings.push('未勾选配套 FORWARD 接受规则；目标主机可能仍被 FORWARD 默认策略拒绝。')
  }
  warnings.push('面板只读取 ip_forward，不会替你修改；为 0 时转发不会生效。')
  const maxExpansion = options.maxExpansion ?? MAX_EXPANSION
  if (maxExpansion < 2) {
    return {
      valid: false,
      submitBlocked: true,
      error: `后端展开上限 ${maxExpansion} 小于 DNAT 所需的 ${draft.forward_rule ? 2 : 1} 条`,
      warnings,
    }
  }
  return { valid: true, submitBlocked: false, error: '', warnings }
}

/** ruleRequest is the exact POST /v1/firewall/rules body for a valid draft.
 * firewalld and nftables send the same closed shape; only backend differs. */
export function ruleRequest(draft: FirewallRuleDraft): FirewallRuleWriteInput {
  const anyPort = draft.protocol === 'icmp' || draft.protocol === 'all'
  // The backend splits ports on commas only, so the multi-line editor input is
  // normalized back to one comma-separated list before it leaves the browser.
  const ports = anyPort ? '' : parsePorts(draft.ports).items.join(',')
  return {
    backend: draft.backend,
    family: draft.family,
    direction: draft.direction,
    action: draft.action,
    protocol: draft.protocol,
    ports,
    sources: [...new Set(splitList(draft.sources))],
    note: draft.note.trim(),
  }
}

/** forwardRequest is the exact POST /v1/firewall/forwards body for a valid
 * draft; nftables uses the same fields as iptables. */
export function forwardRequest(draft: FirewallForwardDraft): FirewallForwardWriteInput {
  return {
    backend: draft.backend,
    family: draft.family,
    protocol: draft.protocol,
    public_port: Number(draft.public_port),
    destination_ip: draft.destination_ip.trim(),
    destination_port: Number(draft.destination_port),
    forward_rule: draft.forward_rule,
    note: draft.note.trim(),
  }
}

/** markerHex reads the 16-hex panel id from a bare marker or saopanel: comment. */
export function markerHex(value?: string): string {
  const text = (value ?? '').trim()
  const match = text.match(/(?:saopanel:)?([0-9a-fA-F]{16})/)
  return match ? match[1].toLowerCase() : ''
}

/** noteFromComment removes the marker prefix the backend appends to the note. */
export function noteFromComment(comment?: string, marker?: string): string {
  const text = (comment ?? '').trim()
  if (!text) return ''
  const id = markerHex(marker || text)
  if (!id) return text
  return text.replace(new RegExp(`saopanel:${id}\\s*`, 'i'), '').trim()
}

export interface ManagedRuleGroup {
  id: string
  marker: string
  backend: string
  families: string[]
  direction: string
  action: string
  protocol: string
  ports: string[]
  sources: string[]
  note: string
  createdAt: string
  count: number
  refs: string[]
  docker: boolean
}

function unique(values: Array<string | undefined>): string[] {
  return [...new Set(values.filter((value): value is string => Boolean(value)))]
}

/** managedRuleGroups collapses the expanded inventory rows back into the one
 * marker/id a POST created. Unmanaged rows never appear here. */
export function managedRuleGroups(rules: FirewallInventoryRule[]): ManagedRuleGroup[] {
  const groups = new Map<string, FirewallInventoryRule[]>()
  for (const rule of rules) {
    if (!rule.managed) continue
    const id = markerHex(rule.marker || rule.comment)
    if (!id) continue
    const list = groups.get(id) ?? []
    list.push(rule)
    groups.set(id, list)
  }
  const result: ManagedRuleGroup[] = []
  for (const [id, rows] of groups) {
    const first = rows[0]
    const backends = unique(rows.map((row) => row.backend))
    const direction = unique(rows.map((row) => row.direction))
    const action = unique(rows.map((row) => row.action))
    const protocol = unique(rows.map((row) => row.protocol))
    result.push({
      id,
      marker: `saopanel:${id}`,
      backend: backends.join(' / '),
      families: unique(rows.map((row) => row.family)),
      direction: direction.length === 1 ? direction[0] : 'mixed',
      action: action.length === 1 ? action[0] : 'mixed',
      protocol: protocol.length === 1 ? protocol[0] : 'mixed',
      ports: unique(rows.map((row) => row.ports)),
      sources: unique(rows.map((row) => row.source)),
      // The inventory's note already prefers the host comment tail and falls
      // back to the panel metadata file, so it wins over re-parsing the comment.
      note: first.note || noteFromComment(first.comment, id),
      createdAt: first.created_at ?? '',
      count: rows.length,
      refs: unique(rows.map((row) => row.ref)),
      docker: rows.some((row) => row.docker),
    })
  }
  return result.sort((a, b) => a.id.localeCompare(b.id))
}

export interface ManagedForward {
  id: string
  backend: string
  family: string
  protocol: string
  public_port: string
  source: string
  destination_ip: string
  destination_port: string
  note: string
  createdAt: string
  raw: string
  canDelete: boolean
}

/** managedForwards exposes only forwards the panel owns. A managed forward
 * whose marker cannot be parsed stays visible but cannot be deleted. */
export function managedForwards(forwards: FirewallInventoryForward[]): ManagedForward[] {
  return forwards
    .filter((forward) => forward.managed)
    .map((forward) => {
      const id = markerHex(forward.comment)
      return {
        id,
        backend: forward.backend,
        family: forward.family,
        protocol: forward.protocol,
        public_port: forward.public_port ?? '',
        source: forward.source ?? '',
        destination_ip: forward.destination_ip ?? '',
        destination_port: forward.destination_port ?? '',
        note: forward.note || noteFromComment(forward.comment, id),
        createdAt: forward.created_at ?? '',
        raw: forward.raw ?? '',
        canDelete: Boolean(id),
      }
    })
}

/** persistBackend picks the backend whose rules the page should save. All
 * five write targets have an explicit save path in the P13 firewalld/nftables
 * slice; an unknown runtime mode returns '' instead of a guessed target. */
export function persistBackend(selected?: string): string {
  const backend = backendKey(selected ?? '')
  return FIREWALL_BACKENDS.includes(backend) ? backend : ''
}

// ---- form rules -----------------------------------------------------------
//
// The P13 dialogs show validation errors beside the field they belong to. The
// rules reuse the same pure parsers as the preview, so the inline error and the
// submit block cannot disagree.

export interface FirewallFieldRule {
  required?: boolean
  message?: string
  validator?: (value: unknown, callback: (error?: string) => void) => void
}

const ruleText = (value: unknown): string =>
  typeof value === 'string' ? value : value === undefined || value === null ? '' : String(value)

function fieldRule(check: (value: unknown) => string): FirewallFieldRule {
  return { validator: (value, callback) => callback(check(value) || undefined) }
}

function ruleSourcesProblem(draft: FirewallRuleDraft, raw: string): string {
  for (const source of [...new Set(splitList(raw))]) {
    if (source.toLowerCase() === 'any') return '来源不能使用 any；留空表示任意地址'
    const normalized = normalizeSource(source)
    if (!normalized.family) return `来源 ${source} 不是合法的 IPv4/IPv6 地址或 CIDR`
    if (draft.family === 'ipv4' && normalized.family !== 'ipv4') {
      return `来源 ${source} 是 IPv6，与地址族 IPv4 不匹配`
    }
    if (draft.family === 'ipv6' && normalized.family !== 'ipv6') {
      return `来源 ${source} 是 IPv4，与地址族 IPv6 不匹配`
    }
  }
  return ''
}

/** ruleFormRules drives UiForm validation for the firewall rule dialog. */
export function ruleFormRules(draft: FirewallRuleDraft): Record<string, FirewallFieldRule[]> {
  return {
    backend: [{ required: true, message: '请选择后端' }],
    protocol: [{ required: true, message: '请选择协议' }],
    action: [{ required: true, message: '请选择策略' }],
    direction: [{ required: true, message: '请选择方向' }],
    family: [{ required: true, message: '请选择地址族' }],
    ports: [
      fieldRule((value) => {
        const ports = ruleText(value)
        if (draft.protocol === 'icmp' || draft.protocol === 'all') {
          return blank(ports) ? '' : 'ICMP / 全部协议不接受端口；请清空端口字段'
        }
        return parsePorts(ports).error
      }),
    ],
    sources: [fieldRule((value) => ruleSourcesProblem(draft, ruleText(value)))],
    note: [fieldRule((value) => noteError(ruleText(value)))],
  }
}

function forwardDestinationProblem(value: unknown): string {
  const raw = ruleText(value).trim()
  if (!raw) return '请输入目标 IP'
  if (raw.includes('/')) return '目标 IP 必须是单个地址，不能是 CIDR'
  const destination = normalizeSource(raw)
  if (!destination.family) return '目标 IP 不是合法的 IPv4/IPv6 地址'
  return ''
}

/** forwardFormRules drives UiForm validation for the DNAT dialog. */
export function forwardFormRules(draft: FirewallForwardDraft): Record<string, FirewallFieldRule[]> {
  return {
    backend: [{ required: true, message: '请选择后端' }],
    family: [{ required: true, message: '请选择地址族' }],
    protocol: [{ required: true, message: '请选择协议' }],
    public_port: [
      fieldRule((value) => {
        const port = Number(ruleText(value))
        return Number.isInteger(port) && port >= 1 && port <= 65535
          ? ''
          : '公网端口必须是 1–65535 的整数'
      }),
    ],
    destination_ip: [
      fieldRule((value) => {
        const problem = forwardDestinationProblem(value)
        if (problem) return problem
        const destination = normalizeSource(ruleText(value).trim())
        return draft.family !== destination.family
          ? `目标 IP 是 ${destination.family}，地址族必须选择 ${destination.family}`
          : ''
      }),
    ],
    destination_port: [
      fieldRule((value) => {
        const port = Number(ruleText(value))
        return Number.isInteger(port) && port >= 1 && port <= 65535
          ? ''
          : '目标端口必须是 1–65535 的整数'
      }),
    ],
    note: [fieldRule((value) => noteError(ruleText(value)))],
  }
}
