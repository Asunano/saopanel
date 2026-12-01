import { ApiError } from '../../../api'

export const providerOptions = [
  { label: '本地目录', value: 'local' },
  { label: 'S3 / MinIO / R2 / OSS', value: 's3' },
  { label: 'WebDAV', value: 'webdav' },
  { label: 'rclone（rcd API）', value: 'rclone' },
]

export const objectPrefixOptions = [
  { label: '站点备份 site/', value: 'site/' },
  { label: '数据库备份 database/', value: 'database/' },
  { label: '连接探针 test/', value: 'test/' },
]

export const limitOptions = [50, 100, 200].map((value) => ({ label: String(value), value }))

export function remoteBackupError(e: unknown): string {
  if (e instanceof ApiError && e.status === 403) return '只有管理员可以管理云备份'
  if (e instanceof ApiError && e.status === 409) return e.message
  if (e instanceof ApiError && e.status === 422) return e.message
  if (e instanceof ApiError && e.status === 502) return `连接失败：${e.message}`
  return e instanceof Error ? e.message : '请求失败'
}

export function formatRemoteTime(value?: string): string {
  return value ? new Date(value).toLocaleString('zh-CN', { hour12: false }) : '—'
}
