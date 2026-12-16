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
    sparseHint?: string
  }>(),
  { unit: '', ariaLabel: '指标历史曲线', sparseHint: '' },
)

const width = 640
const height = 180
const host = ref<HTMLElement | null>(null)
const hover = ref<number | null>(null)
// Touch has no hover: a tap pins the reading, a second tap on the same point
// releases it. Mouse keeps the hover behaviour.
const pinned = ref(false)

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

const shortSpan = computed(
  () =>
    props.points.length > 1 &&
    props.points[props.points.length - 1].ts - props.points[0].ts < 120,
)

function formatTime(ts: number): string {
  return new Date(ts * 1000).toLocaleString('zh-CN', {
    hour12: false,
    second: shortSpan.value ? '2-digit' : undefined,
  })
}

function formatAxisTime(ts: number): string {
  return new Date(ts * 1000).toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: shortSpan.value ? '2-digit' : undefined,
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

function pick(event: PointerEvent): number | null {
  if (!host.value || props.points.length === 0) return null
  const box = host.value.getBoundingClientRect()
  const ratio = Math.min(1, Math.max(0, (event.clientX - box.left) / box.width))
  return Math.round(ratio * Math.max(0, props.points.length - 1))
}

function onMove(event: PointerEvent) {
  if (pinned.value) return
  const index = pick(event)
  if (index !== null) hover.value = index
}

function onPointerDown(event: PointerEvent) {
  if (event.pointerType === 'mouse') return
  const index = pick(event)
  if (index === null) return
  if (pinned.value && index === hover.value) {
    pinned.value = false
    hover.value = null
    return
  }
  hover.value = index
  pinned.value = true
}

function onPointerLeave() {
  if (!pinned.value) hover.value = null
}

const tooltipLeft = computed(() => Math.min(88, Math.max(12, hoverPercent.value)))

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
      <div
        ref="host"
        class="plot-wrap"
        @pointermove="onMove"
        @pointerdown="onPointerDown"
        @pointerleave="onPointerLeave"
      >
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
        <!-- One point cannot draw a line, and the axis collapses to a single
             time; say so instead of leaving an empty plot. -->
        <p v-if="sparseHint && points.length < 2" class="sparse-hint">{{ sparseHint }}</p>
        <div v-if="hoverPoint" class="tooltip" :style="{ left: `${tooltipLeft}%` }">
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

.sparse-hint {
  position: absolute;
  inset: 0;
  display: grid;
  margin: 0;
  place-items: center;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  pointer-events: none;
  text-align: center;
}

.plot-wrap {
  position: relative;
  min-width: 0;
  min-height: 0;
  flex: 1;
  /* A horizontal drag reads the chart; a vertical drag still scrolls the page. */
  touch-action: pan-y;
}

.plot {
  display: block;
  width: 100%;
  height: 100%;
  animation: chart-fade 0.25s ease-out both;
  min-height: var(--size-120);
  overflow: visible;
}

@keyframes chart-fade {
  from {
    opacity: 0;
  }
  to {
    opacity: 1;
  }
}

@media (prefers-reduced-motion: reduce) {
  .plot {
    animation: none;
  }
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

</style>

<style scoped src="./MetricChart.css"></style>
