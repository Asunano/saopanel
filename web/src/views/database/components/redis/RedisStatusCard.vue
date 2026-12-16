<script setup lang="ts">
// P9-2：Redis 页的主视图是"总体状态"，不是管理工具。这里只读 INFO 的概览
// （版本、端口/socket、内存、连接数、命中率）与 keyspace；配置、命令控制台
// 和写操作都不在这一层。
import { computed } from 'vue'
import type { RedisStatus } from '../../../../api/redis'
import { UiCard, UiProgress, UiTag, statusColor } from '../../../../components/ui'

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

const memoryLimit = computed(() => props.status.maxmemory || props.status.used_memory || 1)
// Arco's progress takes a 0–1 ratio. Without a limit the bar has no ceiling
// to be a share of, and stays full, exactly as the native element did.
const memoryRatio = computed(() => props.status.used_memory / memoryLimit.value)
const memoryTone = computed(() => {
  if (props.status.maxmemory <= 0) return 'neutral'
  const ratio = props.status.used_memory / props.status.maxmemory
  if (ratio >= 0.9) return 'danger'
  if (ratio >= 0.8) return 'warning'
  return 'success'
})

const keyspace = computed(() => props.status.dbs ?? [])
const totalKeys = computed(() =>
  keyspace.value.length
    ? keyspace.value.reduce((sum, db) => sum + db.keys, 0)
    : props.status.dbsize,
)
const totalExpires = computed(() =>
  keyspace.value.reduce((sum, db) => sum + db.expires, 0),
)
const hitRate = computed(() => {
  const total = props.status.keyspace_hits + props.status.keyspace_misses
  if (!total) return '—'
  return `${((props.status.keyspace_hits / total) * 100).toFixed(1)}%`
})
</script>

<template>
  <!-- The surface is Arco's card; the strip inside it is only the metric
       layout, so there is no second border or background to keep in sync. -->
  <UiCard class="status-card" flush>
    <section class="status-strip" aria-label="Redis 运行状态">
      <div class="identity">
        <UiTag size="small" color="green">Redis 可用</UiTag>
        <strong>Redis</strong>
        <span class="hint">v{{ status.version || '—' }}</span>
      </div>

      <div class="metrics">
        <span class="metric"><strong>{{ status.connected_clients }}</strong><span>客户端</span></span>
        <span class="metric"><strong>{{ totalKeys }}</strong><span>keys</span></span>
        <span class="metric">
          <strong>{{ status.used_memory_human || bytes(status.used_memory) }}</strong>
          <span>已用内存</span>
        </span>
        <span class="metric"><strong>{{ hitRate }}</strong><span>命中率</span></span>
        <span class="metric"><strong>{{ uptime(status.uptime_seconds) }}</strong><span>运行时长</span></span>
      </div>

      <div class="memory">
        <!-- Arco's progress. UiProgress puts the caller's aria-label on the
             element that carries role="progressbar" and reports the ratio as
             a percentage, so the bar keeps its name and says how full it is;
             the byte figures stay next to it. `size="large"` is Arco's 8px
             track, the height the native bar had. -->
        <UiProgress
          class="memory-bar"
          size="large"
          :percent="memoryRatio"
          aria-label="内存使用"
        />
        <UiTag size="small" :color="statusColor(memoryTone)">
          {{ status.maxmemory > 0 ? `上限 ${bytes(status.maxmemory)}` : '内存不限制' }}
        </UiTag>
        <span class="hint">淘汰策略 {{ status.maxmemory_policy || '—' }}</span>
      </div>

      <div class="connection">
        <span class="hint">连接</span>
        <UiTag size="small" :color="statusColor(status.port > 0 ? 'info' : 'neutral')">
          {{ status.port > 0 ? `TCP ${status.port}` : '未监听 TCP' }}
        </UiTag>
        <code class="mono socket" :title="status.socket">{{ status.socket || '—' }}</code>
      </div>

      <div class="keyspace" role="group" aria-label="Redis keyspace">
        <span class="hint">keyspace</span>
        <template v-if="keyspace.length">
          <UiTag
            v-for="db in keyspace"
            :key="db.index"
            size="small"
            color="gray"
          >
            {{ `db${db.index} · ${db.keys} keys · ${db.expires} 过期` }}
          </UiTag>
          <span class="hint">共 {{ totalKeys }} keys / {{ totalExpires }} 过期</span>
        </template>
        <span v-else class="hint">当前没有 key</span>
      </div>

      <div class="meta">
        <UiTag size="small" :color="statusColor(status.aof_enabled ? 'success' : 'neutral')">
          {{ status.aof_enabled ? 'AOF 已启用' : 'AOF 未启用' }}
        </UiTag>
        <span class="hint">RDB 上次保存 {{ when(status.rdb_last_save_time) }}</span>
        <span class="hint">命中 {{ status.keyspace_hits }} / 未命中 {{ status.keyspace_misses }}</span>
      </div>
    </section>
  </UiCard>
</template>

<style scoped>
.status-card {
  flex: 0 0 auto;
}

.status-strip {
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8) var(--sp-16);
  padding: var(--sp-12) var(--sp-16);
}

.identity,
.metrics,
.metric,
.memory,
.connection,
.keyspace,
.meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.identity {
  min-width: var(--size-220);
}

.metrics {
  gap: var(--sp-16);
}

.metric {
  flex-direction: column;
  align-items: flex-start;
  gap: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.metric strong {
  color: var(--color-text-1);
  font-size: var(--fs-section);
  font-variant-numeric: tabular-nums;
}

.memory {
  min-width: var(--size-200);
  flex: 1 1 var(--size-220);
}

/* Layout only: the track, its fill and its height are Arco's. */
.memory-bar {
  flex: 1 1 var(--size-140);
  min-width: var(--size-120);
}

.connection {
  width: 100%;
}

.socket {
  min-width: 0;
  overflow-wrap: anywhere;
  font-size: var(--fs-hint);
}

.keyspace {
  width: 100%;
  gap: var(--sp-4) var(--sp-12);
}

.meta {
  width: 100%;
  gap: var(--sp-4) var(--sp-12);
}

@media (max-width: 720px) {
  .metrics {
    width: 100%;
  }
}
</style>
