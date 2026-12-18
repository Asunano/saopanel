// Terminal panel-update notifications are toasts. A task's progress, status
// and logs belong to the dialog; the moment it succeeds or fails is a toast.
import type { InstallTask } from '../../../api/tasks'
import { toast } from '../../../components/ui'

export function notifyUpdateTerminal(task: InstallTask, fallbackVersion = ''): void {
  if (task.status === 'succeeded') {
    toast.success(`更新成功，面板已升级到 v${task.target || fallbackVersion || '—'}`)
    return
  }
  const title =
    task.status === 'canceled' ? '更新已取消' : task.status === 'timeout' ? '更新超时' : '更新失败'
  const exit =
    task.exit_code !== undefined && task.exit_code !== null ? `（退出码 ${task.exit_code}）` : ''
  toast.error(`${title}：${task.message || '安装器未返回详细消息'}${exit}`)
}
