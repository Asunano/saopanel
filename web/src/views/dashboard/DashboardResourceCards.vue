<script setup lang="ts">
import { computed } from 'vue'
import type { AgentInventory, AgentInventoryHost, Snapshot } from '../../api'
import { UiCard, UiIcon, UiTag, statusColor, type StatusTone } from '../../components/ui'
import { kb, num, pct } from './format'

const props = defineProps<{
  snapshot?: Snapshot
  inventory?: AgentInventory
  // Last valid CPU for the same node, kept across refreshes so a warming-up
  // snapshot cannot turn an already visible number back into "—".
  fallbackCpu?: { usage_pct: number; estimated?: boolean }
}>()

type Pressure = 'success' | 'warning' | 'danger'

interface ResourceCard {
  key: string
  icon: string
  label: string
  value: string
  unit: string
  hint: string
  percent: number
  tone: StatusTone
  state: string
}

function pressure(value?: number): Pressure {
  if (typeof value !== 'number') return 'success'
  if (value >= 90) return 'danger'
  if (value >= 80) return 'warning'
  return 'success'
}

function toneOf(value?: number): StatusTone {
  return pressure(value)
}

function stateOf(value?: number): string {
  if (typeof value !== 'number') return '未知'
  const level = pressure(value)
  return level === 'danger' ? '偏高' : level === 'warning' ? '关注' : '正常'
}

function coresOf(cores: number): number {
  return cores > 0 ? cores : 1
}

// cpuUsage returns undefined only when there is genuinely no value: the
// warming_up flag means "never measured", not 0%. An estimated value is a real
// previous measurement and stays visible.
function cpuUsage(cpu: { usage_pct: number; warming_up?: boolean }): number | undefined {
  if (cpu.warming_up || typeof cpu.usage_pct !== 'number') return undefined
  return cpu.usage_pct
}

function estimatedHint(cpu: { estimated?: boolean }): string {
  return cpu.estimated ? ' · 最近有效取样' : ''
}

function loadCard(one: number, five: number, fifteen: number, cores: number): ResourceCard {
  const ratio = Math.min(100, (one / cores) * 100)
  return {
    key: 'load',
    icon: 'speedometer',
    label: '系统负载',
    value: num(one),
    unit: `/ ${cores} 核`,
    hint: `1m ${num(one)} · 5m ${num(five)} · 15m ${num(fifteen)}`,
    percent: ratio,
    tone: toneOf(ratio),
    state: stateOf(ratio),
  }
}

function diskCard(disk?: { total_kb: number; used_kb: number; used_pct: number }): ResourceCard {
  const used = disk?.used_pct
  return {
    key: 'disk',
    icon: 'box',
    label: '磁盘使用',
    value: used === undefined ? '—' : pct(used),
    unit: disk ? `${kb(disk.used_kb)} / ${kb(disk.total_kb)}` : '未上报',
    hint: disk ? '根文件系统' : '根盘容量不可用',
    percent: used ?? 0,
    tone: toneOf(used),
    state: stateOf(used),
  }
}

// snapshotCards is the pushed-snapshot view: it carries available_kb, mhz and
// the warming-up flag, so the hints may name them.
function snapshotCards(snapshot: Snapshot): ResourceCard[] {
  const cores = coresOf(snapshot.cpu.cores)
  const cpu = cpuUsage(snapshot.cpu)
  const mem = snapshot.mem.used_pct
  return [
    loadCard(snapshot.load.one, snapshot.load.five, snapshot.load.fifteen, cores),
    {
      key: 'cpu',
      icon: 'cpu',
      label: 'CPU 使用率',
      value: cpu === undefined ? '—' : pct(cpu),
      unit: cpu === undefined ? '预热中' : snapshot.cpu.model,
      hint: `${snapshot.cpu.cores} 核${snapshot.cpu.mhz ? ` · ${Math.round(snapshot.cpu.mhz)} MHz` : ''}${estimatedHint(snapshot.cpu)}`,
      percent: cpu ?? 0,
      tone: toneOf(cpu),
      state: cpu === undefined ? '等待采样' : stateOf(cpu),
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
      state: stateOf(mem),
    },
    diskCard(snapshot.disk),
  ]
}

