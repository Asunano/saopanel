import type {
  SiteBackupMeta,
  SiteBackupRestoreResult,
  SiteBackupState,
} from '../../../api/site'

export const backupStateText: Record<SiteBackupState, string> = {
  creating: '创建中',
  ready: '可恢复',
  failed: '失败',
  deleted: '已删除',
}

export const backupStateColor: Record<SiteBackupState, string> = {
  creating: 'orange',
  ready: 'green',
  failed: 'red',
  deleted: 'gray',
}

export function backupState(record: SiteBackupMeta): SiteBackupState {
  return record.state
}

export function formatBytes(value: number): string {
  if (value < 1024) return `${value} B`
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KiB`
  if (value < 1024 * 1024 * 1024) return `${(value / (1024 * 1024)).toFixed(1)} MiB`
  return `${(value / (1024 * 1024 * 1024)).toFixed(1)} GiB`
}

export function restoreWarning(res: SiteBackupRestoreResult): string {
  const detail = res.databases
    ?.map((db) => `${db.server_id}:${db.database} ${db.state}` +
      (db.backup_name ? ` [${db.backup_name}]` : '') +
      (db.message ? `（${db.message}）` : ''))
    .join('；')
  return [res.error, detail, res.warnings?.join('；')]
    .filter(Boolean).join('；') || '恢复为部分成功'
}
