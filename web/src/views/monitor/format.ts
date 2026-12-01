// Formatting for host snapshots. Every helper distinguishes "not reported"
// from a real zero: a missing field renders as an em dash, while 0% or 0 bytes
// is still shown as a value.

export function numberOrUndefined(value?: number | null): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) ? value : undefined
}

export function percent(value?: number | null, digits = 1): string {
  const n = numberOrUndefined(value)
  return n === undefined ? '—' : `${n.toFixed(digits)}%`
}

export function ratio(value?: number | null): number | undefined {
  const n = numberOrUndefined(value)
  if (n === undefined) return undefined
  return Math.min(100, Math.max(0, n)) / 100
}

export function bytesKB(value?: number | null): string {
  const n = numberOrUndefined(value)
  if (n === undefined || n < 0) return '—'
  const kb = n
  if (kb === 0) return '0 KB'
  if (kb >= 1024 * 1024) return `${(kb / 1024 / 1024).toFixed(1)} GB`
  if (kb >= 1024) return `${(kb / 1024).toFixed(1)} MB`
  return `${Math.round(kb)} KB`
}

export function decimal(value?: number | null, digits = 2): string {
  const n = numberOrUndefined(value)
  return n === undefined ? '—' : n.toFixed(digits)
}

export function uptime(seconds?: number | null): string {
  const n = numberOrUndefined(seconds)
  if (n === undefined || n < 0) return '—'
  if (n < 60) return `${Math.floor(n)} 秒`
  const days = Math.floor(n / 86400)
  const hours = Math.floor((n % 86400) / 3600)
  const minutes = Math.floor((n % 3600) / 60)
  if (days > 0) return `${days} 天 ${hours} 小时`
  if (hours > 0) return `${hours} 小时 ${minutes} 分`
  return `${minutes} 分钟`
}

export function uptimeMS(milliseconds?: number | null): string {
  const n = numberOrUndefined(milliseconds)
  if (n === undefined || n < 0) return '—'
  return uptime(Math.floor(n / 1000))
}

export function ago(seconds?: number | null): string {
  const n = numberOrUndefined(seconds)
  if (n === undefined || n < 0) return '—'
  if (n < 5) return '刚刚'
  if (n < 60) return `${Math.round(n)} 秒前`
  if (n < 3600) return `${Math.round(n / 60)} 分钟前`
  if (n < 86400) return `${Math.round(n / 3600)} 小时前`
  return `${Math.round(n / 86400)} 天前`
}

export function unixTime(seconds?: number | null): string {
  const n = numberOrUndefined(seconds)
  if (n === undefined || n <= 0) return '—'
  return new Date(n * 1000).toLocaleString('zh-CN', { hour12: false })
}
