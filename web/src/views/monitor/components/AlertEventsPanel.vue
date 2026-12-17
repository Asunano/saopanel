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
  TableFooter,
  Toolbar,
  UiAlert,
  UiButton,
  UiCard,
  UiInput,
  UiSelect,
  UiTable,
  UiTag,
  statusColor,
  toast,
  type RowActionItem,
  type StatusTone,
} from '../../../components/ui'
import { useNarrow } from '../../../composables/useNarrow'
import { metricLabels, operatorLabels, severityLabels } from '../labels'
import { clampPage, pageSlice } from '../pagination'

const props = defineProps<{ refreshKey: number }>()
const events = ref<AlertEvent[]>([])
const status = ref('all')
const severity = ref('all')
const query = ref('')
const page = ref(1)
const pageSize = ref(20)
const loading = ref(true)
const refreshing = ref(false)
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
const desktopColumns = [
  { title: '时间', dataIndex: 'started_at', slotName: 'time', width: 170 },
  { title: '规则 / 节点', dataIndex: 'rule_name', slotName: 'rule' },
  { title: '值 / 条件', dataIndex: 'value', slotName: 'value', width: 180 },
  { title: '级别', dataIndex: 'severity', slotName: 'severity', width: 100 },
  { title: '状态', dataIndex: 'status', slotName: 'status', width: 110 },
  { title: '操作', slotName: 'actions', width: 100 },
]
const narrow = useNarrow()
// Phone: time, which rule/node, its state and the ack/close menu.
const mobileColumns = [
  { title: '时间', dataIndex: 'started_at', slotName: 'time', width: 108 },
  { title: '规则 / 节点', dataIndex: 'rule_name', slotName: 'rule' },
  { title: '状态', dataIndex: 'status', slotName: 'status', width: 76 },
  { title: '操作', slotName: 'actions', width: 64 },
]
const columns = computed(() => (narrow.value ? mobileColumns : desktopColumns))
const scroll = computed(() => ({ x: '100%', minWidth: narrow.value ? 0 : 900 }))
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
const filterActive = computed(
  () => query.value.trim() !== '' || severity.value !== 'all' || status.value !== 'all',
)
const safePage = computed(() => clampPage(page.value, filtered.value.length, pageSize.value))
const paged = computed(() => pageSlice(filtered.value, page.value, pageSize.value))

watch(safePage, (next) => {
  if (page.value !== next) page.value = next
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
  refreshing.value = true
  try {
    events.value = await listEvents(status.value, '', 500)
    error.value = ''
  } catch (e) {
    error.value = describeMonitorError(e)
  } finally {
    loading.value = false
    refreshing.value = false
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
    // Acknowledge/close is one click; the panel's `error` is the load state and
    // must not be flipped by a failed action (it would replace the list with an
    // error page).
    toast.error(describeMonitorError(e))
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
  <UiCard title="告警事件">
    <Toolbar>
      <template #start>
        <div class="status-filter" role="group" aria-label="告警状态筛选">
          <UiSelect v-model="status" :options="statusOptions" />
        </div>
        <div class="severity-filter" role="group" aria-label="告警级别筛选">
          <UiSelect v-model="severity" :options="severityOptions" />
        </div>
      </template>
      <template #context>
        <span class="hint">{{ filtered.length }} / {{ events.length }} 条 · 最多读取最近 500 条</span>
      </template>
      <template #end>
        <UiInput v-model="query" class="event-search" placeholder="搜索规则、节点或消息" allow-clear />
        <UiButton :loading="loading || refreshing" @click="load">刷新</UiButton>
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
        :scroll="scroll"
        row-key="id"
        :loading="loading || refreshing"
        stripe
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
          <UiTag size="small" :color="statusColor(severityTone(record.severity))">
            {{ severityLabels[record.severity] ?? record.severity }}
          </UiTag>
        </template>
        <template #status="{ record }">
          <UiTag size="small" :color="statusColor(statusTone(record.status))">
            {{ statusLabels[record.status] ?? record.status }}
          </UiTag>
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
            :kind="error ? 'error' : filterActive ? 'filtered' : 'empty'"
            :title="error ? '事件读取失败' : filterActive ? '没有匹配的事件' : '暂无告警事件'"
            :reason="error || (filterActive ? '当前状态、级别或搜索条件下没有告警事件。' : '阈值触发后，事件会按时间显示在这里。')"
            :next="error ? '检查监控存储后重试。' : filterActive ? '调整状态/级别筛选或清除搜索后再试。' : '检查规则是否启用，或等待下一次采样。'"
          />
        </template>
      </UiTable>
    </div>

    <TableFooter
      :total="filtered.length"
      :shown="paged.length"
      :page="safePage"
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


.block {
  display: block;
}


@media (max-width: 720px) {
  .status-filter,
  .severity-filter,
  .event-search {
    width: 100%;
  }
}
</style>
