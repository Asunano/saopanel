// Table columns and display strings for the cron page. They live here so the
// view stays inside its size budget and the mapping stays in one place: the
// status words appear in the table, in the history dialog and in the toast.

export interface CronColumn {
  title: string
  dataIndex: string
  slotName: string
}

export const columns: CronColumn[] = [
  { title: '任务', dataIndex: 'name', slotName: 'name' },
  { title: '表达式', dataIndex: 'expr', slotName: 'expr' },
  { title: '后端', dataIndex: 'backend', slotName: 'backend' },
  { title: '用户', dataIndex: 'run_as', slotName: 'runAs' },
  { title: '下次运行', dataIndex: 'next_run', slotName: 'next' },
  { title: '上次结果', dataIndex: 'last_status', slotName: 'last' },
  { title: '启用', dataIndex: 'enabled', slotName: 'enabled' },
  { title: '操作', dataIndex: 'id', slotName: 'actions' },
]

export const statusText: Record<string, string> = {
  submitted: '已提交',
  skipped_overlap: '上次未结束，已跳过',
  succeeded: '成功',
  failed: '失败',
}

export const when = (iso?: string) => (iso ? new Date(iso).toLocaleString() : '—')
