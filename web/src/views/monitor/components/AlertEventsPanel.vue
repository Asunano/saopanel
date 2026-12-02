<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  ackEvent,
  closeEvent,
  describeMonitorError,
  listEvents,
  type AlertEvent,
} from '../../../api/monitor'
import {
  EmptyState,
  RowActions,
  StatusTag,
  TableFooter,
  Toolbar,
  UiAlert,
  UiButton,
  UiCard,
  UiInput,
  UiSelect,
  UiTable,
  toast,
  type RowActionItem,
  type StatusTone,
} from '../../../components/ui'

const props = defineProps<{ refreshKey: number }>()
const events = ref<AlertEvent[]>([])
const status = ref('all')
const severity = ref('all')
const query = ref('')
const page = ref(1)
const pageSize = ref(20)
const loading = ref(true)
const error = ref('')
const busy = ref('')

const statusOptions = [
  { label: '全部事件', value: 'all' },
  { label: '触发中', value: 'firing' },
  { label: '已确认', value: 'acknowledged' },
  { label: '已恢复', value: 'resolved' },
  { label: '已关闭', value: 'closed' },
]
const severityOptions = [
  { label: '全部级别', value: 'all' },
  { label: '严重', value: 'critical' },
  { label: '警告', value: 'warning' },
  { label: '提示', value: 'info' },
]
const columns = [
  { title: '时间', dataIndex: 'started_at', slotName: 'time', width: 170 },
  { title: '规则 / 节点', dataIndex: 'rule_name', slotName: 'rule' },
  { title: '值 / 条件', dataIndex: 'value', slotName: 'value', width: 180 },
  { title: '级别', dataIndex: 'severity', slotName: 'severity', width: 100 },
  { title: '状态', dataIndex: 'status', slotName: 'status', width: 110 },
  { title: '操作', slotName: 'actions', width: 100 },
]
const metricLabels: Record<string, string> = {
  cpu: 'CPU',
  mem: '内存',
  disk: '根盘',
  load1: '负载 1m',
  load5: '负载 5m',
  load15: '负载 15m',
}
const operatorLabels: Record<string, string> = { gt: '>', gte: '>=', lt: '<', lte: '<=' }
const severityLabels: Record<string, string> = { info: '提示', warning: '警告', critical: '严重' }
const statusLabels: Record<string, string> = {
  firing: '触发中',
  acknowledged: '已确认',
  resolved: '已恢复',
  closed: '已关闭',
}
const filtered = computed(() => {
  const needle = query.value.trim().toLowerCase()
  return events.value.filter((event) => {
    if (severity.value !== 'all' && event.severity !== severity.value) return false
    if (!needle) return true
    return [event.rule_name, event.node_id, event.message, event.metric]
      .filter(Boolean)
      .some((value) => String(value).toLowerCase().includes(needle))
  })
})
const paged = computed(() => {
  const start = (page.value - 1) * pageSize.value
  return filtered.value.slice(start, start + pageSize.value)
})

function severityTone(value: string): StatusTone {
  if (value === 'critical') return 'danger'
  if (value === 'warning') return 'warning'
  return 'info'
}

function statusTone(value: string): StatusTone {
  if (value === 'firing') return 'danger'
  if (value === 'acknowledged') return 'warning'
  if (value === 'resolved') return 'success'
  return 'neutral'
}

function time(ts: number): string {
  return new Date(ts * 1000).toLocaleString('zh-CN', { hour12: false })
}

function rowActions(event: AlertEvent): RowActionItem[] {
  const actions: RowActionItem[] = []
  if (event.status === 'firing') {
    actions.push({
      key: 'ack',
      label: '确认',
      disabled: busy.value === `ack:${event.id}`,
    })
  }
  if (event.status === 'firing' || event.status === 'acknowledged') {
    actions.push({
      key: 'close',
      label: '关闭',
      danger: true,
      dividerBefore: actions.length > 0,
      disabled: busy.value === `close:${event.id}`,
    })
  }
  return actions
}

function act(event: AlertEvent, action: string) {
  if (action === 'ack') void change(event, 'ack')
  else if (action === 'close') void change(event, 'close')
}

async function load() {
  loading.value = !events.value.length
  try {
    events.value = await listEvents(status.value, '', 500)
    error.value = ''
  } catch (e) {
    error.value = describeMonitorError(e)
  } finally {
    loading.value = false
  }
}

