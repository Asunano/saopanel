<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  describeSystemError,
  isSystemdUnavailable,
  listServices,
  serviceAction,
  type ServiceAction,
  type ServiceState,
  type SystemService,
} from '../../../api/system'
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
  UiSkeleton,
  UiSpin,
  UiTable,
  UiTag,
  UiTypedConfirm,
  statusColor,
  toast,
  type RowActionItem,
} from '../../../components/ui'
import {
  actionText,
  activeLabel,
  activeTone,
  enabledLabel,
  enabledTone,
  serviceColumns as columns,
  stateOptions,
} from './serviceFormat'

const props = defineProps<{ refreshKey: number }>()

const services = ref<SystemService[]>([])
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
const query = ref('')
const state = ref<ServiceState>('all')
const systemd = ref<boolean | null>(null)
const total = ref(0)
const truncated = ref(false)
const busy = ref('')
const pending = ref<{ unit: string; action: ServiceAction } | null>(null)
const confirmOpen = ref(false)
const confirmError = ref('')
const narrow = ref(false)
let media: MediaQueryList | null = null
let loadSeq = 0
const visibleColumns = computed(() =>
  narrow.value
    ? [
      { title: '服务', slotName: 'service' },
      { title: '状态', slotName: 'state', width: 76 },
      { title: '操作', slotName: 'actions', width: 124, fixed: 'right' },
    ]
    : columns,
)
const tableScroll = computed(() => (narrow.value ? { x: '100%', minWidth: 0 } : { x: 860 }))

const hasFilter = computed(() => query.value.trim() !== '' || state.value !== 'all')
const showInitialError = computed(() => !!error.value && services.value.length === 0)
const pendingTitle = computed(() =>
  pending.value ? `确认${actionText[pending.value.action]}服务` : '确认服务操作',
)
const pendingDescription = computed(() => {
  const item = pending.value
  if (!item) return ''
  if (needsConfirm(item.unit)) {
    return `即将对 ${item.unit} 执行${actionText[item.action]}。这是面板自身服务，中断会影响当前页面；请输入完整 unit 名称确认。`
  }
  return `即将对 ${item.unit} 执行${actionText[item.action]}。该服务属于系统关键单元，操作可能导致 SSH 或网络短暂中断；请输入完整 unit 名称确认。`
})

function isCriticalUnit(unit: string): boolean {
  return /^(ssh|sshd|dbus|network|NetworkManager|systemd-|dbus-)/.test(unit)
}

function protectedStop(service: SystemService): boolean {
  return isCriticalUnit(service.name)
}

function needsConfirm(unit: string): boolean {
  return unit.startsWith('saopanel') || unit.endsWith('-saopanel.service')
}

function requiresTypedConfirm(unit: string, action: ServiceAction): boolean {
  if (needsConfirm(unit)) return true
  return isCriticalUnit(unit) && (action === 'restart' || action === 'reload')
}

async function load() {
  const seq = ++loadSeq
  refreshing.value = true
  try {
    const result = await listServices(state.value, query.value)
    if (seq !== loadSeq) return
    services.value = result.services
    systemd.value = result.systemd
    total.value = result.total
    truncated.value = result.truncated
    error.value = ''
  } catch (e) {
    if (seq !== loadSeq) return
    error.value = describeSystemError(e)
    if (isSystemdUnavailable(e)) systemd.value = false
  } finally {
    if (seq === loadSeq) {
      loading.value = false
      refreshing.value = false
    }
  }
}

async function run(unit: string, action: ServiceAction, confirm = '') {
  busy.value = `${action}:${unit}`
  try {
    await serviceAction(unit, action, confirm)
    toast.success(`${unit}：${actionText[action]}已提交`)
    confirmOpen.value = false
    confirmError.value = ''
    await load()
  } catch (e) {
    const message = describeSystemError(e)
    // Dialog open: the reason belongs next to its input. Dialog closed: the
    // failure is one click and gets one toast, not a second inline copy.
    if (confirmOpen.value) confirmError.value = message
    else toast.error(message)
  } finally {
    busy.value = ''
  }
}

function requestAction(service: SystemService, action: ServiceAction) {
  if (requiresTypedConfirm(service.name, action)) {
    pending.value = { unit: service.name, action }
    confirmOpen.value = true
    confirmError.value = ''
    return
  }
  void run(service.name, action)
}

function rowActions(service: SystemService): RowActionItem[] {
  const primary: RowActionItem =
    service.active === 'active'
      ? { key: 'stop', label: '停止', danger: true, disabled: protectedStop(service), title: stopTitle(service) }
      : { key: 'start', label: '启动' }
  return [primary,
    { key: 'restart', label: '重启服务', disabled: service.active !== 'active' },
    { key: 'reload', label: '重载配置', disabled: service.active !== 'active' },
    { key: 'enable', label: '开机启用', disabled: service.enabled === 'enabled' },
    { key: 'disable', label: '禁用开机启动', danger: true, disabled: protectedStop(service) || service.enabled !== 'enabled', dividerBefore: true },
  ]
}

function onRowAction(service: SystemService, key: string) {
  requestAction(service, key as ServiceAction)
}

function submitConfirm(typed: string) {
  if (pending.value) void run(pending.value.unit, pending.value.action, typed)
}

function clearFilters() {
  const hadState = state.value !== 'all'
  query.value = ''
  state.value = 'all'
  if (!hadState) void load()
}

function stopTitle(service: SystemService): string {
  return protectedStop(service)
    ? 'SSH、网络与系统总线属于关键服务，后端拒绝停止；如确需调整请先在宿主维护窗口处理'
    : `停止 ${service.name}`
}

