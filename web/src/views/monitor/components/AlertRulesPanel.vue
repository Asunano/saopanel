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
  UiAlert,
  UiButton,
  UiCard,
  UiEmpty,
  UiTable,
  UiTag,
  UiTypedConfirm,
  toast,
} from '../../../components/ui'
import AlertRuleModal from './AlertRuleModal.vue'

const props = defineProps<{ refreshKey: number }>()
const rules = ref<AlertRule[]>([])
const nodes = ref<NodeView[]>([])
const channels = ref<NotificationChannel[]>([])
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
  { title: '启用', dataIndex: 'enabled', slotName: 'enabled', width: 80 },
  { title: '操作', slotName: 'actions', width: 150 },
]
const metricLabels: Record<string, string> = {
  cpu: 'CPU',
  mem: '内存',
  disk: '根盘',
  load1: '负载 1m',
  load5: '负载 5m',
  load15: '负载 15m',
}
const operatorLabels: Record<string, string> = {
  gt: '>',
  gte: '>=',
  lt: '<',
  lte: '<=',
}
const severityLabels: Record<string, string> = {
  info: '提示',
  warning: '警告',
  critical: '严重',
}
const channelNames = computed(() => {
  const map = new Map<string, string>()
  for (const channel of channels.value) map.set(channel.id, channel.name)
  return map
})

function severityColour(severity: string): string {
  if (severity === 'critical') return 'red'
  if (severity === 'warning') return 'orange'
  return 'blue'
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

async function load() {
  loading.value = true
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

onMounted(load)
watch(() => props.refreshKey, load)
</script>

<template>
  <UiCard :bordered="false" title="阈值告警规则">
    <div class="toolbar">
      <span class="hint">条件持续满足 duration 才触发；每个规则/节点同一时间只有一条未关闭事件。</span>
      <UiButton type="primary" size="small" @click="openCreate">新建规则</UiButton>
    </div>
    <UiAlert v-if="error" type="error" title="告警规则读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>
    <div class="table-wrap">
      <UiTable
        :data="rules"
        :columns="columns"
        :pagination="false"
        :scroll="{ x: 900 }"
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
        <template #duration="{ record }">
          <span>{{ duration(record.duration_sec) }}</span>
        </template>
        <template #channels="{ record }">
          <span class="hint">
            {{ record.channel_ids.map((id: string) => channelNames.get(id) ?? id).join('、') || '站内事件' }}
          </span>
        </template>
        <template #severity="{ record }">
          <UiTag :color="severityColour(record.severity)" size="small">
            {{ severityLabels[record.severity] ?? record.severity }}
          </UiTag>
        </template>
        <template #enabled="{ record }">
          <UiTag :color="record.enabled ? 'green' : 'gray'" size="small">
            {{ record.enabled ? '启用' : '停用' }}
          </UiTag>
        </template>
        <template #actions="{ record }">
          <div class="row-actions">
            <UiButton size="small" @click="openEdit(record)">编辑</UiButton>
            <UiButton size="small" status="danger" @click="askRemove(record)">删除</UiButton>
          </div>
        </template>
      </UiTable>
    </div>
    <UiEmpty v-if="!loading && rules.length === 0 && !error" description="还没有告警规则">
      建议先为 CPU、内存和根盘各建一条“持续 5 分钟”的阈值规则。
    </UiEmpty>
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
.toolbar,
.row-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.toolbar {
  justify-content: space-between;
  margin-bottom: var(--sp-12);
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
