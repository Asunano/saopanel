<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import {
  ackEvent,
  closeEvent,
  describeMonitorError,
  listEvents,
  type AlertEvent,
} from '../../../api/monitor'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiEmpty,
  UiSelect,
  UiTable,
  UiTag,
  toast,
} from '../../../components/ui'

const props = defineProps<{ refreshKey: number }>()
const events = ref<AlertEvent[]>([])
const status = ref('all')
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
const columns = [
  { title: '时间', dataIndex: 'started_at', slotName: 'time', width: 170 },
  { title: '规则 / 节点', dataIndex: 'rule_name', slotName: 'rule' },
  { title: '值 / 条件', dataIndex: 'value', slotName: 'value', width: 180 },
  { title: '级别', dataIndex: 'severity', slotName: 'severity', width: 100 },
  { title: '状态', dataIndex: 'status', slotName: 'status', width: 110 },
  { title: '操作', slotName: 'actions', width: 160 },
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
const severityLabels: Record<string, string> = {
  info: '提示',
  warning: '警告',
  critical: '严重',
}
const statusLabels: Record<string, string> = {
  firing: '触发中',
  acknowledged: '已确认',
  resolved: '已恢复',
  closed: '已关闭',
}

function severityColour(value: string): string {
  if (value === 'critical') return 'red'
  if (value === 'warning') return 'orange'
  return 'blue'
}

function statusColour(value: string): string {
  if (value === 'firing') return 'red'
  if (value === 'acknowledged') return 'orange'
  if (value === 'resolved') return 'green'
  return 'gray'
}

function time(ts: number): string {
  return new Date(ts * 1000).toLocaleString('zh-CN', { hour12: false })
}

async function load() {
  loading.value = true
  try {
    events.value = await listEvents(status.value)
    error.value = ''
  } catch (e) {
    error.value = describeMonitorError(e)
  } finally {
    loading.value = false
  }
}

async function act(event: AlertEvent, action: 'ack' | 'close') {
  busy.value = `${action}:${event.id}`
  try {
    if (action === 'ack') await ackEvent(event.id)
    else await closeEvent(event.id)
    toast.success(action === 'ack' ? '告警已确认' : '告警已关闭')
    await load()
  } catch (e) {
    toast.error(describeMonitorError(e))
    error.value = describeMonitorError(e)
  } finally {
    busy.value = ''
  }
}

onMounted(load)
watch(() => props.refreshKey, load)
watch(status, load)
</script>

<template>
  <UiCard :bordered="false" title="告警事件">
    <div class="toolbar">
      <div class="filter">
        <UiSelect v-model="status" :options="statusOptions" />
      </div>
      <UiButton :loading="loading" @click="load">刷新</UiButton>
      <span class="hint">恢复后自动 resolved；确认只改变处理状态，不会抑制未恢复事件。</span>
    </div>
    <UiAlert v-if="error" type="error" title="告警事件读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>
    <div class="table-wrap">
      <UiTable
        :data="events"
        :columns="columns"
        :pagination="false"
        :scroll="{ x: 900 }"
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
          <UiTag :color="severityColour(record.severity)" size="small">
            {{ severityLabels[record.severity] ?? record.severity }}
          </UiTag>
        </template>
        <template #status="{ record }">
          <UiTag :color="statusColour(record.status)" size="small">
            {{ statusLabels[record.status] ?? record.status }}
          </UiTag>
        </template>
        <template #actions="{ record }">
          <div class="row-actions">
            <UiButton
              v-if="record.status === 'firing'"
              size="small"
              :loading="busy === `ack:${record.id}`"
              @click="act(record, 'ack')"
            >
              确认
            </UiButton>
            <UiButton
              v-if="record.status === 'firing' || record.status === 'acknowledged'"
              size="small"
              status="danger"
              :loading="busy === `close:${record.id}`"
              @click="act(record, 'close')"
            >
              关闭
            </UiButton>
          </div>
        </template>
      </UiTable>
    </div>
    <UiEmpty v-if="!loading && events.length === 0 && !error" description="暂无告警事件" />
  </UiCard>
</template>

<style scoped>
.toolbar,
.row-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.toolbar {
  margin-bottom: var(--sp-12);
}

.filter {
  width: 160px;
  max-width: 100%;
}

.table-wrap {
  min-width: 0;
  overflow-x: auto;
}

.cell {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.row-actions {
  flex-wrap: nowrap;
}

.mono {
  font-family: var(--font-family-code);
}

.block {
  display: block;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
