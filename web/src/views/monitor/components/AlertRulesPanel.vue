<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type { NodeView } from '../../../api'
import {
  createRule,
  deleteRule,
  describeMonitorError,
  getMonitorOverview,
  listChannels,
  listRules,
  updateRule,
  type AlertRule,
  type AlertRuleInput,
  type NotificationChannel,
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
  UiTable,
  UiTypedConfirm,
  toast,
  type RowActionItem,
  type StatusTone,
} from '../../../components/ui'
import AlertRuleModal from './AlertRuleModal.vue'

const props = defineProps<{ refreshKey: number }>()
const rules = ref<AlertRule[]>([])
const nodes = ref<NodeView[]>([])
const channels = ref<NotificationChannel[]>([])
const query = ref('')
const page = ref(1)
const pageSize = ref(20)
const loading = ref(true)
const error = ref('')
const modalOpen = ref(false)
const editing = ref<AlertRule | null>(null)
const saving = ref(false)
const saveError = ref('')
const removeTarget = ref<AlertRule | null>(null)
const removeOpen = ref(false)
const removing = ref(false)
const removeError = ref('')

const columns = [
  { title: '规则', dataIndex: 'name', slotName: 'name' },
  { title: '条件', dataIndex: 'threshold', slotName: 'condition' },
  { title: '持续', dataIndex: 'duration_sec', slotName: 'duration', width: 110 },
  { title: '级别', dataIndex: 'severity', slotName: 'severity', width: 100 },
  { title: '通知', dataIndex: 'channel_ids', slotName: 'channels', width: 150 },
  { title: '启用', dataIndex: 'enabled', slotName: 'enabled', width: 90 },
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
const channelNames = computed(() => {
  const map = new Map<string, string>()
  for (const channel of channels.value) map.set(channel.id, channel.name)
  return map
})
const filteredRules = computed(() => {
  const needle = query.value.trim().toLowerCase()
  if (!needle) return rules.value
  return rules.value.filter((rule) =>
    [rule.name, rule.node_id, condition(rule), severityLabels[rule.severity]]
      .filter(Boolean)
      .some((value) => String(value).toLowerCase().includes(needle)),
  )
})
const pagedRules = computed(() => {
  const start = (page.value - 1) * pageSize.value
  return filteredRules.value.slice(start, start + pageSize.value)
})

function severityTone(value: string): StatusTone {
  if (value === 'critical') return 'danger'
  if (value === 'warning') return 'warning'
  return 'info'
}

function condition(rule: AlertRule): string {
  return `${metricLabels[rule.metric] ?? rule.metric} ${operatorLabels[rule.operator] ?? rule.operator} ${rule.threshold}`
}

function duration(sec: number): string {
  if (sec === 0) return '立即'
  if (sec < 60) return `${sec} 秒`
  if (sec < 3600) return `${Math.round(sec / 60)} 分钟`
  return `${(sec / 3600).toFixed(1)} 小时`
}

function rowActions(rule: AlertRule): RowActionItem[] {
  return [
    { key: 'edit', label: '编辑' },
    { key: 'delete', label: '删除', danger: true, dividerBefore: true, title: `删除 ${rule.name}` },
  ]
}

function act(rule: AlertRule, key: string) {
  if (key === 'edit') openEdit(rule)
  else if (key === 'delete') askRemove(rule)
}

async function load() {
  loading.value = !rules.value.length
  try {
    const [ruleList, overview, channelList] = await Promise.all([
      listRules(),
      getMonitorOverview(),
      listChannels(),
    ])
    rules.value = ruleList
    nodes.value = overview.nodes
    channels.value = channelList
    error.value = ''
  } catch (e) {
    error.value = describeMonitorError(e)
  } finally {
    loading.value = false
  }
}

function openCreate() {
  editing.value = null
  saveError.value = ''
  modalOpen.value = true
}

function openEdit(rule: AlertRule) {
  editing.value = rule
  saveError.value = ''
  modalOpen.value = true
}

async function submit(input: AlertRuleInput) {
  saving.value = true
  saveError.value = ''
  try {
    if (editing.value) await updateRule(editing.value.id, input)
    else await createRule(input)
    toast.success(editing.value ? '告警规则已更新' : '告警规则已创建')
    modalOpen.value = false
    await load()
  } catch (e) {
    saveError.value = describeMonitorError(e)
  } finally {
    saving.value = false
  }
}

function askRemove(rule: AlertRule) {
  removeTarget.value = rule
  removeError.value = ''
  removeOpen.value = true
}

async function remove(typed: string) {
  if (!removeTarget.value) return
  removing.value = true
  try {
    await deleteRule(removeTarget.value.id, typed)
    toast.success('告警规则已删除')
    removeOpen.value = false
    await load()
  } catch (e) {
    removeError.value = describeMonitorError(e)
  } finally {
    removing.value = false
  }
}

function changeSize(size: number) {
  pageSize.value = size
  page.value = 1
}

watch(query, () => {
  page.value = 1
})
onMounted(load)
watch(() => props.refreshKey, load)
</script>

<template>
  <UiCard :bordered="false" title="阈值告警规则">
    <Toolbar>
      <template #start>
        <UiButton type="primary" size="small" @click="openCreate">新建规则</UiButton>
        <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
      </template>
      <template #context>
        <span class="hint">{{ filteredRules.length }} 条规则 · 条件持续满足后才触发</span>
      </template>
      <template #end>
        <UiInput v-model="query" class="rule-search" placeholder="搜索规则、节点或条件" allow-clear />
      </template>
    </Toolbar>

    <UiAlert v-if="error" type="error" title="告警规则读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>

    <div class="table-wrap">
      <UiTable
        :data="pagedRules"
        :columns="columns"
        :pagination="false"
        :scroll="{ x: '100%', minWidth: 900 }"
        row-key="id"
        :loading="loading"
      >
        <template #name="{ record }">
          <div class="cell">
            <strong>{{ record.name }}</strong>
            <span class="hint">{{ record.node_id || '全部在线节点' }}</span>
          </div>
        </template>
        <template #condition="{ record }">
          <span class="mono">{{ condition(record) }}</span>
        </template>
        <template #duration="{ record }">{{ duration(record.duration_sec) }}</template>
        <template #channels="{ record }">
          <span class="hint">
            {{ record.channel_ids.map((id: string) => channelNames.get(id) ?? id).join('、') || '站内事件' }}
          </span>
        </template>
        <template #severity="{ record }">
          <StatusTag :tone="severityTone(record.severity)" :text="severityLabels[record.severity] ?? record.severity" />
        </template>
        <template #enabled="{ record }">
          <StatusTag :tone="record.enabled ? 'success' : 'neutral'" :text="record.enabled ? '启用' : '停用'" />
        </template>
        <template #actions="{ record }">
          <RowActions :actions="rowActions(record)" :max-visible="1" @action="act(record, $event)" />
        </template>
        <template #empty>
          <EmptyState
            :kind="error ? 'error' : query ? 'filtered' : 'empty'"
            :title="error ? '规则读取失败' : query ? '没有匹配的规则' : '还没有告警规则'"
            :reason="error || (query ? '当前搜索条件下没有规则。' : '建议先为 CPU、内存和根盘各建一条持续 5 分钟的阈值规则。')"
            :next="error ? '检查监控存储后重试。' : query ? '清除搜索后再试。' : '新建规则后，事件会显示在告警事件页。'"
          />
        </template>
      </UiTable>
    </div>

    <TableFooter
      :total="filteredRules.length"
      :shown="pagedRules.length"
      :page="page"
      :page-size="pageSize"
      :page-sizes="[10, 20, 50]"
      @page-change="page = $event"
      @page-size-change="changeSize"
    />
  </UiCard>

  <AlertRuleModal
    v-model:visible="modalOpen"
    :rule="editing"
    :nodes="nodes"
    :channels="channels"
    :busy="saving"
    :error="saveError"
    @submit="submit"
  />

  <UiTypedConfirm
    v-model:visible="removeOpen"
    title="删除告警规则"
    :expected="removeTarget?.name ?? ''"
    :description="`删除后不再评估 ${removeTarget?.name ?? ''}；历史事件会保留。`"
    confirm-label="删除规则"
    :busy="removing"
    :error="removeError"
    danger
    @confirm="remove"
  />
</template>

<style scoped>
.rule-search {
  width: var(--size-260);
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

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .rule-search {
    width: 100%;
  }
}
</style>
