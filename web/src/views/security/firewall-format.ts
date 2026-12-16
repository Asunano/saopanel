// Copy and tone mapping for the read-only firewall inventory. The DTO speaks
// lower-case machine words (`allow`, `rules-file`, `in`); the page shows one
// stable Chinese label and keeps the raw value where an operator still needs
// it (policy, chain, raw rule). Nothing here invents a state the backend did
// not report.
import type { StatusTone } from '../../components/ui'
import type {
  FirewallInventoryBackend,
  FirewallInventoryDefault,
  FirewallInventoryDockerPort,
  FirewallInventoryRule,
} from '../../api/security'

const BACKEND_NAMES: Record<string, string> = {
  ufw: 'UFW',
  iptables: 'iptables',
  ip6tables: 'ip6tables',
  firewalld: 'firewalld',
  nftables: 'nftables',
}

// The order the page lists backends in: the managed UFW first, then the two
// netfilter families, then the two alternative managers. A backend outside the
// list still renders after them rather than disappearing.
export const BACKEND_ORDER = ['ufw', 'iptables', 'ip6tables', 'firewalld', 'nftables']

export function backendRank(name: string): number {
  const index = BACKEND_ORDER.indexOf(name)
  return index < 0 ? BACKEND_ORDER.length : index
}

export function backendLabel(name: string): string {
  return BACKEND_NAMES[name] ?? (name || '未知')
}

export function familyLabel(family: string): string {
  switch (family) {
    case 'ipv4':
    case 'ip':
      return 'IPv4'
    case 'ipv6':
    case 'ip6':
      return 'IPv6'
    case 'both':
    case 'inet':
      return '双栈'
    default:
      return family || '未知'
  }
}

export function persistenceLabel(value: string): string {
  switch (value) {
    case 'native':
      return '原生持久化'
    case 'rules-file':
      return '规则文件'
    case 'netfilter-persistent':
      return 'netfilter-persistent'
    case 'ruleset':
      return '预置 ruleset'
    case 'none':
      return '无持久化'
    case 'unknown':
      return '未知'
    default:
      return value || '未知'
  }
}

const REASON_TEXT: Record<string, string> = {
  binary_missing: '未安装对应命令',
  status_failed: '状态读取失败',
  status_unknown: '状态无法识别',
  inactive: '服务未运行',
  zones_unreadable: 'firewalld zone 读取失败',
  ruleset_unreadable: '规则集读取失败',
  ruleset_invalid: '规则集解析失败',
}

export function reasonLabel(reason?: string): string {
  if (!reason) return ''
  return REASON_TEXT[reason] ?? reason
}

/** backendDetail is the "detail" line: one sentence that explains the flags. */
export function backendDetail(backend: FirewallInventoryBackend): string {
  const reason = reasonLabel(backend.reason)
  if (reason) return reason
  if (!backend.installed) return '未安装'
  if (!backend.active) return '已安装，但未检测到生效的服务或运行时规则'
  if (backend.rule_count === 0) return '已生效，没有读到规则'
  return `读到 ${backend.rule_count} 条规则`
}

export function actionLabel(action: string): string {
  switch (action) {
    case 'allow':
      return '允许'
    case 'deny':
      return '拒绝'
    case 'reject':
      return '拒绝 (REJECT)'
    case 'limit':
      return '限速'
    case 'log':
      return '记录'
    case 'return':
      return '返回'
    case 'dnat':
      return 'DNAT'
    case 'snat':
      return 'SNAT'
    case 'masquerade':
      return 'MASQUERADE'
    case 'unknown':
      return '未知'
  }
  if (action.startsWith('jump:') || action.startsWith('goto:')) {
    return `跳转 ${action.slice(action.indexOf(':') + 1)}`
  }
  return action || '未知'
}

export function actionTone(action: string): StatusTone {
  switch (action) {
    case 'allow':
      return 'success'
    case 'deny':
    case 'reject':
      return 'danger'
    case 'limit':
      return 'warning'
    case 'log':
      return 'info'
    default:
      return 'neutral'
  }
}

