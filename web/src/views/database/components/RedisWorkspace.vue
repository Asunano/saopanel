<script setup lang="ts">
// Redis is the database page's third engine: a management workspace styled
// like the Baota Redis page. The component stays mounted behind v-show, so
// status failures only toast while the engine is active; an explicit refresh or
// retry always reports the error. Every request carries the selected remote
// connection id (`conn`), while an empty value means the local server.
import { computed, onMounted, ref, watch } from 'vue'
import {
  getRedisStatus,
  listRedisConnections,
  type RedisConnection,
  type RedisStatus,
} from '../../../api/redis'
import { describeApiError } from '../../../errors'
import {
  EmptyState,
  UiButton,
  UiCard,
  UiIcon,
  UiModal,
  UiSelect,
  UiSkeleton,
  toast,
} from '../../../components/ui'
import RedisBackupsDialog from './redis/RedisBackupsDialog.vue'
import RedisFlushDialog from './redis/RedisFlushDialog.vue'
import RedisKeyWorkspace from './redis/RedisKeyWorkspace.vue'
import RedisRemoteDialog from './redis/RedisRemoteDialog.vue'
import RedisStatusCard from './redis/RedisStatusCard.vue'

const props = withDefaults(defineProps<{ active?: boolean }>(), { active: true })
const emit = defineEmits<{ (e: 'status', reachable: boolean): void }>()

const status = ref<RedisStatus | null>(null)
const statusLoading = ref(false)
const statusError = ref('')
const statusOpen = ref(false)
const refreshing = ref(false)
const workspace = ref<InstanceType<typeof RedisKeyWorkspace> | null>(null)
const selectedConn = ref('')
const connections = ref<RedisConnection[]>([])
const remoteOpen = ref(false)
const backupsOpen = ref(false)
const flushOpen = ref(false)
const currentDB = ref(0)

let statusToken = 0
let connToken = 0

const statusOk = computed(() => !!status.value && !statusError.value)
const serverOptions = computed(() => [
  { label: '本地服务器', value: '' },
  ...connections.value.map((c) => ({
    label: `${c.name} (${c.host}:${c.port})`,
    value: c.id,
  })),
])
const selectedConnLabel = computed(() => {
  const row = connections.value.find((c) => c.id === selectedConn.value)
  return row?.name ?? (selectedConn.value || '本地服务器')
})

async function loadStatus(explicit = false) {
  const conn = selectedConn.value
  const token = ++statusToken
  statusLoading.value = true
  try {
    const result = await getRedisStatus(conn)
    if (token !== statusToken) return
    status.value = result
    statusError.value = ''
    emit('status', true)
  } catch (e) {
    if (token !== statusToken) return
    const message = describeApiError(e)
    statusError.value = message
    emit('status', false)
    if (explicit || props.active) toast.error(`Redis 状态读取失败：${message}`)
  } finally {
    if (token === statusToken) statusLoading.value = false
  }
}

async function loadConnections() {
  const token = ++connToken
  try {
    const result = await listRedisConnections()
    if (token !== connToken) return
    connections.value = result.connections ?? []
  } catch {
    // Silent on mount; opening the remote dialog retries and reports errors.
  }
}

async function refreshAll() {
  refreshing.value = true
  try {
    await Promise.all([loadStatus(true), workspace.value?.reload(true)])
  } finally {
    refreshing.value = false
  }
}

function openCreateKey() {
  workspace.value?.openCreate()
}

function onConnections(list: RedisConnection[]) {
  connections.value = list
}

function onSelectConn(id: string) {
  remoteOpen.value = false
  if (selectedConn.value === id) return
  selectedConn.value = id
}

function onKeysChanged() {
  void loadStatus(false)
}

async function onFlushed() {
  await Promise.all([loadStatus(false), workspace.value?.refreshFromStart()])
}

watch(
  () => props.active,
  (active, was) => {
    if (active && was === false && statusError.value && !statusLoading.value) {
      toast.error(`Redis 状态读取失败：${statusError.value}`)
    }
  },
)

watch(selectedConn, () => {
  statusOpen.value = false
  status.value = null
  statusError.value = ''
  void loadStatus(false)
})

onMounted(() => {
  void loadConnections()
  void loadStatus(false)
})

defineExpose({ refresh: refreshAll, reloadStatus: loadStatus })
</script>

