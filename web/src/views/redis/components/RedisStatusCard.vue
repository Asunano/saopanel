<script setup lang="ts">
import { computed } from 'vue'
import type { RedisStatus } from '../../../api/redis'
import { UiCard, UiDescriptions, UiTag } from '../../../components/ui'

const props = defineProps<{ status: RedisStatus }>()

function uptime(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return '—'
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor((seconds % 86400) / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  if (days > 0) return `${days} 天 ${hours} 小时`
  if (hours > 0) return `${hours} 小时 ${minutes} 分`
  return `${minutes} 分`
}

function bytes(value: number): string {
  if (!Number.isFinite(value) || value < 0) return '—'
  if (value === 0) return '0 B'
  if (value < 1024) return `${value} B`
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KiB`
  if (value < 1024 * 1024 * 1024) return `${(value / 1024 / 1024).toFixed(1)} MiB`
  return `${(value / 1024 / 1024 / 1024).toFixed(2)} GiB`
}

function when(seconds: number): string {
  if (!seconds) return '尚未保存'
  return new Date(seconds * 1000).toLocaleString('zh-CN', { hour12: false })
}

const rows = computed(() => [
  { label: '版本', value: props.status.version || '—' },
  { label: '运行时长', value: uptime(props.status.uptime_seconds) },
  { label: '客户端', value: String(props.status.connected_clients) },
  { label: 'DBSIZE', value: String(props.status.dbsize) },
  {
    label: '已用内存',
    value: props.status.used_memory_human || bytes(props.status.used_memory),
  },
  {
    label: 'maxmemory',
    value: props.status.maxmemory > 0 ? bytes(props.status.maxmemory) : '不限制',
  },
  { label: '淘汰策略', value: props.status.maxmemory_policy || '—' },
  {
    label: '命中 / 未命中',
    value: `${props.status.keyspace_hits} / ${props.status.keyspace_misses}`,
  },
  { label: 'RDB 上次保存', value: when(props.status.rdb_last_save_time) },
  { label: '慢日志', value: `${props.status.slowlog_len} 条` },
  { label: 'save', value: props.status.config.save || '未配置' },
  { label: 'appendonly', value: props.status.config.appendonly || '—' },
])
</script>

<template>
  <UiCard :bordered="false" title="运行状态">
    <div class="head">
      <UiTag :color="status.aof_enabled ? 'green' : 'gray'">
        AOF {{ status.aof_enabled ? '已启用' : '未启用' }}
      </UiTag>
      <span class="hint">数据来自 INFO、CONFIG GET 与 SLOWLOG LEN，不包含任何密码。</span>
    </div>
    <UiDescriptions :data="rows" :column="{ xs: 1, sm: 2, md: 2, lg: 3, xl: 3, xxl: 3 }" />
  </UiCard>
</template>

<style scoped>
.head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin-bottom: var(--sp-12);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