// inventoryCards is the agent's host summary. It has no available_kb, mhz,
// procs or per-device IO, so the hints must not invent them.
function inventoryCards(host: AgentInventoryHost): ResourceCard[] {
  const cores = coresOf(host.cpu.cores)
  const usage = cpuUsage(host.cpu)
  const mem = host.mem.used_pct
  return [
    loadCard(host.load.one, host.load.five, host.load.fifteen, cores),
    {
      key: 'cpu',
      icon: 'cpu',
      label: 'CPU 使用率',
      value: usage === undefined ? '—' : pct(usage),
      unit: usage === undefined ? '预热中' : host.cpu.model || '处理器',
      hint: `${cores} 核${estimatedHint(host.cpu)}`,
      percent: usage ?? 0,
      tone: toneOf(usage),
      state: usage === undefined ? '等待采样' : stateOf(usage),
    },
    {
      key: 'mem',
      icon: 'database',
      label: '内存使用',
      value: pct(mem),
      unit: `${kb(host.mem.used_kb)} / ${kb(host.mem.total_kb)}`,
      hint: '物理内存',
      percent: mem,
      tone: toneOf(mem),
      state: stateOf(mem),
    },
    diskCard(host.disk),
  ]
}

// withFallbackCPU replaces only a genuinely missing CPU value. It is applied
// after the inventory/snapshot choice so the inventory CPU still wins whenever
// the agent has one, while a warming-up refresh never blanks a known number.
function withFallbackCPU(cards: ResourceCard[]): ResourceCard[] {
  const fallback = props.fallbackCpu
  if (!fallback || typeof fallback.usage_pct !== 'number') return cards
  return cards.map((card) => {
    if (card.key !== 'cpu' || card.value !== '—') return card
    const unit =
      card.unit === '预热中' ? props.inventory?.host?.cpu.model || props.snapshot?.cpu.model || '处理器' : card.unit
    return {
      ...card,
      value: pct(fallback.usage_pct),
      unit,
      hint: card.hint.includes('最近有效取样') ? card.hint : `${card.hint} · 最近有效取样`,
      percent: fallback.usage_pct,
      tone: toneOf(fallback.usage_pct),
      state: stateOf(fallback.usage_pct),
    }
  })
}

const cards = computed<ResourceCard[]>(() => {
  const host = props.inventory?.host
  // A host summary from an older agent may miss a section; fall back to the
  // pushed snapshot instead of rendering numbers that are not there.
  const inventoryReady = host?.cpu && host.mem && host.load && host.disk
  const base = inventoryReady ? inventoryCards(host) : props.snapshot ? snapshotCards(props.snapshot) : []
  return withFallbackCPU(base)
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
    <UiCard v-for="card in cards" :key="card.key" class="kpi-card">
      <div class="kpi-head">
        <span class="stat-label">
          <UiIcon :name="card.icon" :size="16" />
          {{ card.label }}
        </span>
        <UiTag size="small" :color="statusColor(card.tone)">{{ card.state }}</UiTag>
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
  /* Two per row: four full-width cards cost ~600px of a phone screen for four
     numbers. The ring and the value shrink to keep the pair readable. */
  .kpi-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--sp-8);
  }

  .kpi-body {
    gap: var(--sp-8);
  }

  /* A 64px ring plus a 24px number leaves ~66px for the value, which puts the
     percent sign on the card border and a three-digit value outside it. Ring
     48px and a 20px number leave ~82px, enough for "100.0%". */
  .kpi-ring {
    width: var(--size-48);
    height: var(--size-48);
    flex: 0 0 var(--size-48);
  }

  .kpi-value {
    font-size: var(--fs-page);
  }
}
</style>
