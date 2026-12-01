<script setup lang="ts">
import { computed } from 'vue'
import type { HistoryPoint } from '../../../api/monitor'

type MetricKey = 'cpu' | 'mem_pct' | 'disk_pct' | 'load1'

const props = defineProps<{
  points: HistoryPoint[]
  metric: MetricKey
  title: string
  unit: string
  tone: 'blue' | 'green' | 'orange' | 'violet'
}>()

const values = computed(() => props.points.map((point) => Number(point[props.metric]) || 0))
const range = computed(() => {
  if (values.value.length === 0) return { min: 0, max: 1 }
  const min = Math.min(...values.value)
  const max = Math.max(...values.value)
  const span = max - min
  return { min, max: span < 0.01 ? min + 1 : max }
})
const latest = computed(() =>
  values.value.length ? values.value[values.value.length - 1] : undefined,
)
const coords = computed(() => {
  const list = values.value
  const { min, max } = range.value
  const width = 640
  const height = 160
  if (list.length === 1) {
    const y = height - ((list[0] - min) / (max - min)) * height
    return `0,${y.toFixed(1)} ${width},${y.toFixed(1)}`
  }
  if (list.length < 2) return ''
  return list
    .map((value, index) => {
      const x = (index / (list.length - 1)) * width
      const y = height - ((value - min) / (max - min)) * height
      return `${x.toFixed(1)},${y.toFixed(1)}`
    })
    .join(' ')
})

function fmt(value?: number): string {
  return value === undefined ? '—' : value.toFixed(1)
}
</script>

<template>
  <article class="chart" :class="`tone-${tone}`">
    <header class="chart-head">
      <div>
        <div class="chart-title">{{ title }}</div>
        <div class="chart-value">{{ fmt(latest) }}<span>{{ unit }}</span></div>
      </div>
      <div class="chart-range">低 {{ fmt(range.min) }} · 高 {{ fmt(range.max) }}</div>
    </header>
    <svg
      class="plot"
      viewBox="0 0 640 160"
      preserveAspectRatio="none"
      role="img"
      :aria-label="`${title}历史曲线`"
    >
      <line class="grid" x1="0" y1="40" x2="640" y2="40" />
      <line class="grid" x1="0" y1="80" x2="640" y2="80" />
      <line class="grid" x1="0" y1="120" x2="640" y2="120" />
      <polyline v-if="coords" class="line" :points="coords" />
    </svg>
  </article>
</template>

<style scoped>
.chart {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  min-width: 0;
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--sp-8);
  background: var(--color-bg-2);
}

.chart-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-12);
}

.chart-title,
.chart-range {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.chart-value {
  margin-top: var(--sp-4);
  color: var(--color-text-1);
  font-size: var(--fs-page);
  font-weight: 600;
}

.chart-value span {
  margin-left: var(--sp-4);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  font-weight: 400;
}

.plot {
  width: 100%;
  height: 160px;
  overflow: visible;
}

.grid {
  stroke: var(--color-border-1);
  stroke-width: 1;
  vector-effect: non-scaling-stroke;
}

.line {
  fill: none;
  stroke: rgb(var(--primary-6));
  stroke-width: 2;
  vector-effect: non-scaling-stroke;
  stroke-linejoin: round;
  stroke-linecap: round;
}

.tone-green .line {
  stroke: rgb(var(--success-6));
}

.tone-orange .line {
  stroke: rgb(var(--warning-6));
}

.tone-violet .line {
  stroke: rgb(var(--purple-6));
}
</style>
