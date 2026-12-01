import type { ServiceAction, ServiceState } from '../../../api/system'
import type { StatusTone } from '../../../components/ui'

export const stateOptions: { label: string; value: ServiceState }[] = [
  { label: '全部状态', value: 'all' },
  { label: '运行中', value: 'active' },
  { label: '未运行', value: 'inactive' },
  { label: '失败', value: 'failed' },
  { label: '已启用', value: 'enabled' },
  { label: '已禁用', value: 'disabled' },
]

export const serviceColumns = [
  { title: '服务', dataIndex: 'name', slotName: 'service' },
  { title: '状态', dataIndex: 'active', slotName: 'state', width: 160 },
  { title: '开机启动', dataIndex: 'enabled', slotName: 'enabled', width: 120 },
  { title: '操作', slotName: 'actions', width: 150, fixed: 'right' },
]

export const actionText: Record<ServiceAction, string> = {
  start: '启动',
  stop: '停止',
  restart: '重启',
  reload: '重载',
  enable: '启用',
  disable: '禁用',
}

const activeText: Record<string, string> = {
  active: '运行中',
  inactive: '未运行',
  failed: '失败',
  activating: '启动中',
  deactivating: '停止中',
  reloading: '重载中',
}
const enabledText: Record<string, string> = {
  enabled: '已启用',
  disabled: '已禁用',
  static: '静态',
  masked: '已屏蔽',
  indirect: '间接启用',
  generated: '自动生成',
  alias: '别名',
}

export function activeTone(value: string): StatusTone {
  if (value === 'active') return 'success'
  if (value === 'failed') return 'danger'
  if (value === 'activating' || value === 'deactivating' || value === 'reloading') return 'warning'
  return 'neutral'
}

export function enabledTone(value: string): StatusTone {
  if (value === 'enabled') return 'success'
  return 'neutral'
}

export function activeLabel(value: string): string {
  return activeText[value] ?? value
}

export function enabledLabel(value: string): string {
  return enabledText[value] ?? value
}
