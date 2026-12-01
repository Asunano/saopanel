<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { getRedisStatus, type RedisStatus } from '../../api/redis'
import {
  PageHeader,
  PageShell,
  UiAlert,
  UiButton,
  UiSkeleton,
} from '../../components/ui'
import RedisBackups from './components/RedisBackups.vue'
import RedisKeyWorkspace from './components/RedisKeyWorkspace.vue'
import RedisStatusCard from './components/RedisStatusCard.vue'

const status = ref<RedisStatus | null>(null)
const statusLoading = ref(false)
const statusError = ref('')
const refreshing = ref(false)
const workspace = ref<InstanceType<typeof RedisKeyWorkspace> | null>(null)

function describe(e: unknown): string {
  const coded = e as { code?: unknown; message?: unknown }
  if (typeof coded?.code === 'string' && typeof coded?.message === 'string') {
    return `${coded.code}: ${coded.message}`
  }
  return e instanceof Error ? e.message : String(e)
}

async function loadStatus() {
  statusLoading.value = true
  try {
    status.value = await getRedisStatus()
    statusError.value = ''
  } catch (e) {
    statusError.value = describe(e)
  } finally {
    statusLoading.value = false
  }
}

async function refreshAll() {
  refreshing.value = true
  try {
    await Promise.all([loadStatus(), workspace.value?.reload()])
  } finally {
    refreshing.value = false
  }
}

onMounted(loadStatus)
</script>

<template>
  <PageShell>
    <PageHeader
      title="Redis"
      description="Redis 状态、keyspace、key 详情与 RDB 备份；面板不读取明文密码。"
      compact
      description-collapsible
    >
      <template #extra>
        <UiButton :loading="refreshing" @click="refreshAll">刷新</UiButton>
      </template>
    </PageHeader>

    <UiAlert v-if="statusError" type="error" title="Redis 状态不可用">
      {{ statusError }}
      <p class="hint">请确认 Redis 应用已安装并运行，且内置 redis-cli 与本地 socket 可用。</p>
      <template #action>
        <UiButton size="small" @click="loadStatus">重试</UiButton>
      </template>
    </UiAlert>

    <UiSkeleton v-if="statusLoading && !status" :animation="true" />
    <RedisStatusCard v-else-if="status" :status="status" />

    <RedisKeyWorkspace
      ref="workspace"
      @changed="loadStatus"
      @refresh="refreshAll"
    />

    <RedisBackups />
  </PageShell>
</template>

<style scoped>
.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