export function directionLabel(direction: string): string {
  switch (direction) {
    case 'in':
      return '入站'
    case 'out':
      return '出站'
    case 'forward':
      return '转发'
    case 'mixed':
      return '混合'
    case 'unknown':
      return '未知'
    default:
      return direction || '未知'
  }
}

export function protocolLabel(protocol: string): string {
  switch (protocol) {
    case '':
    case 'all':
      return '全部'
    case 'service':
      return '服务'
    case 'tcp':
      return 'TCP'
    case 'udp':
      return 'UDP'
    case 'icmp':
      return 'ICMP'
    case 'icmpv6':
    case 'ipv6-icmp':
      return 'ICMPv6'
    case 'mixed':
      return '混合'
    default:
      return protocol
  }
}

/** policyTone is only about how a policy reads at a glance; the text is raw. */
export function policyTone(policy: string): StatusTone {
  const value = policy.toLowerCase()
  if (value === 'accept' || value === 'allow') return 'success'
  if (value === 'drop' || value === 'deny' || value === 'reject' || value === '%%reject%%') {
    return 'danger'
  }
  if (value === '' || value === 'disabled' || value === 'unknown' || value === 'default') {
    return 'neutral'
  }
  return 'warning'
}

/** defaultTitle names the row, not the raw chain, when the backend has its own vocabulary. */
export function defaultTitle(row: FirewallInventoryDefault): string {
  if (row.backend === 'ufw') {
    switch (row.chain) {
      case 'incoming':
        return 'UFW 入站'
      case 'outgoing':
        return 'UFW 出站'
      case 'routed':
        return 'UFW 转发'
    }
  }
  if (row.backend === 'firewalld') {
    return `${row.zone || row.chain || 'zone'} zone`
  }
  return row.chain || row.table || backendLabel(row.backend)
}

export function defaultSource(row: FirewallInventoryDefault): string {
  const parts = [backendLabel(row.backend), familyLabel(row.family)]
  if (row.backend === 'firewalld') {
    if (row.default_zone) parts.push('默认 zone')
  } else if (row.table && row.table !== 'ufw') {
    parts.push(`${row.table}/${row.chain}`)
  }
  return parts.filter(Boolean).join(' · ')
}

export function timestamp(value?: string): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString('zh-CN', { hour12: false })
}

export function ruleNote(rule: { comment?: string; marker?: string }): string {
  if (rule.comment) return rule.comment
  if (rule.marker) return `saopanel:${rule.marker}`
  return '—'
}

/** forwardTarget is display-only: it never rewrites the rule. */
export function forwardTarget(
  forward: { destination_ip?: string; destination_port?: string },
): string {
  const host = forward.destination_ip || '—'
  return forward.destination_port ? `${host}:${forward.destination_port}` : host
}

/** dockerHost is the published host side; an exposed-only port has none. */
export function dockerHost(port: FirewallInventoryDockerPort): string {
  if (!port.published) return '未发布'
  if (!port.host_port) return port.host_ip || '—'
  if (port.host_ip?.includes(':')) return `[${port.host_ip}]:${port.host_port}`
  return `${port.host_ip || '*'}:${port.host_port}`
}

/** dockerDetail prefers the backend's own warning; nothing is synthesized. */
export function dockerDetail(port: FirewallInventoryDockerPort): string {
  if (port.warnings?.length) return port.warnings.join('；')
  if (port.rule_refs?.length) return `与规则 ${port.rule_refs.join(', ')} 重叠`
  if (!port.published) return '仅在容器内暴露，未发布到主机'
  return '—'
}

export interface FirewallRuleFilters {
  backend: string
  family: string
  managed: string
  docker: string
}

/** filterRules is the rule table's whole filter model, kept pure for tests. */
export function filterRules(
  rules: FirewallInventoryRule[],
  filters: FirewallRuleFilters,
): FirewallInventoryRule[] {
  return rules.filter((rule) => {
    if (filters.backend && rule.backend !== filters.backend) return false
    if (filters.family && rule.family !== filters.family) return false
    if (filters.managed === 'managed' && !rule.managed) return false
    if (filters.managed === 'external' && rule.managed) return false
    if (filters.docker === 'docker' && !rule.docker) return false
    if (filters.docker === 'other' && rule.docker) return false
    return true
  })
}

