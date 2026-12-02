<script setup lang="ts">
import { computed, ref } from 'vue'
import type { HistoryPoint } from '../../../api/monitor'
import type { StatusTone } from '../../../components/ui'

export interface MetricSeries {
  key: keyof HistoryPoint
  label: string
  tone?: StatusTone
  factor?: number
  suffix?: string
}

const props = withDefaults(
  defineProps<{
    points: HistoryPoint[]
    series: MetricSeries[]
    unit?: string
    ariaLabel?: string
  }>(),
  { unit: '', ariaLabel: '指标历史曲线' },
)

const width = 640
const height = 180
const host = ref<HTMLElement | null>(null)
const hover = ref<number | null>(null)

function raw(series: MetricSeries, point: HistoryPoint): number {
  const value = Number(point[series.key])
  return Number.isFinite(value) ? value * (series.factor ?? 1) : 0
}

const bounds = computed(() => {
  const values = props.points.flatMap((point) => props.series.map((item) => raw(item, point)))
  if (!values.length) return { min: 0, max: 1 }
  const percent = props.series.length > 0 && props.series.every((item) => item.suffix?.trim() === '%')
  if (percent) return { min: 0, max: 100 }
  const max = Math.max(...values)
  const padding = Math.max(1, max * 0.08)
  return { min: 0, max: max + padding }
})

function formatTick(value: number): string {
  const abs = Math.abs(value)
  const digits = abs >= 100 ? 0 : abs >= 10 ? 1 : 2
  return value.toFixed(digits)
}

const ticks = computed(() => {
  const { min, max } = bounds.value
  return Array.from({ length: 5 }, (_, index) => formatTick(max - ((max - min) * index) / 4))
})

function coords(series: MetricSeries): string {
  const { min, max } = bounds.value
  const span = max - min || 1
  if (props.points.length === 1) {
    const y = height - ((raw(series, props.points[0]) - min) / span) * height
    return `0,${y.toFixed(1)} ${width},${y.toFixed(1)}`
  }
  return props.points
    .map((point, index) => {
      const x = (index / (props.points.length - 1)) * width
      const y = height - ((raw(series, point) - min) / span) * height
      return `${x.toFixed(1)},${y.toFixed(1)}`
    })
    .join(' ')
}

function formatTime(ts: number): string {
  return new Date(ts * 1000).toLocaleString('zh-CN', { hour12: false })
}