<template>
  <div class="redis-workspace-view">
    <UiCard class="topbar" flush>
      <div class="topbar-inner">
        <div class="topbar-start">
          <strong class="brand">Redis</strong>
          <span class="hint">{{ `v${status?.version || '—'}` }}</span>
          <UiButton type="primary" size="small" @click="openCreateKey">添加Key</UiButton>
          <UiButton size="small" @click="remoteOpen = true">远程数据库</UiButton>
          <UiButton size="small" @click="backupsOpen = true">备份列表</UiButton>
          <UiButton size="small" @click="flushOpen = true">清空数据库</UiButton>
          <UiButton
            size="small"
            :loading="refreshing || statusLoading"
            @click="refreshAll"
          >
            <template #icon><UiIcon name="refresh" :size="14" /></template>
            刷新
          </UiButton>
          <UiButton size="small" @click="statusOpen = true">状态详情</UiButton>
        </div>
        <div class="topbar-end">
          <UiSelect
            v-model="selectedConn"
            class="server-select"
            :options="serverOptions"
            aria-label="Redis 服务器"
          />
          <span
            class="status-dot"
            :class="statusOk ? 'is-ok' : statusError ? 'is-bad' : 'is-idle'"
            aria-hidden="true"
          />
          <span
            class="status-text"
            :class="statusOk ? 'is-ok' : statusError ? 'is-bad' : ''"
          >
            {{ statusOk ? '状态: 正常' : '状态: 异常' }}
          </span>
        </div>
      </div>
    </UiCard>

    <div class="keyspace-wrap">
      <RedisKeyWorkspace
        ref="workspace"
        :status="status"
        :active="active"
        :conn="selectedConn"
        @changed="onKeysChanged"
        @db="currentDB = $event"
      />
    </div>

    <UiModal
      :visible="statusOpen"
      title="Redis 状态"
      :width="900"
      @cancel="statusOpen = false"
    >
      <UiSkeleton v-if="statusLoading && !status" :animation="true" />
      <RedisStatusCard v-else-if="status" :status="status" />
      <EmptyState
        v-else
        kind="empty"
        title="Redis 状态不可用"
        reason="无法读取当前 Redis 实例的运行状态。"
        next="确认 Redis 已安装并运行后重试。"
        cta="重试"
        :busy="statusLoading"
        @action="loadStatus(true)"
      />
      <template #footer>
        <UiButton @click="statusOpen = false">关闭</UiButton>
      </template>
    </UiModal>

    <RedisBackupsDialog v-model:visible="backupsOpen" :conn="selectedConn" />
    <RedisRemoteDialog
      v-model:visible="remoteOpen"
      :selected="selectedConn"
      @select="onSelectConn"
      @update:connections="onConnections"
    />
    <RedisFlushDialog
      v-model:visible="flushOpen"
      :db="currentDB"
      :conn="selectedConn"
      :conn-label="selectedConnLabel"
      @flushed="onFlushed"
    />
  </div>
</template>

<style scoped>
.redis-workspace-view {
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-12);
}

.topbar {
  flex: 0 0 auto;
  min-width: 0;
}

.topbar-inner {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8) var(--sp-12);
  min-width: 0;
  padding: var(--sp-12) var(--sp-16);
}

.topbar-start,
.topbar-end {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  min-width: 0;
}

.server-select {
  width: var(--size-220);
  max-width: 100%;
}

.brand {
  font-size: var(--fs-section);
}

.status-dot {
  flex: 0 0 auto;
  width: var(--sp-8);
  height: var(--sp-8);
  border-radius: var(--border-radius-round);
  background: var(--color-text-3);
}

.status-dot.is-ok {
  background: rgb(var(--success-6));
}

.status-dot.is-bad {
  background: rgb(var(--danger-6));
}

.status-text {
  color: var(--color-text-2);
  font-size: var(--fs-body);
}

.status-text.is-ok {
  color: rgb(var(--success-6));
}

.status-text.is-bad {
  color: rgb(var(--danger-6));
}

.keyspace-wrap {
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
}

@media (max-width: 720px) {
  .redis-workspace-view {
    flex: 0 0 auto;
  }

  .keyspace-wrap {
    flex: 0 0 auto;
  }

  .topbar-end {
    width: 100%;
  }

  .server-select {
    flex: 1 1 var(--size-180);
    width: auto;
  }
}
</style>