// ---- P13 metadata: status, times, marker grouping ------------------------
//
// The inventory carries panel metadata only for a managed marker. An unmanaged
// rule has no status and no time, and the page must not fill either in: a
// missing value stays missing instead of becoming "just now" or "normal".

export interface RuleStatusView {
  key: string
  text: string
  tone: StatusTone
  hint: string
}

const RULE_STATUS: Record<string, { text: string; tone: StatusTone; hint: string }> = {
  normal: { text: '正常', tone: 'success', hint: '有同协议/地址族的本地监听' },
  unused: { text: '未使用', tone: 'warning', hint: '扫描可用，但没有匹配的本地监听' },
  docker: { text: 'Docker', tone: 'warning', hint: '端口与 Docker 已发布端口重叠' },
  unknown: { text: '未知', tone: 'neutral', hint: '扫描不可用、icmp 规则或端口范围无法判定' },
}

/** ruleStatusView is null when the backend reported no status at all. */
export function ruleStatusView(status?: string): RuleStatusView | null {
  const raw = (status ?? '').trim()
  const key = raw.toLowerCase()
  if (!key) return null
  const known = RULE_STATUS[key]
  if (!known) return { key, text: raw, tone: 'neutral', hint: '后端返回了未识别的状态值' }
  return { key, ...known }
}

export interface RuleTimeRow {
  key: 'created' | 'updated'
  label: string
  value: string
}

/** ruleTimeRows lists only the timestamps the rule actually carries. An empty
 * array means "unknown", never "now". */
export function ruleTimeRows(rule: { created_at?: string; updated_at?: string }): RuleTimeRow[] {
  const rows: RuleTimeRow[] = []
  if (rule.created_at) rows.push({ key: 'created', label: '创建', value: timestamp(rule.created_at) })
  if (rule.updated_at) rows.push({ key: 'updated', label: '更新', value: timestamp(rule.updated_at) })
  return rows
}

export function ruleTimeText(rule: { created_at?: string; updated_at?: string }): string {
  const rows = ruleTimeRows(rule)
  return rows.length ? rows.map((row) => `${row.label} ${row.value}`).join(' · ') : ''
}

/** ruleStatusAtText is the observation time of the status column, or ''. */
export function ruleStatusAtText(rule: { status_at?: string }): string {
  return rule.status_at ? `观测于 ${timestamp(rule.status_at)}` : ''
}

export interface GroupedRuleRow extends FirewallInventoryRule {
  key: string
  groupKey: string
  groupPosition: number
  groupSize: number
}

export interface RuleGrouping {
  rows: GroupedRuleRow[]
  groups: number
  managed: number
}

/** groupRulesByMarker keeps rows that share a marker adjacent, with the panel
 * groups first and every unmanaged row on its own. Ordering is display-only:
 * no ref, marker or rule is rewritten. */
export function groupRulesByMarker(rules: FirewallInventoryRule[]): RuleGrouping {
  const groups = new Map<string, FirewallInventoryRule[]>()
  const external: FirewallInventoryRule[] = []
  for (const rule of rules) {
    if (!rule.marker) {
      external.push(rule)
      continue
    }
    const list = groups.get(rule.marker) ?? []
    list.push(rule)
    groups.set(rule.marker, list)
  }
  const keys = [...groups.keys()].sort()
  const rows: GroupedRuleRow[] = []
  let groupsWithRows = 0
  for (const marker of keys) {
    const list = groups.get(marker) ?? []
    groupsWithRows += 1
    list.forEach((rule, index) => {
      rows.push({
        ...rule,
        key: `${rule.backend}:${rule.ref}`,
        groupKey: marker,
        groupPosition: index,
        groupSize: list.length,
      })
    })
  }
  for (const rule of external) {
    rows.push({
      ...rule,
      key: `${rule.backend}:${rule.ref}`,
      groupKey: '',
      groupPosition: 0,
      groupSize: 0,
    })
  }
  return { rows, groups: groupsWithRows, managed: rows.length - external.length }
}
