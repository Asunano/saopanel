import type {
  NginxSiteState,
  Site,
  SiteExtra,
  SiteRuntime,
  SiteVersionStatus,
  SiteVersionMeta,
} from '../../api/site'

export interface DiffLine {
  kind: 'same' | 'add' | 'del'
  text: string
}

export const runtimeText: Record<SiteRuntime, string> = {
  static: '静态',
  php: 'PHP',
  proxy: '反向代理',
}

export const nginxStateText: Record<NginxSiteState, string> = {
  managed: '已加载',
  unmanaged: '被其他配置占用',
  missing: '未加载',
  '': '未知',
}

export function runtimeLabel(runtime: string): string {
  return runtimeText[runtime as SiteRuntime] ?? runtime
}

export function nginxStateLabel(state?: string): string {
  return nginxStateText[(state ?? '') as NginxSiteState] ?? '未知'
}

const nginxStateShortText: Record<NginxSiteState, string> = {
  managed: '已加载',
  unmanaged: '冲突',
  missing: '未加载',
  '': '未知',
}

/** Phone cells have room for the state, not the explanation; title carries it. */
export function nginxStateShortLabel(state?: string): string {
  return nginxStateShortText[(state ?? '') as NginxSiteState] ?? '未知'
}

type CellTone = 'success' | 'warning' | 'danger' | 'neutral' | 'info'

/** The list's backup aggregate; absent extras mean the panel has no answer. */
export function siteBackupCell(extra?: SiteExtra): { text: string; tone: CellTone } {
  const count = extra?.backup_count
  if (count === undefined) return { text: '—', tone: 'neutral' }
  if (count === 0) return { text: '无备份', tone: 'neutral' }
  return { text: `${count} 份`, tone: 'info' }
}

const DAY_MS = 86_400_000

/**
 * Certificate expiry has three operator questions in order: broken, this week,
 * this month. Days round up; six hours left is still "1 天", not "0 天".
 */
export function siteCertCell(extra?: SiteExtra): { text: string; tone: CellTone } {
  if (!extra) return { text: '—', tone: 'neutral' }
  if (!extra.cert_not_after) return { text: '无证书', tone: 'neutral' }
  const days = Math.ceil((extra.cert_not_after * 1000 - Date.now()) / DAY_MS)
  if (days <= 0) return { text: '已过期', tone: 'danger' }
  if (days <= 7) return { text: `${days} 天`, tone: 'danger' }
  if (days <= 30) return { text: `${days} 天`, tone: 'warning' }
  return { text: `${days} 天`, tone: 'success' }
}

export const statusText: Record<SiteVersionStatus, string> = {
  pending: '待确认',
  current: '当前',
  superseded: '已被替换',
  rolled_back: '已回滚',
  trashed: '回收站',
  missing: '文件缺失',
  failed: '需人工检查',
}

export function statusColor(status: SiteVersionStatus): string {
  switch (status) {
    case 'current':
      return 'green'
    case 'pending':
      return 'orange'
    case 'failed':
      return 'red'
    case 'trashed':
      return 'gray'
    default:
      return 'gray'
  }
}

export function formatDate(value?: string): string {
  if (!value) return '—'
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return value
  return d.toLocaleString('zh-CN', { hour12: false })
}

export function currentMeta(versions: SiteVersionMeta[], current: number): SiteVersionMeta | undefined {
  return versions.find((v) => v.version === current)
}

// domainWarnings is the client-side copy of the one check the operator can
// still change before submitting: a domain another row already claims.
export function domainWarnings(domains: string[], sites: Site[], ownID?: string): string[] {
  const out: string[] = []
  for (const domain of domains) {
    const owner = sites.find((s) => s.id !== ownID && s.domains.includes(domain))
    if (owner) out.push(`${domain} 已属于站点 ${owner.id}`)
  }
  return out
}

// diffLines is a small LCS diff. It runs on the two configurations the panel
// already has, so the page needs no diff library and no second request.
export function diffLines(before: string, after: string): DiffLine[] {
  const a = before.split('\n')
  const b = after.split('\n')
  const dp = Array.from({ length: a.length + 1 }, () => Array<number>(b.length + 1).fill(0))
  for (let i = a.length - 1; i >= 0; i -= 1) {
    for (let j = b.length - 1; j >= 0; j -= 1) {
      dp[i][j] = a[i] === b[j] ? dp[i + 1][j + 1] + 1 : Math.max(dp[i + 1][j], dp[i][j + 1])
    }
  }
  const out: DiffLine[] = []
  let i = 0
  let j = 0
  while (i < a.length && j < b.length) {
    if (a[i] === b[j]) {
      out.push({ kind: 'same', text: a[i] })
      i += 1
      j += 1
    } else if (dp[i + 1][j] >= dp[i][j + 1]) {
      out.push({ kind: 'del', text: a[i] })
      i += 1
    } else {
      out.push({ kind: 'add', text: b[j] })
      j += 1
    }
  }
  while (i < a.length) out.push({ kind: 'del', text: a[i++] })
  while (j < b.length) out.push({ kind: 'add', text: b[j++] })
  return out
}
