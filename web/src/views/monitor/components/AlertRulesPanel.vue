<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type { NodeView } from '../../../api'
import {
  createRule, deleteRule, describeMonitorError, getMonitorOverview,
  listChannels, listRules, updateRule,
  type AlertRule, type AlertRuleInput, type NotificationChannel,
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
  UiTable,
  UiTag,
  UiTypedConfirm,
  statusColor,
  toast,
  type RowActionItem,
  type StatusTone,
} from '../../../components/ui'
import AlertRuleModal from './AlertRuleModal.vue'
import { useNarrow } from '../../../composables/useNarrow'
import { metricLabels, operatorLabels, severityLabels } from '../labels'
import { clampPage, pageSlice } from '../pagination'

const props = defineProps<{ refreshKey: number }>()
// Three roots, so fallthrough attributes need an explicit target (see UiCard).
defineOptions({ inheritAttrs: false })
const rules = ref<AlertRule[]>([])
const nodes = ref<NodeView[]>([])
const channels = ref<NotificationChannel[]>([])
const query = ref('')
const page = ref(1)
const pageSize = ref(20)
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
const modalOpen = ref(false)
const editing = ref<AlertRule | null>(null)
const saving = ref(false)
const saveError = ref('')
const removeTarget = ref<AlertRule | null>(null)
const removeOpen = ref(false)
const removing = ref(false)
const removeError = ref('')

const desktopColumns = [
  { title: '规则', dataIndex: 'name', slotName: 'name' },
  { title: '条件', dataIndex: 'threshold', slotName: 'condition' },
  { title: '持续', dataIndex: 'duration_sec', slotName: 'duration', width: 110 },
  { title: '级别', dataIndex: 'severity', slotName: 'severity', width: 100 },
  { title: '通知', dataIndex: 'channel_ids', slotName: 'channels', width: 150 },
  { title: '启用', dataIndex: 'enabled', slotName: 'enabled', width: 90 },
  { title: '操作', slotName: 'actions', width: 100 },
]
const narrow = useNarrow()
// Phone: the rule name, its severity and whether it fires, plus the menu.
const mobileColumns = [
  { title: '规则', dataIndex: 'name', slotName: 'name' },
  { title: '级别', dataIndex: 'severity', slotName: 'severity', width: 80 },
  { title: '启用', dataIndex: 'enabled', slotName: 'enabled', width: 64 },
  { title: '操作', slotName: 'actions', width: 64 },
]
const columns = computed(() => (narrow.value ? mobileColumns : desktopColumns))
const scroll = computed(() => ({ x: '100%', minWidth: narrow.value ? 0 : 900 }))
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
const safePage = computed(() => clampPage(page.value, filteredRules.value.length, pageSize.value))
const pagedRules = computed(() => pageSlice(filteredRules.value, page.value, pageSize.value))

watch(safePage, (next) => {
  if (page.value !== next) page.value = next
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
  refreshing.value = true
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
    refreshing.value = false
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
  <!-- The card, the rule dialog and the typed confirm are three roots, so Vue
       drops fallthrough attributes on a fragment: the tab panel's id, role and
       aria-labelledby (MonitorAlertsTab) used to reach nothing and the tab's
       aria-controls pointed at an element that did not exist. -->
  <UiCard v-bind="$attrs" title="阈值告警规则">
    <Toolbar>
      <template #start>
        <UiButton type="primary" size="small" @click="openCreate">新建规则</UiButton>
        <UiButton size="small" :loading="loading || refreshing" @click="load">刷新</UiButton>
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
        :scroll="scroll"
        row-key="id"
        :loading="loading || refreshing"
        stripe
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
          <UiTag size="small" :color="statusColor(severityTone(record.severity))">
            {{ severityLabels[record.severity] ?? record.severity }}
          </UiTag>
        </template>
        <template #enabled="{ record }">
          <UiTag size="small" :color="statusColor(record.enabled ? 'success' : 'neutral')">
            {{ record.enabled ? '启用' : '停用' }}
          </UiTag>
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
      :page="safePage"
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



@media (max-width: 720px) {
  .rule-search {
    width: 100%;
  }
}
</style>
