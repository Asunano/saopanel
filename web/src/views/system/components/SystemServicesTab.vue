<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  describeSystemError,
  listServices,
  serviceAction,
  type ServiceAction,
  type ServiceState,
  type SystemService,
} from '../../../api/system'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiEmpty,
  UiInput,
  UiModal,
  UiSelect,
  UiTable,
  UiTag,
  UiTypedConfirm,
  toast,
} from '../../../components/ui'

const props = defineProps<{ refreshKey: number }>()

const services = ref<SystemService[]>([])
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
const query = ref('')
const state = ref<ServiceState>('all')
const total = ref(0)
const truncated = ref(false)
const busy = ref('')
const moreTarget = ref<SystemService | null>(null)
const moreOpen = ref(false)
const pending = ref<{ unit: string; action: ServiceAction } | null>(null)
const confirmOpen = ref(false)
const confirmError = ref('')
let loadSeq = 0

const stateOptions = [
  { label: '全部状态', value: 'all' },
  { label: '运行中', value: 'active' },
  { label: '未运行', value: 'inactive' },
  { label: '失败', value: 'failed' },
  { label: '已启用', value: 'enabled' },
  { label: '已禁用', value: 'disabled' },
]
const columns = [
  { title: '服务', dataIndex: 'name', slotName: 'service' },
  { title: '状态', dataIndex: 'active', slotName: 'state', width: 150 },
  { title: '开机启动', dataIndex: 'enabled', slotName: 'enabled', width: 120 },
  { title: '操作', slotName: 'actions', width: 260 },
]
const actionText: Record<ServiceAction, string> = {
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

const pendingTitle = computed(() =>
  pending.value ? `${actionText[pending.value.action]}面板服务` : '确认服务操作',
)
const pendingDescription = computed(() => {
  if (!pending.value) return ''
  return `即将对 ${pending.value.unit} 执行 ${actionText[pending.value.action]}。面板自身服务中断会影响当前页面。`
})

function protectedStop(service: SystemService): boolean {
  return /^(ssh|sshd|dbus|network|NetworkManager|systemd-|dbus-)/.test(service.name)
}

function needsConfirm(unit: string): boolean {
  return unit.startsWith('saopanel') || unit.endsWith('-saopanel.service')
}

function colour(active: string): string {
  if (active === 'active') return 'green'
  if (active === 'failed') return 'red'
  return 'gray'
}

function activeLabel(value: string): string {
  return activeText[value] ?? value
}

function enabledLabel(value: string): string {
  return enabledText[value] ?? value
}

async function load() {
  const seq = ++loadSeq
  refreshing.value = true
  try {
    const result = await listServices(state.value, query.value)
    if (seq !== loadSeq) return
    services.value = result.services
    total.value = result.total
    truncated.value = result.truncated
    error.value = ''
  } catch (e) {
    if (seq !== loadSeq) return
    error.value = describeSystemError(e)
    services.value = []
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
    if (confirmOpen.value) confirmError.value = message
    else error.value = message
    toast.error(message)
  } finally {
    busy.value = ''
  }
}

function requestAction(service: SystemService, action: ServiceAction) {
  moreOpen.value = false
  if (needsConfirm(service.name)) {
    pending.value = { unit: service.name, action }
    confirmOpen.value = true
    confirmError.value = ''
    return
  }
  void run(service.name, action)
}

function openMore(service: SystemService) {
  moreTarget.value = service
  moreOpen.value = true
}

function submitConfirm(typed: string) {
  if (pending.value) void run(pending.value.unit, pending.value.action, typed)
}

onMounted(load)
watch(() => props.refreshKey, load)
watch(state, load)
</script>

<template>
  <UiCard :bordered="false" title="systemd 服务">
    <div class="toolbar">
      <div class="search">
        <UiInput v-model="query" placeholder="按服务名或描述搜索" @keyup.enter="load" />
      </div>
      <div class="filter">
        <UiSelect v-model="state" :options="stateOptions" />
      </div>
      <UiButton :loading="refreshing" @click="load">查询</UiButton>
      <span class="hint">
        显示 {{ services.length }} / {{ total }} 个单位
        <template v-if="truncated">· 已截断，请缩小筛选</template>
      </span>
    </div>

    <UiAlert v-if="error" type="error" title="服务列表读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>
    <UiAlert v-else-if="truncated" type="info">
      结果超过上限，只展示前 200 个服务。请使用搜索或状态筛选。
    </UiAlert>

    <div class="table-wrap">
      <UiTable
        :data="services"
        :columns="columns"
        :pagination="false"
        :scroll="{ x: 860 }"
        row-key="name"
        :loading="loading"
      >
        <template #service="{ record }">
          <div class="service-cell">
            <strong class="mono">{{ record.name }}</strong>
            <span class="hint">{{ record.description || '无描述' }}</span>
          </div>
        </template>
        <template #state="{ record }">
          <UiTag :color="colour(record.active)" size="small" :title="record.active">
            {{ activeLabel(record.active) || '—' }}
          </UiTag>
          <span class="hint block">{{ record.sub || '—' }}</span>
        </template>
        <template #enabled="{ record }">
          <span class="mono" :title="record.enabled">{{ enabledLabel(record.enabled) }}</span>
        </template>
        <template #actions="{ record }">
          <div class="row-actions">
            <UiButton
              v-if="record.active !== 'active'"
              size="small"
              type="primary"
              :loading="busy === `start:${record.name}`"
              @click="requestAction(record, 'start')"
            >
              启动
            </UiButton>
            <UiButton
              v-else
              size="small"
              status="danger"
              :disabled="protectedStop(record)"
              :loading="busy === `stop:${record.name}`"
              @click="requestAction(record, 'stop')"
            >
              停止
            </UiButton>
            <UiButton
              size="small"
              :disabled="record.active !== 'active'"
              :loading="busy === `restart:${record.name}`"
              @click="requestAction(record, 'restart')"
            >
              重启
            </UiButton>
            <UiButton size="small" @click="openMore(record)">更多</UiButton>
          </div>
        </template>
      </UiTable>
    </div>

    <UiEmpty v-if="!loading && services.length === 0 && !error" description="没有匹配的服务">
      如果宿主机没有运行 systemd，服务管理不可用；容器中请直接管理容器。
    </UiEmpty>
  </UiCard>

  <UiModal v-model:visible="moreOpen" :title="moreTarget?.name" :footer="false" :width="480">
    <p class="hint">选择操作。停止或禁用系统关键服务会被后端拒绝。</p>
    <div v-if="moreTarget" class="more-grid">
      <UiButton
        :disabled="moreTarget.active !== 'active'"
        @click="requestAction(moreTarget, 'reload')"
      >
        重载配置
      </UiButton>
      <UiButton
        :disabled="moreTarget.enabled === 'enabled'"
        @click="requestAction(moreTarget, 'enable')"
      >
        开机启用
      </UiButton>
      <UiButton
        status="danger"
        :disabled="protectedStop(moreTarget) || moreTarget.enabled !== 'enabled'"
        @click="requestAction(moreTarget, 'disable')"
      >
        禁用开机启动
      </UiButton>
    </div>
  </UiModal>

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

.search {
  flex: 1 1 260px;
  min-width: 0;
}

.filter {
  width: 140px;
  max-width: 100%;
}

.table-wrap {
  min-width: 0;
  overflow-x: auto;
}

.service-cell {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  min-width: 0;
}

.row-actions {
  flex-wrap: nowrap;
}

.more-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(140px, 1fr));
  gap: var(--sp-8);
  margin-top: var(--sp-12);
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

@media (max-width: 720px) {
  .search,
  .filter {
    flex: 1 1 100%;
    width: 100%;
  }
}
</style>