onMounted(load)
onMounted(() => {
  media = window.matchMedia('(max-width: 720px)')
  narrow.value = media.matches
  media.addEventListener('change', syncNarrow)
})
onBeforeUnmount(() => {
  media?.removeEventListener('change', syncNarrow)
})
watch(() => props.refreshKey, load)
watch(state, load)

function syncNarrow() {
  narrow.value = media?.matches ?? false
}
</script>

<template>
  <UiCard class="system-surface" flush fill>
    <div class="system-body" :aria-busy="loading || refreshing">
    <Toolbar aria-label="服务工具栏">
      <template #start>
        <UiTag size="small" :color="statusColor(systemd === null ? 'neutral' : systemd ? 'success' : 'warning')">
          {{ systemd === null ? 'systemd 状态未知' : systemd ? 'systemd 可用' : 'systemd 不可用' }}
        </UiTag>
        <!-- The words stay beside Arco's spin; a tip would stack under the icon and grow the toolbar. -->
        <div v-if="refreshing && services.length" class="hint row">
          <UiSpin :size="14" />
          <span>正在刷新服务列表…</span>
        </div>
      </template>
      <template #end>
        <div class="toolbar-filters">
          <UiInput
            v-model="query"
            class="service-search"
            allow-clear
            placeholder="按服务名或描述搜索"
            aria-label="搜索服务"
            @keyup.enter="load"
            @clear="load"
          />
          <div class="service-filter" role="group" aria-label="服务状态筛选">
            <UiSelect v-model="state" :options="stateOptions" aria-label="服务状态筛选" />
          </div>
          <UiButton :loading="refreshing" @click="load">查询</UiButton>
        </div>
      </template>
    </Toolbar>

    <UiAlert v-if="error && services.length" type="error" title="服务列表刷新失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>
    <UiAlert v-else-if="truncated" type="info">
      结果超过上限，只展示前 {{ services.length }} 个服务。请使用搜索或状态筛选缩小范围。
    </UiAlert>

    <div v-if="loading && !services.length && !error" class="system-state">
      <UiSkeleton :animation="true" />
    </div>
    <EmptyState
      v-else-if="showInitialError"
      class="system-state"
      kind="error"
      title="服务列表读取失败"
      :reason="error"
      next="确认节点 agent 在线且宿主 systemd 可用后重试；已有数据不会被清空。"
      cta="重试"
      @action="load"
    />
    <template v-else>
      <div class="table-wrap system-table-wrap">
        <UiTable
          :data="services"
          :columns="visibleColumns"
          :pagination="false"
          :scroll="tableScroll"
          :loading="loading"
          row-key="name"
          :size="narrow ? 'small' : 'large'"
          table-layout-fixed
          stripe
        >
          <template #service="{ record }">
            <div class="service-cell">
              <div class="service-name">
                <strong class="mono" :title="record.name">{{ record.name }}</strong>
                <UiTag v-if="protectedStop(record)" size="small" color="orange" title="停止或禁用会被后端拒绝；重启需要输入 unit 名称确认。">
                  关键服务
                </UiTag>
              </div>
              <span class="hint">
                {{ record.description && record.description !== record.name ? record.description : '无描述' }}
              </span>
            </div>
          </template>
          <template #state="{ record }">
            <UiTag size="small" :color="statusColor(activeTone(record.active))">
              {{ activeLabel(record.active) || '—' }}
            </UiTag>
            <span class="hint block">{{ record.sub || '—' }}</span>
          </template>
          <template #enabled="{ record }">
            <UiTag size="small" :color="statusColor(enabledTone(record.enabled))">
              {{ enabledLabel(record.enabled) }}
            </UiTag>
          </template>
          <template #actions="{ record }">
            <RowActions
              :actions="rowActions(record)"
              :max-visible="1"
              @action="onRowAction(record, $event)"
            />
          </template>
          <template #empty>
            <EmptyState
              :kind="hasFilter ? 'filtered' : 'empty'"
              :title="hasFilter ? '没有匹配的服务' : '没有可管理的服务'"
              :reason="
                hasFilter
                  ? '当前搜索词或状态筛选下没有服务。'
                  : '宿主 systemd 没有返回服务单元；容器环境通常无法管理宿主服务。'
              "
              :next="
                hasFilter
                  ? '调整搜索词或状态筛选后再试。'
                  : '确认宿主机正在运行 systemd，然后重新探测。'
              "
              :cta="hasFilter ? '清除筛选' : '重新加载'"
              @action="hasFilter ? clearFilters() : load()"
            />
          </template>
        </UiTable>
      </div>
      <TableFooter :total="total" :shown="services.length" displayed-only>
        <template #summary>
          <span>共 {{ total }} 个单位</span>
          <span v-if="truncated">· 已截断，请缩小筛选</span>
        </template>
      </TableFooter>
    </template>
    </div>
  </UiCard>

  <UiTypedConfirm
    v-model:visible="confirmOpen"
    :title="pendingTitle"
    :expected="pending?.unit ?? ''"
    :description="pendingDescription"
    :confirm-label="pending ? `${actionText[pending.action]}服务` : '确认'"
    :busy="!!busy"
    :error="confirmError"
    danger
    @confirm="submitConfirm"
  />
</template>

<style scoped>
.table-wrap { overflow-x: auto; }
</style>

<style scoped src="./SystemWorkSurface.css"></style>
<style scoped src="./SystemServicesTab.css"></style>
