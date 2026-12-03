<script setup lang="ts">
import { computed } from 'vue'
import type { Snapshot } from '../../api'
import { StatusTag, UiCard, UiIcon, type StatusTone } from '../../components/ui'
import { kb, num, pct } from './format'

const props = defineProps<{ snapshot?: Snapshot }>()

type Pressure = 'success' | 'warning' | 'danger'

function pressure(value?: number): Pressure {
  if (typeof value !== 'number') return 'success'
  if (value >= 90) return 'danger'
  if (value >= 80) return 'warning'
  return 'success'
}

function toneOf(value?: number): StatusTone {
  return pressure(value)
}

const cards = computed(() => {
  const snapshot = props.snapshot
  if (!snapshot) return []
  const cores = snapshot.cpu.cores > 0 ? snapshot.cpu.cores : 1
  const loadRatio = Math.min(100, (snapshot.load.one / cores) * 100)
  const cpu = snapshot.cpu.warming_up ? undefined : snapshot.cpu.usage_pct
  const mem = snapshot.mem.used_pct
  const disk = snapshot.disk?.used_pct
  return [
    {
      key: 'load',
      icon: 'speedometer',
      label: '系统负载',
      value: num(snapshot.load.one),
      unit: `/ ${cores} 核`,
      hint: `1m ${num(snapshot.load.one)} · 5m ${num(snapshot.load.five)} · 15m ${num(snapshot.load.fifteen)}`,
      percent: loadRatio,
      tone: toneOf(loadRatio),
      state: pressure(loadRatio) === 'danger' ? '偏高' : pressure(loadRatio) === 'warning' ? '关注' : '正常',
    },
    {
      key: 'cpu',
      icon: 'cpu',
      label: 'CPU 使用率',
      value: cpu === undefined ? '—' : pct(cpu),
      unit: cpu === undefined ? '预热中' : snapshot.cpu.model,
      hint: `${snapshot.cpu.cores} 核${snapshot.cpu.mhz ? ` · ${Math.round(snapshot.cpu.mhz)} MHz` : ''}`,
      percent: cpu ?? 0,
      tone: toneOf(cpu),
      state: cpu === undefined ? '等待采样' : pressure(cpu) === 'danger' ? '偏高' : pressure(cpu) === 'warning' ? '关注' : '正常',
    },
    {
      key: 'mem',
      icon: 'database',
      label: '内存使用',
      value: pct(mem),
      unit: `${kb(snapshot.mem.used_kb)} / ${kb(snapshot.mem.total_kb)}`,
      hint: `可用 ${kb(snapshot.mem.available_kb)}`,
      percent: mem,
      tone: toneOf(mem),
      state: pressure(mem) === 'danger' ? '偏高' : pressure(mem) === 'warning' ? '关注' : '正常',
    },
    {
      key: 'disk',
      icon: 'box',
      label: '磁盘使用',
      value: disk === undefined ? '—' : pct(disk),
      unit: snapshot.disk ? `${kb(snapshot.disk.used_kb)} / ${kb(snapshot.disk.total_kb)}` : '未上报',
      hint: snapshot.disk ? '根文件系统' : '根盘容量不可用',
      percent: disk ?? 0,
      tone: toneOf(disk),
      state: disk === undefined ? '未知' : pressure(disk) === 'danger' ? '偏高' : pressure(disk) === 'warning' ? '关注' : '正常',
    },
  ]
})

function dash(percent: number): string {
  const circumference = 188.5
  const safe = Math.min(100, Math.max(0, percent))
  // stroke-dasharray starts with the painted dash, not a gap. The previous
  // value painted (100 - percent) first, so a 1% ring looked almost full.
  const painted = (safe / 100) * circumference
  return `${painted} ${circumference}`
}
</script>

<template>
  <div v-if="cards.length" class="kpi-grid">
    <UiCard v-for="card in cards" :key="card.key" class="kpi-card" :bordered="false">
      <div class="kpi-head">
        <span class="stat-label">
          <UiIcon :name="card.icon" :size="16" />
          {{ card.label }}
        </span>
        <StatusTag :tone="card.tone" :text="card.state" dot />
      </div>
      <div class="kpi-body">
        <div class="kpi-ring" :class="`is-${card.tone}`" aria-hidden="true">
          <svg viewBox="0 0 72 72">
            <circle class="ring-track" cx="36" cy="36" r="30" />
            <circle
              class="ring-value"
              cx="36"
              cy="36"
              r="30"
              :stroke-dasharray="dash(card.percent)"
            />
          </svg>
          <span>{{ Math.round(card.percent) }}%</span>
        </div>
        <div class="kpi-value-wrap">
          <div class="kpi-value">{{ card.value }}</div>
          <div class="kpi-unit">{{ card.unit }}</div>
        </div>
      </div>
      <p class="hint">{{ card.hint }}</p>
    </UiCard>
  </div>
</template>

<style scoped>
.kpi-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: var(--sp-16);
}

.kpi-card {
  min-width: 0;
}

.kpi-head,
.kpi-body {
  display: flex;
  align-items: center;
  gap: var(--sp-12);
}

.kpi-head {
  flex-wrap: wrap;
  justify-content: space-between;
}

.kpi-body {
  margin-top: var(--sp-12);
}

.kpi-ring {
  position: relative;
  display: grid;
  width: var(--size-64);
  height: var(--size-64);
  flex: 0 0 64px;
  place-items: center;
  color: rgb(var(--success-6));
}

.kpi-ring.is-warning {
  color: rgb(var(--warning-6));
}

.kpi-ring.is-danger {
  color: rgb(var(--danger-6));
}

.kpi-ring svg {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  transform: rotate(-90deg);
}

.ring-track,
.ring-value {
  fill: none;
  stroke-width: 6;
}

.ring-track {
  stroke: var(--color-fill-2);
}

.ring-value {
  stroke: currentColor;
  stroke-linecap: round;
}

.kpi-ring span {
  color: var(--color-text-1);
  font-size: var(--fs-hint);
  font-weight: 600;
}

.kpi-value-wrap {
  min-width: 0;
}

.kpi-value {
  font-size: var(--fs-metric);
  font-variant-numeric: tabular-nums;
  font-weight: 600;
  line-height: 1.1;
}

.kpi-unit {
  margin-top: var(--sp-4);
  overflow: hidden;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.hint {
  margin: var(--sp-8) 0 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (max-width: 1200px) {
  .kpi-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 720px) {
  .kpi-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
