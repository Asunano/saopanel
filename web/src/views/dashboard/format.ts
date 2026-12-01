// Display-only conversions for the dashboard. Keep them here so the two
// overview cards and the node table render the same bytes and uptime.
export function kb(value?: number): string {
  if (!value || value <= 0) return '—'
  const gb = value / 1024 / 1024
  if (gb >= 1024) return `${(gb / 1024).toFixed(1)} TB`
  if (gb >= 1) return `${gb.toFixed(1)} GB`
  return `${Math.round(value / 1024)} MB`
}

export function pct(value?: number): string {
  return typeof value === 'number' ? `${value.toFixed(1)}%` : '—'
}

export function num(value?: number, digits = 2): string {
  return typeof value === 'number' ? value.toFixed(digits) : '—'
}

export function uptime(seconds?: number): string {
  if (!seconds || seconds <= 0) return '—'
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor((seconds % 86400) / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  if (days > 0) return `${days} 天 ${hours} 小时`
  if (hours > 0) return `${hours} 小时 ${minutes} 分`
  return `${minutes} 分钟`
}

export function ago(seconds?: number): string {
  if (typeof seconds !== 'number') return '—'
  if (seconds < 5) return '刚刚'
  if (seconds < 60) return `${Math.round(seconds)} 秒前`
  if (seconds < 3600) return `${Math.round(seconds / 60)} 分钟前`
  return `${Math.round(seconds / 3600)} 小时前`
}
