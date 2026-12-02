<script setup lang="ts">
import { onMounted, ref } from 'vue'
import {
  createRedisBackup,
  listRedisBackups,
  redisBackupDownloadURL,
  type RedisBackup,
} from '../../../api/redis'
import {
  EmptyState,
  TableFooter,
  Toolbar,
  UiAlert,
  UiButton,
  UiCard,
  UiTable,
  reportError,
  toast,
} from '../../../components/ui'

const props = withDefaults(defineProps<{ embedded?: boolean }>(), { embedded: false })

const backups = ref<RedisBackup[]>([])
const loading = ref(false)
const creating = ref(false)
const error = ref('')

const columns = [
  { title: '备份文件', dataIndex: 'name', slotName: 'name', width: 300 },
  { title: '大小', dataIndex: 'size', slotName: 'size', width: 120 },
  { title: '创建时间', dataIndex: 'created_at', slotName: 'created', width: 190 },
  { title: 'SHA-256', dataIndex: 'sha256', slotName: 'sha', width: 220 },
  { title: '操作', dataIndex: 'name', slotName: 'actions', width: 96, fixed: 'right' as const },
]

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
    const result = await listRedisBackups()
    backups.value = result.backups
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

function shortSHA(value?: string): string {
  if (!value) return '未报告'
  return value.length > 16 ? `${value.slice(0, 16)}…` : value
}

onMounted(load)
</script>

<template>
  <component
    :is="props.embedded ? 'section' : UiCard"
    v-bind="props.embedded ? { class: 'backups-embedded' } : { bordered: false }"
  >
    <Toolbar aria-label="Redis 备份工具栏">
      <template #start>
        <UiButton type="primary" :loading="creating" @click="create">创建一致性备份</UiButton>
      </template>
      <template #end>
        <span class="hint">同一时间只允许一个备份任务</span>
        <UiButton :loading="loading" @click="load">刷新</UiButton>
      </template>
    </Toolbar>

    <UiAlert type="info" title="V1 只做备份与下载">
      备份文件可以下载保存；恢复需要在维护窗口由后续版本或人工完成，本页面不会替换正在运行的 RDB。
    </UiAlert>
    <UiAlert v-if="error" type="error" title="读取备份列表失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>

    <div class="table-scroll">
      <UiTable
        :columns="columns"
        :data="backups"
        :loading="loading"
        :pagination="false"
        :bordered="false"
        :scroll="{ x: '100%', minWidth: 900 }"
        row-key="name"
        stripe
      >
        <template #name="{ record }">
          <span class="mono">{{ record.name }}</span>
        </template>
        <template #size="{ record }">{{ size(record.size) }}</template>
        <template #created="{ record }">{{ when(record.created_at) }}</template>
        <template #sha="{ record }">
          <span class="mono" :title="record.sha256">{{ shortSHA(record.sha256) }}</span>
        </template>
        <template #actions="{ record }">
          <UiButton size="small" @click="download(record)">下载</UiButton>
        </template>
        <template #empty>
          <EmptyState
            kind="empty"
            title="还没有 Redis 备份"
            reason="当前没有可下载的 RDB 备份文件。"
            next="创建一致性备份后，文件名、大小、时间与 SHA-256 会显示在这里。"
            cta="创建一致性备份"
            :busy="creating"
            @action="create"
          />
        </template>
      </UiTable>
    </div>

    <TableFooter
      :total="backups.length"
      :shown="backups.length"
      displayed-only
    />
  </component>
</template>

<style scoped>
.backups-embedded {
  display: flex;
  flex: 1 1 auto;
  height: 100%;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-12);
}

.table-scroll {
  overflow: auto;
  overscroll-behavior-x: contain;
}

.backups-embedded .table-scroll {
  flex: 1 1 auto;
  min-height: 0;
}

.mono {
  font-family: var(--font-family-code);
  font-size: var(--fs-hint);
  overflow-wrap: anywhere;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
