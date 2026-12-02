<script setup lang="ts">
import { computed } from 'vue'
import type { RedisStatus } from '../../../api/redis'
import { StatusTag } from '../../../components/ui'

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
const memoryTone = computed(() => {
  if (props.status.maxmemory <= 0) return 'neutral'
  const ratio = props.status.used_memory / props.status.maxmemory
  if (ratio >= 0.9) return 'danger'
  if (ratio >= 0.8) return 'warning'
  return 'success'
})
</script>

<template>
  <section class="status-strip" aria-label="Redis 运行状态">
    <div class="identity">
      <StatusTag tone="success" text="Redis 可用" dot />
      <strong>Redis</strong>
      <span class="hint">v{{ status.version || '—' }}</span>
    </div>

    <div class="metrics">
      <span class="metric"><strong>{{ status.connected_clients }}</strong><span>客户端</span></span>
      <span class="metric"><strong>{{ status.dbsize }}</strong><span>keys</span></span>
      <span class="metric">
        <strong>{{ status.used_memory_human || bytes(status.used_memory) }}</strong>
        <span>已用内存</span>
      </span>
      <span class="metric"><strong>{{ uptime(status.uptime_seconds) }}</strong><span>运行时长</span></span>
    </div>

    <div class="memory">
      <progress class="memory-bar" :value="status.used_memory" :max="memoryLimit" />
      <StatusTag
        :tone="memoryTone"
        :text="status.maxmemory > 0 ? `上限 ${bytes(status.maxmemory)}` : '内存不限制'"
      />
    </div>

    <div class="meta">
      <StatusTag
        :tone="status.aof_enabled ? 'success' : 'neutral'"
        :text="status.aof_enabled ? 'AOF 已启用' : 'AOF 未启用'"
      />
      <span class="hint">RDB 上次保存 {{ when(status.rdb_last_save_time) }}</span>
      <span class="hint">命中 {{ status.keyspace_hits }} / 未命中 {{ status.keyspace_misses }}</span>
      <details class="more">
        <summary>更多状态</summary>
        <div class="more-grid">
          <span>淘汰策略 <code>{{ status.maxmemory_policy || '—' }}</code></span>
          <span>慢日志 <code>{{ status.slowlog_len }} 条</code></span>
          <span>save <code>{{ status.config.save || '未配置' }}</code></span>
          <span>appendonly <code>{{ status.config.appendonly || '—' }}</code></span>
        </div>
      </details>
    </div>
  </section>
</template>

<style scoped>
.status-strip {
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8) var(--sp-16);
  padding: var(--sp-12) var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
}

.identity,
.metrics,
.metric,
.memory,
.meta,
.more-grid {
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

.memory-bar {
  width: 100%;
  min-width: var(--size-120);
  height: var(--sp-8);
  flex: 1 1 var(--size-140);
  overflow: hidden;
  border: 0;
  border-radius: var(--border-radius-round);
  background: var(--color-fill-2);
  accent-color: rgb(var(--primary-6));
}

.meta {
  width: 100%;
  gap: var(--sp-4) var(--sp-12);
}

.more summary {
  color: rgb(var(--primary-6));
  font-size: var(--fs-hint);
  cursor: pointer;
  list-style: none;
}

.more summary::-webkit-details-marker {
  display: none;
}

.more-grid {
  width: 100%;
  gap: var(--sp-4) var(--sp-16);
  margin-top: var(--sp-4);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.more-grid code {
  font-family: var(--font-mono);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .metrics {
    width: 100%;
  }
}
</style>
