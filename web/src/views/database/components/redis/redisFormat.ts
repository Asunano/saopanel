// Display helpers for the read-only Redis keyspace table. They keep the
// preview, TTL and glob-escaping rules out of the component so the workspace
// script stays inside the component size budget and every cell is derived from
// the same RedisValue payload the detail modal renders.
import type { RedisValue } from '../../../../api/redis'

const PREVIEW_LIMIT = 80
const ITEM_LIMIT = 3
const ITEM_CHARS = 32

// Redis glob escaping: a backslash makes the next character literal, so a
// prefix containing * ? [ ] cannot silently widen the SCAN.
export function escapeGlob(value: string): string {
  return value.replace(/[\\*?[\]]/g, '\\$&')
}

function singleLine(value: string): string {
  return value.replace(/\s+/g, ' ').trim()
}

function clip(value: string, max = PREVIEW_LIMIT): string {
  const line = singleLine(value)
  return line.length > max ? `${line.slice(0, max)}…` : line
}

function short(value: string): string {
  return clip(value, ITEM_CHARS)
}

function listPreview(
  items: string[],
  render: (item: string) => string = short,
): string {
  if (!items.length) return ''
  const shown = items.slice(0, ITEM_LIMIT).map(render)
  let text = shown.join(', ')
  if (items.length > shown.length) text += ', …'
  return clip(text)
}

/** previewValue summarizes a key's read-only value for the table's value column. */
export function previewValue(value: RedisValue | null | undefined): string {
  if (!value) return '—'
  let text = ''
  switch (value.type) {
    case 'string':
      text = clip(value.value ?? '')
      break
    case 'hash':
      text = (value.hash ?? []).length
        ? listPreview(
            (value.hash ?? []).map((item) => `${short(item.field)}: ${short(item.value)}`),
            (item) => item,
          )
        : ''
      break
    case 'list':
      text = listPreview(value.list ?? [])
      break
    case 'set':
      text = listPreview(value.set ?? [])
      break
    case 'zset':
      text = listPreview(
        (value.zset ?? []).map((item) => `${short(item.member)}(${item.score})`),
        (item) => item,
      )
      break
    case 'stream': {
      const count = value.stream?.entries?.length ?? 0
      text = count ? `最近 ${count} 条` : ''
      break
    }
    default:
      return '—'
  }
  if (!text) return '（空）'
  if (value.truncated && !text.endsWith('…')) text += '…'
  return text
}

/** ttlLabel turns Redis TTL seconds into the table's read-only duration text. */
export function ttlLabel(ttl: number): string {
  if (ttl === -1) return '永久'
  if (ttl === -2) return '已不存在'
  if (!Number.isFinite(ttl) || ttl < 0) return '—'
  if (ttl < 60) return `${ttl} 秒`
  if (ttl < 3600) return `${Math.max(1, Math.floor(ttl / 60))} 分钟`
  if (ttl < 86400) return `${Math.max(1, Math.floor(ttl / 3600))} 小时`
  return `${Math.max(1, Math.floor(ttl / 86400))} 天`
}

/** formatBytes renders a backup size with binary units. */
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '—'
  if (bytes < 1024) return `${bytes} B`
  const kib = bytes / 1024
  if (kib < 1024) return `${kib.toFixed(1)} KiB`
  const mib = kib / 1024
  if (mib < 1024) return `${mib.toFixed(1)} MiB`
  return `${(mib / 1024).toFixed(2)} GiB`
}

/** formatTime localizes an ISO timestamp, keeping unknown values visible. */
export function formatTime(value: string): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString('zh-CN', { hour12: false })
}

/** shortSha keeps a backend fingerprint scannable in a table cell. */
export function shortSha(value?: string): string {
  if (!value) return '—'
  return value.length > 16 ? `${value.slice(0, 16)}…` : value
}
