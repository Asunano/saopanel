// Static category map and badge derivation for the security page. Keeping this
// out of the view is what lets the page stay readable and under the size gate.
import type { SecurityBaseline } from '../../api/security'
import type { StatusTone } from '../../components/ui'
import type { SubTab } from './components/SecuritySubTabs.vue'

export interface GroupTab {
  key: string
  title: string
  badge?: string
  tone?: StatusTone
  hint?: string
}

export const GROUPS: GroupTab[] = [
  { key: 'overview', title: '总览' },
  { key: 'access', title: '访问控制' },
  { key: 'edge', title: '边界防护' },
  { key: 'assets', title: '证书资产' },
  { key: 'audit', title: '审计事件' },
  { key: 'hardening', title: '系统加固' },
]

export const SUBS: Record<string, SubTab[]> = {
  access: [
    { key: 'entrance', title: '入口门禁' },
    { key: 'ssh', title: 'SSH 加固' },
    { key: 'whitelist', title: 'IP 白名单' },
    { key: 'sessions', title: '登录会话' },
  ],
  edge: [
    { key: 'firewall', title: '防火墙' },
    { key: 'ports', title: '端口暴露' },
  ],
  assets: [
    { key: 'certs', title: '证书' },
    { key: 'resources', title: '磁盘与资源' },
  ],
  audit: [
    { key: 'findings', title: '安全发现' },
    { key: 'trail', title: '操作审计' },
  ],
  hardening: [
    { key: 'baseline', title: '基线检查' },
    { key: 'ssh', title: 'SSH 加固详情' },
  ],
}

// Older links used a flat key per page. Keep them resolvable, then rewrite
// the address bar to the canonical tab + sub pair.
export const LEGACY: Record<string, { tab: string; sub?: string }> = {
  overview: { tab: 'overview' },
  ssh: { tab: 'access', sub: 'ssh' },
  firewall: { tab: 'edge', sub: 'firewall' },
  whitelist: { tab: 'access', sub: 'whitelist' },
  sessions: { tab: 'access', sub: 'sessions' },
  audit: { tab: 'audit', sub: 'trail' },
  findings: { tab: 'audit', sub: 'findings' },
  ports: { tab: 'edge', sub: 'ports' },
  assets: { tab: 'assets', sub: 'certs' },
  resources: { tab: 'assets', sub: 'resources' },
  entrance: { tab: 'access', sub: 'entrance' },
}

export const VALID = new Set(GROUPS.map((item) => item.key))

export function subsOf(key: string): SubTab[] {
  return SUBS[key] ?? []
}

export function groupItems(baseline: SecurityBaseline | null): GroupTab[] {
  if (!baseline) return GROUPS
  const high = countFindings(baseline, 'high')
  const sshIssues = countSSHIssues(baseline)
  const certs = baseline.certificates.expired + baseline.certificates.expiring
  const firewall = baseline.firewall.protection
  return GROUPS.map((group) => {
    if (group.key === 'overview') {
      return {
        ...group,
        badge: high ? String(high) : baseline.overall === 'unknown' ? '未知' : '正常',
        tone: high ? 'danger' : baseline.overall === 'unknown' ? 'neutral' : 'success',
      }
    }
    if (group.key === 'access') {
      if (!baseline.ssh.available) {
        return { ...group, badge: 'SSH 未审计', tone: 'neutral' }
      }
      return sshIssues
        ? { ...group, badge: String(sshIssues), tone: 'warning', hint: 'SSH 基线待复核' }
        : group
    }
    if (group.key === 'edge') {
      return {
        ...group,
        badge: firewall === 'active' ? '已启用' : firewall === 'inactive' ? '未启用' : '未知',
        tone: firewall === 'active' ? 'success' : firewall === 'inactive' ? 'warning' : 'neutral',
      }
    }
    if (group.key === 'assets') {
      if (!baseline.certificates.available) {
        return { ...group, badge: '不可用', tone: 'neutral' }
      }
      return certs
        ? {
            ...group,
            badge: String(certs),
            tone: baseline.certificates.expired ? 'danger' : 'warning',
          }
        : { ...group, badge: '正常', tone: 'success' }
    }
    if (group.key === 'hardening') {
      if (!baseline.ssh.available) {
        return { ...group, badge: '未审计', tone: 'neutral' }
      }
      return sshIssues
        ? { ...group, badge: String(sshIssues), tone: 'danger' }
        : { ...group, badge: '通过', tone: 'success' }
    }
    return high ? { ...group, badge: String(high), tone: 'danger' } : group
  })
}

export function subItemsFor(key: string, baseline: SecurityBaseline | null): SubTab[] {
  const items = subsOf(key)
  if (!baseline) return items
  const sshIssues = countSSHIssues(baseline)
  const certs = baseline.certificates.expired + baseline.certificates.expiring
  const high = countFindings(baseline, 'high')
  return items.map((item) => {
    if (item.key === 'ssh') {
      if (!baseline.ssh.available) {
        return { ...item, badge: '未审计', tone: 'neutral' }
      }
      return {
        ...item,
        badge: sshIssues ? String(sshIssues) : '通过',
        tone: sshIssues ? 'danger' : 'success',
      }
    }
    if (item.key === 'ports') {
      if (!baseline.ports.available) {
        return { ...item, badge: '不可用', tone: 'neutral' }
      }
      return { ...item, badge: String(baseline.ports.count), tone: 'neutral' }
    }
    if (item.key === 'findings') {
      return { ...item, badge: String(baseline.findings.length), tone: high ? 'danger' : 'neutral' }
    }
    if (item.key === 'certs') {
      if (!baseline.certificates.available) {
        return { ...item, badge: '不可用', tone: 'neutral' }
      }
      return {
        ...item,
        badge: certs ? String(certs) : '正常',
        tone: baseline.certificates.expired ? 'danger' : certs ? 'warning' : 'success',
      }
    }
    if (item.key === 'sessions') {
      return {
        ...item,
        badge: baseline.two_factor.enabled
          ? '2FA 已开'
          : baseline.two_factor.available
            ? '2FA 未开'
            : '2FA 未知',
        tone: baseline.two_factor.enabled
          ? 'success'
          : baseline.two_factor.available
            ? 'warning'
            : 'neutral',
      }
    }
    return item
  })
}

function countFindings(baseline: SecurityBaseline, severity: string): number {
  return baseline.findings.filter((item) => item.severity === severity).length
}

function countSSHIssues(baseline: SecurityBaseline): number {
  if (!baseline.ssh.available) return 0
  return baseline.ssh.checks.filter(
    (item) => item.status === 'fail' || item.status === 'warning',
  ).length
}
