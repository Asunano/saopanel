<script setup lang="ts">
import { computed } from 'vue'
import type { Snapshot } from '../../api'
import { UiCard, UiIcon, UiProgress, UiTag } from '../../components/ui'
import { kb, num, pct } from './format'

const props = withDefaults(defineProps<{ snapshot?: Snapshot; loading?: boolean }>(), {
  loading: false,
})

function pressure(value?: number): 'normal' | 'warning' | 'danger' {
  if (typeof value !== 'number') return 'normal'
  if (value >= 90) return 'danger'
  if (value >= 80) return 'warning'
  return 'normal'
}

const cards = computed(() => {
  const snapshot = props.snapshot
  const cores = snapshot?.cpu.cores && snapshot.cpu.cores > 0 ? snapshot.cpu.cores : 1
  const load = snapshot ? Math.min(100, (snapshot.load.one / cores) * 100) : 0
  const mem = snapshot?.mem.used_pct ?? 0
  const disk = snapshot?.disk?.used_pct ?? 0
  return [
    {
      key: 'load',
      icon: 'speedometer',
      label: '系统负载',
      value: snapshot ? num(snapshot.load.one) : '—',
      unit: snapshot ? `/ ${cores} 核` : '',
      hint: snapshot
        ? `5 分钟 ${num(snapshot.load.five)} · 15 分钟 ${num(snapshot.load.fifteen)}`
        : '等待节点上报',
      bar: load,
      tone: pressure(load),
    },
    {
      key: 'mem',
      icon: 'cpu',
      label: '内存使用',
      value: snapshot ? pct(snapshot.mem.used_pct) : '—',
      unit: '',
      hint: snapshot ? `${kb(snapshot.mem.used_kb)} / ${kb(snapshot.mem.total_kb)}` : '等待节点上报',
      bar: mem,
      tone: pressure(mem),
    },
    {
      key: 'disk',
      icon: 'database',
      label: '磁盘使用',
      value: snapshot ? pct(snapshot.disk?.used_pct) : '—',
      unit: '',
      hint: snapshot ? `${kb(snapshot.disk?.used_kb)} / ${kb(snapshot.disk?.total_kb)}` : '等待节点上报',
      bar: disk,
      tone: pressure(disk),
    },
    {
      key: 'services',
      icon: 'box',
      label: '已启用服务',
      value: snapshot ? String(snapshot.services.enabled) : '—',
      unit: snapshot ? '个单元' : '',
      hint: snapshot
        ? snapshot.services.systemd
          ? 'systemd 已连接，可在系统页管理'
          : '未检测到 systemd'
        : '等待节点上报',
      bar: 0,
      tone: snapshot && !snapshot.services.systemd ? 'warning' : 'normal',
    },
  ] as const
})

function toneLabel(tone: 'normal' | 'warning' | 'danger'): string {
  if (tone === 'danger') return '偏高'
  if (tone === 'warning') return '关注'
  return '正常'
}

function toneColor(tone: 'normal' | 'warning' | 'danger'): string {
  if (tone === 'danger') return 'red'
  if (tone === 'warning') return 'orange'
  return 'gray'
}
</script>

<template>
  <div class="stat-grid resource-grid">
    <UiCard v-for="card in cards" :key="card.key" class="resource-card" :bordered="false">
      <div class="resource-head">
        <span class="stat-label">
          <UiIcon :name="card.icon" :size="16" />
          {{ card.label }}
        </span>
        <UiTag v-if="!loading && card.value !== '—'" :color="toneColor(card.tone)" size="small">
          {{ toneLabel(card.tone) }}
        </UiTag>
      </div>
      <div class="resource-value">
        <span class="stat-value">{{ card.value }}</span>
        <span v-if="card.unit" class="resource-unit">{{ card.unit }}</span>
      </div>
      <p class="hint">{{ card.hint }}</p>
      <UiProgress
        v-if="card.bar > 0"
        :percent="Math.min(100, card.bar) / 100"
        :show-text="false"
        size="small"
      />
    </UiCard>
  </div>
</template>

<style scoped>
.resource-card {
  min-width: 0;
}

.resource-head,
.resource-value {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.resource-value {
  justify-content: flex-start;
  margin-top: var(--sp-4);
}

.resource-unit {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.hint {
  min-height: var(--sp-16);
  margin: var(--sp-4) 0 var(--sp-12);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
