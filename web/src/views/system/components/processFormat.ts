export const sortOptions = [
  { label: '按内存排序', value: 'rss' },
  { label: '按 CPU 排序', value: 'cpu' },
  { label: '按 PID 排序', value: 'pid' },
]

export const wideProcessColumns = [
  { title: 'PID', dataIndex: 'pid', width: 96, align: 'right' },
  { title: '用户', dataIndex: 'user', slotName: 'user', width: 120 },
  { title: '状态', dataIndex: 'state', slotName: 'state', width: 128 },
  { title: 'CPU', dataIndex: 'cpu_pct', slotName: 'cpu_pct', width: 96, align: 'right' },
  { title: '内存', dataIndex: 'rss_kb', slotName: 'rss_kb', width: 120, align: 'right' },
  { title: '命令行', dataIndex: 'cmdline', slotName: 'cmdline', width: 500 },
  { title: '操作', slotName: 'actions', width: 110, fixed: 'right' },
]
