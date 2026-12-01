<script setup lang="ts">
import { onMounted, ref } from 'vue'
import {
  createRedisBackup,
  listRedisBackups,
  redisBackupDownloadURL,
  type RedisBackup,
} from '../../../api/redis'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiEmpty,
  reportError,
  toast,
} from '../../../components/ui'

const backups = ref<RedisBackup[]>([])
const loading = ref(false)
const creating = ref(false)
const error = ref('')

function describe(e: unknown): string {
  const coded = e as { code?: unknown; message?: unknown }
  if (typeof coded?.code === 'string' && typeof coded?.message === 'string') {
    return `${coded.code}: ${coded.message}`
  }
  return e instanceof Error ? e.message : String(e)
}

async function load() {
  loading.value = true
  try {
    const res = await listRedisBackups()
    backups.value = res.backups
    error.value = ''
  } catch (e) {
    error.value = describe(e)
  } finally {
    loading.value = false
  }
}

async function create() {
  creating.value = true
  try {
    const backup = await createRedisBackup()
    toast.success(`已创建 Redis 备份 ${backup.name}`)
    await load()
  } catch (e) {
    reportError(e, '创建 Redis 备份失败')
  } finally {
    creating.value = false
  }
}

function download(backup: RedisBackup) {
  const link = document.createElement('a')
  link.href = redisBackupDownloadURL(backup.name)
  link.download = backup.name
  link.rel = 'noopener'
  document.body.appendChild(link)
  link.click()
  link.remove()
}

function size(value: number): string {
  if (!Number.isFinite(value) || value < 0) return '—'
  if (value < 1024) return `${value} B`
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KiB`
  if (value < 1024 * 1024 * 1024) return `${(value / 1024 / 1024).toFixed(1)} MiB`
  return `${(value / 1024 / 1024 / 1024).toFixed(2)} GiB`
}

function when(value: string): string {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString('zh-CN', { hour12: false })
}

onMounted(load)
</script>

<template>
  <UiCard :bordered="false" title="RDB 备份">
    <UiAlert type="info" title="V1 只做备份与下载">
      备份文件可以下载保存；恢复需要在维护窗口由后续版本或人工完成，本页面不会替换正在运行的 RDB。
    </UiAlert>
    <div class="tools">
      <UiButton type="primary" :loading="creating" @click="create">创建一致性备份</UiButton>
      <UiButton :loading="loading" @click="load">刷新列表</UiButton>
      <span class="hint">同一时间只允许一个备份任务。</span>
    </div>
    <UiAlert v-if="error" type="error" title="读取备份列表失败">{{ error }}</UiAlert>
    <div v-if="loading" class="hint">正在读取备份列表…</div>
    <UiEmpty v-else-if="!backups.length" description="还没有 Redis 备份" />
    <div v-else class="list">
      <div v-for="backup in backups" :key="backup.name" class="item">
        <div class="main">
          <strong class="mono">{{ backup.name }}</strong>
          <span class="hint">{{ when(backup.created_at) }} · {{ size(backup.size) }}</span>
        </div>
        <UiButton size="small" @click="download(backup)">下载</UiButton>
      </div>
    </div>
  </UiCard>
</template>

<style scoped>
.tools,
.item {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.tools {
  margin: var(--sp-12) 0;
}

.list {
  display: flex;
  flex-direction: column;
  border: 1px solid var(--color-border-1);
  border-radius: var(--sp-4);
}

.item {
  padding: var(--sp-8);
  border-bottom: 1px solid var(--color-border-1);
}

.item:last-child {
  border-bottom: none;
}

.main {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
}

.mono {
  font-family: var(--font-family-code);
  overflow-wrap: anywhere;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
