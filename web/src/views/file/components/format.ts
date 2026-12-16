// Display helpers for the file table. Sizes are binary (the panel's own
// files are measured in bytes; a browser download is the only consumer that
// cares), and an unknown time stays a dash instead of 1970.

export function formatSize(bytes: number, dir = false): string {
  if (dir) return '—'
  if (!Number.isFinite(bytes) || bytes < 0) return '—'
  if (bytes < 1024) return `${bytes} B`
  const units = ['KB', 'MB', 'GB', 'TB']
  let value = bytes
  let unit = -1
  do {
    value /= 1024
    unit += 1
  } while (value >= 1024 && unit < units.length - 1)
  return `${value >= 100 ? value.toFixed(0) : value.toFixed(1)} ${units[unit]}`
}

export function formatTime(iso?: string): string {
  if (!iso) return '—'
  const time = new Date(iso)
  if (Number.isNaN(time.getTime())) return '—'
  // The panel is Chinese: pin the locale so an en-US browser does not render
  // "12/2/2026, 3:03:02 PM" in the middle of a Chinese table.
  return time.toLocaleString('zh-CN', { hour12: false })
}

export function baseName(path: string): string {
  const index = path.lastIndexOf('/')
  return index < 0 ? path : path.slice(index + 1)
}
