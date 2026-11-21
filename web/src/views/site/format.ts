import type { Site, SiteRuntime, SiteVersionStatus, SiteVersionMeta } from '../../api/site'

export interface DiffLine {
  kind: 'same' | 'add' | 'del'
  text: string
}

export const runtimeText: Record<SiteRuntime, string> = {
  static: '静态',
  php: 'PHP',
  proxy: '反向代理',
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