function formatAxisTime(ts: number): string {
  return new Date(ts * 1000).toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

function formatValue(series: MetricSeries, point: HistoryPoint): string {
  const value = raw(series, point)
  const digits = Math.abs(value) >= 100 ? 0 : 1
  return `${value.toFixed(digits)}${series.suffix ?? props.unit}`
}

const firstLabel = computed(() =>
  props.points.length ? formatAxisTime(props.points[0].ts) : '—',
)
const middleLabel = computed(() => {
  if (props.points.length < 3) return ''
  return formatAxisTime(props.points[Math.floor((props.points.length - 1) / 2)].ts)
})
const lastLabel = computed(() =>
  props.points.length ? formatAxisTime(props.points[props.points.length - 1].ts) : '—',
)
const hoverPoint = computed(() =>
  hover.value === null ? null : props.points[hover.value] ?? null,
)
const hoverPercent = computed(() => {
  if (hover.value === null) return 0
  if (props.points.length <= 1) return 50
  return (hover.value / (props.points.length - 1)) * 100
})

function onMove(event: PointerEvent) {
  if (!host.value || props.points.length === 0) return
  const box = host.value.getBoundingClientRect()
  const ratio = Math.min(1, Math.max(0, (event.clientX - box.left) / box.width))
  hover.value = Math.round(ratio * Math.max(0, props.points.length - 1))
}

function tone(series: MetricSeries): StatusTone {
  return series.tone ?? 'info'
}
</script>

<template>
  <div class="metric-chart">
    <div class="plot-row">
      <div class="y-axis" aria-hidden="true">
        <span v-for="(tick, index) in ticks" :key="index">{{ tick }}</span>
      </div>
      <div ref="host" class="plot-wrap" @pointermove="onMove" @pointerleave="hover = null">
        <svg
          class="plot"
          :viewBox="`0 0 ${width} ${height}`"
          preserveAspectRatio="none"
          role="img"
          :aria-label="ariaLabel"
        >
          <line
            v-for="tick in [0.25, 0.5, 0.75]"
            :key="tick"
            class="grid"
            x1="0"
            :y1="height * tick"
            x2="640"
            :y2="height * tick"
          />
          <polyline
            v-for="item in series"
            :key="item.key"
            class="line"
            :class="`is-${tone(item)}`"
            :points="coords(item)"
          />
          <template v-if="points.length === 1">
            <circle
              v-for="item in series"
              :key="`dot-${item.key}`"
              :cx="width / 2"
              :cy="height / 2"
              r="3"
              :class="`dot is-${tone(item)}`"
            />
          </template>
          <line
            v-if="hover !== null && points.length > 1"
            class="cursor"
            :x1="hoverPercent * 6.4"
            y1="0"
            :x2="hoverPercent * 6.4"
            :y2="height"
          />
        </svg>
        <div v-if="hoverPoint" class="tooltip" :style="{ left: `${hoverPercent}%` }">
          <div class="tooltip-time">{{ formatTime(hoverPoint.ts) }}</div>
          <div v-for="item in series" :key="item.key" class="tooltip-row">
            <span class="tooltip-dot" :class="`is-${tone(item)}`" />
            <span>{{ item.label }}</span>
            <strong>{{ formatValue(item, hoverPoint) }}</strong>
          </div>
        </div>
      </div>
    </div>
    <div class="axis">
      <span>{{ firstLabel }}</span>
      <span v-if="middleLabel" class="axis-middle">{{ middleLabel }}</span>
      <span>{{ lastLabel }}</span>
    </div>
  </div>
</template>

<style scoped>
.metric-chart {
  display: flex;
  min-width: 0;
  min-height: var(--size-140);
  flex: 1;
  flex-direction: column;
  gap: var(--sp-4);
}

.plot-row {
  display: flex;
  flex: 1;
  gap: var(--sp-4);
  min-width: 0;
  min-height: 0;
}

.y-axis {
  display: flex;
  width: 38px;
  flex: 0 0 38px;
  flex-direction: column;
  justify-content: space-between;
  color: var(--color-text-3);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  line-height: 1;
  text-align: right;
}

.plot-wrap {
  position: relative;
  min-width: 0;
  min-height: 0;
  flex: 1;
}

.plot {
  display: block;
  width: 100%;
  height: 100%;
  min-height: var(--size-120);
  overflow: visible;
}

.grid {
  stroke: var(--color-border-1);
  stroke-width: 1;
  vector-effect: non-scaling-stroke;
}

.line,
.dot {
  fill: none;
  stroke: rgb(var(--primary-6));
  stroke-width: 2;
  vector-effect: non-scaling-stroke;
  stroke-linejoin: round;
  stroke-linecap: round;
}

.line.is-success,
.dot.is-success {
  stroke: rgb(var(--success-6));
}

.line.is-warning,
.dot.is-warning {
  stroke: rgb(var(--warning-6));
}

.line.is-danger,
.dot.is-danger {
  stroke: rgb(var(--danger-6));
}

.line.is-neutral,
.dot.is-neutral {
  stroke: var(--color-text-3);
}

.dot {
  fill: var(--color-bg-2);
}

.cursor {
  stroke: var(--color-text-3);
  stroke-width: 1;
  vector-effect: non-scaling-stroke;
  stroke-dasharray: 4 4;
}

.tooltip {
  position: absolute;
  top: var(--sp-8);
  z-index: var(--z-local);
  display: flex;
  width: max-content;
  max-width: var(--size-240);
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-popup);
  box-shadow: var(--shadow-tooltip);
  font-size: var(--fs-hint);
  pointer-events: none;
  transform: translateX(-50%);
}

.tooltip-time {
  color: var(--color-text-3);
}

.tooltip-row {
  display: grid;
  grid-template-columns: auto 1fr auto;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.tooltip-row strong {
  font-family: var(--font-mono);
  font-weight: 500;
}

.tooltip-dot {
  width: 6px;
  height: 6px;
  border-radius: var(--border-radius-round);
  background: rgb(var(--primary-6));
}

.tooltip-dot.is-success {
  background: rgb(var(--success-6));
}

.tooltip-dot.is-warning {
  background: rgb(var(--warning-6));
}

.tooltip-dot.is-danger {
  background: rgb(var(--danger-6));
}

.tooltip-dot.is-neutral {
  background: var(--color-text-3);
}

.axis {
  display: flex;
  justify-content: space-between;
  gap: var(--sp-8);
  padding-left: calc(var(--sp-32) + var(--sp-8));
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.axis-middle {
  flex: 1;
  text-align: center;
}

@media (max-width: 720px) {
  .plot {
    height: var(--size-160);
  }

  .y-axis {
    width: var(--sp-32);
    flex-basis: var(--sp-32);
  }

  .axis-middle {
    display: none;
  }

  .tooltip {
    display: none;
  }
}
</style>