async function change(event: AlertEvent, action: 'ack' | 'close') {
  busy.value = `${action}:${event.id}`
  try {
    if (action === 'ack') await ackEvent(event.id)
    else await closeEvent(event.id)
    toast.success(action === 'ack' ? '告警已确认' : '告警已关闭')
    await load()
  } catch (e) {
    error.value = describeMonitorError(e)
    toast.error(error.value)
  } finally {
    busy.value = ''
  }
}

function changeSize(size: number) {
  pageSize.value = size
  page.value = 1
}

watch(status, () => {
  page.value = 1
  void load()
})
watch([query, severity], () => {
  page.value = 1
})
onMounted(load)
watch(() => props.refreshKey, load)
</script>

<template>
  <UiCard :bordered="false" title="告警事件">
    <Toolbar>
      <template #start>
        <UiSelect v-model="status" class="status-filter" :options="statusOptions" />
        <UiSelect v-model="severity" class="severity-filter" :options="severityOptions" />
      </template>
      <template #context>
        <span class="hint">{{ filtered.length }} / {{ events.length }} 条 · 最多读取最近 500 条</span>
      </template>
      <template #end>
        <UiInput v-model="query" class="event-search" placeholder="搜索规则、节点或消息" allow-clear />
        <UiButton :loading="loading" @click="load">刷新</UiButton>
      </template>
    </Toolbar>

    <UiAlert v-if="error" type="error" title="告警事件读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>

    <div class="table-wrap">
      <UiTable
        :data="paged"
        :columns="columns"
        :pagination="false"
        :scroll="{ x: '100%', minWidth: 900 }"
        row-key="id"
        :loading="loading"
      >
        <template #time="{ record }">
          <span class="mono">{{ time(record.started_at) }}</span>
        </template>
        <template #rule="{ record }">
          <div class="cell">
            <strong>{{ record.rule_name }}</strong>
            <span class="hint">{{ record.node_id }}</span>
          </div>
        </template>
        <template #value="{ record }">
          <span class="mono">{{ record.value.toFixed(1) }}</span>
          <span class="hint block">
            {{ metricLabels[record.metric] ?? record.metric }}
            {{ operatorLabels[record.operator] ?? record.operator }}
            {{ record.threshold }}
          </span>
        </template>
        <template #severity="{ record }">
          <StatusTag :tone="severityTone(record.severity)" :text="severityLabels[record.severity] ?? record.severity" />
        </template>
        <template #status="{ record }">
          <StatusTag :tone="statusTone(record.status)" :text="statusLabels[record.status] ?? record.status" dot />
        </template>
        <template #actions="{ record }">
          <RowActions
            v-if="rowActions(record).length"
            :actions="rowActions(record)"
            :max-visible="1"
            @action="act(record, $event)"
          />
          <span v-else class="hint">已结束</span>
        </template>
        <template #empty>
          <EmptyState
            :kind="error ? 'error' : query || severity !== 'all' ? 'filtered' : 'empty'"
            :title="error ? '事件读取失败' : query || severity !== 'all' ? '没有匹配的事件' : '暂无告警事件'"
            :reason="error || (query || severity !== 'all' ? '当前筛选条件下没有告警事件。' : '阈值触发后，事件会按时间显示在这里。')"
            :next="error ? '检查监控存储后重试。' : query || severity !== 'all' ? '调整筛选或清除搜索后再试。' : '检查规则是否启用，或等待下一次采样。'"
          />
        </template>
      </UiTable>
    </div>

    <TableFooter
      :total="filtered.length"
      :shown="paged.length"
      :page="page"
      :page-size="pageSize"
      :page-sizes="[10, 20, 50, 100]"
      @page-change="page = $event"
      @page-size-change="changeSize"
    />
  </UiCard>
</template>

<style scoped>
.status-filter {
  width: var(--size-150);
}

.severity-filter {
  width: 130px;
}

.event-search {
  width: var(--size-240);
  max-width: 100%;
}

.table-wrap {
  min-width: 0;
  margin-top: var(--sp-12);
  overflow-x: auto;
}

.cell {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.mono {
  font-family: var(--font-mono);
}

.block {
  display: block;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .status-filter,
  .severity-filter,
  .event-search {
    width: 100%;
  }
}
</style>
