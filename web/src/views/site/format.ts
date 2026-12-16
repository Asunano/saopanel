import type {
  NginxSiteState,
  NginxState,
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

/**
 * One table cell. `title` is the sentence a number cannot hold: it appears only
 * when the panel could not read the aggregate, so a dash is never a silent zero.
 */
export interface SiteCell {
  text: string
  tone: CellTone
  title?: string
}

const DAY_MS = 86_400_000
const EXPIRING_DAYS = 30
const UNKNOWN_EXTRAS = '节点列表没有返回这项统计，面板不猜'

/**
 * Backups as a count. The node's list carries the count only — no "last backup
 * at" — so the cell never invents a time next to it.
 */
export function siteBackupCell(extra?: SiteExtra): SiteCell {
  if (!extra) return { text: '—', tone: 'neutral', title: UNKNOWN_EXTRAS }
  if (extra.backup_count <= 0) return { text: '无备份', tone: 'neutral' }
  return { text: `${extra.backup_count} 份`, tone: 'info' }
}

/**
 * Certificate expiry has three operator questions in order: broken, this week,
 * this month. Days round up, so six hours left is still "剩余 1 天"; expired
 * days round down so a certificate that died two hours ago is not "已过期 1 天".
 */
export function siteCertCell(extra?: SiteExtra): SiteCell {
  if (!extra) return { text: '—', tone: 'neutral', title: UNKNOWN_EXTRAS }
  if (!extra.cert_not_after) return { text: '无证书', tone: 'neutral' }
  const remaining = (extra.cert_not_after * 1000 - Date.now()) / DAY_MS
  if (remaining <= 0) {
    return { text: `已过期 ${Math.max(1, Math.floor(-remaining))} 天`, tone: 'danger' }
  }
  const days = Math.ceil(remaining)
  const tone: CellTone = days <= 7 ? 'danger' : days <= EXPIRING_DAYS ? 'warning' : 'success'
  return { text: `剩余 ${days} 天`, tone }
}

export interface SiteKpi {
  total: number
  https: number
  /** Certificates expiring within 30 days; null when no row carries the aggregate. */
  expiring: number | null
  nginxReady: boolean
}

/**
 * The four numbers above the categories. They are derived from the rows the
 * table already renders — no second request — and `expiring` is null unless
 * every row carries the aggregate: a partial sum would be an undercount shown
 * as a total, which is worse than a dash. An empty list is a true zero.
 */
export function siteKpi(
  sites: Site[],
  extras: Record<string, SiteExtra>,
  nginx: NginxState,
): SiteKpi {
  const complete = sites.every((site) => !!extras[site.id])
  let expiring: number | null = complete ? 0 : null
  if (expiring !== null) {
    const now = Date.now()
    for (const site of sites) {
      const notAfter = extras[site.id]?.cert_not_after
      if (!notAfter) continue
      const remaining = notAfter * 1000 - now
      if (remaining > 0 && remaining <= EXPIRING_DAYS * DAY_MS) expiring += 1
    }
  }
  return {
    total: sites.length,
    https: sites.filter((site) => site.tls).length,
    expiring,
    nginxReady: nginx.ok,
  }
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
