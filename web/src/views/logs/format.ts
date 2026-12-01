// Presentation helpers for the log page. No API call lives here.
import type { LogSource } from '../../api/logs'

// The backend caps the analytics window at 8 MiB (logs.maxAnalyticsWindow), so
// the selector only offers windows the server will actually honour.
export const WINDOW_OPTIONS = [
  { label: '1 MiB', value: 1 * 1024 * 1024 },
  { label: '4 MiB', value: 4 * 1024 * 1024 },
  { label: '8 MiB', value: 8 * 1024 * 1024 },
]

export function formatBytes(value: number): string {
  if (!Number.isFinite(value) || value <= 0) return '0 B'
  if (value < 1024) return `${value} B`
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KiB`
  return `${(value / (1024 * 1024)).toFixed(1)} MiB`
}

export function sourceLabel(source: LogSource): string {
  if (source.site_id && source.stream) {
    return `${source.site_id} · ${source.stream === 'access' ? '访问日志' : '错误日志'}`
  }
  return source.title
}

export function kindLabel(kind: LogSource['kind']): string {
  return kind === 'journal' ? 'journal' : '文件'
}

export function streamLabel(stream?: LogSource['stream']): string {
  if (stream === 'access') return '访问日志'
  if (stream === 'error') return '错误日志'
  return ''
}
