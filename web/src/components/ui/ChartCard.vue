<script setup lang="ts">
// Chart shell, not a chart engine. It owns the title, one shared time range,
// refresh, legend, empty/failed states and a uniform plotting area; pages keep
// their existing SVG/Canvas content in the default slot.
//
// The surface is Arco's card, reached through UiCard (flush + fill): bg-2, the
// library's own border and radius, no shadow of ours. This file contributes
// only the shell's padding and the column that lets the canvas own the rest.
import { computed } from 'vue'
import EmptyState from './EmptyState.vue'
import UiCard from './UiCard.vue'
import UiIcon from './UiIcon.vue'
import UiSkeleton from './UiSkeleton.vue'
import UiSkeletonShape from './UiSkeletonShape.vue'
import type { StatusTone } from './tone'

export interface ChartRange {
  key: string
  label: string
}

export interface ChartLegend {
  key?: string
  label: string
  tone?: StatusTone
}

const props = withDefaults(
  defineProps<{
    title: string
    description?: string
    ranges?: ChartRange[]
    range?: string
    legend?: ChartLegend[]
    loading?: boolean
    empty?: boolean
    error?: string
    emptyTitle?: string
    emptyReason?: string
    emptyNext?: string
    refreshable?: boolean
    // fill lets a parent grid row own the plotting height instead of the
    // canvas keeping its --size-200 floor; MonitorHistoryTab used to lower that
    // floor by piercing into the canvas from the page.
    fill?: boolean
  }>(),
  {
    description: '',
    ranges: () => [],
    range: '',
    legend: () => [],
    loading: false,
    empty: false,
    error: '',
    emptyTitle: '',
    emptyReason: '',
    emptyNext: '',
    refreshable: true,
    fill: false,
  },
)

const emit = defineEmits<{
  (e: 'update:range', key: string): void
  (e: 'refresh'): void
}>()

const failed = computed(() => !!props.error)
</script>

<template>
  <UiCard class="ui-chart-card" flush fill>
    <header class="ui-chart-head">
      <div class="ui-chart-heading">
        <h3 class="ui-chart-title">{{ title }}</h3>
        <p v-if="description" class="ui-chart-desc">{{ description }}</p>
      </div>
      <div class="ui-chart-tools">
        <div v-if="ranges.length" class="ui-chart-ranges" role="group" aria-label="时间范围">
          <button
            v-for="item in ranges"
            :key="item.key"
            type="button"
            class="ui-chart-range"
            :class="{ 'is-active': item.key === range }"
            :aria-pressed="item.key === range"
            @click="emit('update:range', item.key)"
          >
            {{ item.label }}
          </button>
        </div>
        <slot name="tools" />
        <button
          v-if="refreshable"
          type="button"
          class="ui-chart-refresh"
          aria-label="刷新图表"
          @click="emit('refresh')"
        >
          <UiIcon name="refresh" :size="14" />
        </button>
      </div>
    </header>

    <div v-if="legend.length || $slots.legend" class="ui-chart-legend">
      <slot name="legend">
        <span v-for="item in legend" :key="item.key ?? item.label" class="ui-chart-legend-item">
          <span class="ui-chart-legend-dot" :class="`is-${item.tone ?? 'info'}`" />
          {{ item.label }}
        </span>
      </slot>
    </div>

    <div
      class="ui-chart-canvas"
      :class="{ 'is-empty': loading || empty || failed, 'is-fill': fill }"
    >
      <!-- A chart is a plot, not a paragraph: one block that takes the plotting
           area instead of the default text lines. -->
      <UiSkeleton v-if="loading" class="ui-chart-skeleton" :animation="true">
        <UiSkeletonShape class="ui-chart-skeleton-plot" />
      </UiSkeleton>
      <slot v-else-if="!empty && !failed" />
      <slot v-else-if="$slots.empty" name="empty" />
      <EmptyState
        v-else
        :kind="failed ? 'error' : 'empty'"
        :title="failed ? '图表加载失败' : emptyTitle"
        :reason="failed ? error : emptyReason"
        :next="emptyNext"
        :cta="failed && refreshable ? '重试' : ''"
        @action="emit('refresh')"
      />
    </div>
  </UiCard>
</template>

<style scoped>
.ui-chart-card {
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  padding: var(--sp-16);
}

.ui-chart-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-12);
}

.ui-chart-heading {
  min-width: 0;
}

.ui-chart-title {
  margin: 0;
  color: var(--color-text-1);
  font-size: var(--fs-section);
  font-weight: 600;
  line-height: 1.4;
}

.ui-chart-desc {
  margin: var(--sp-4) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.ui-chart-tools {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: var(--sp-8);
}

.ui-chart-ranges {
  display: inline-flex;
  overflow: hidden;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
}

.ui-chart-range {
  min-height: var(--control-height-sm);
  padding: 0 var(--sp-8);
  border: 0;
  border-right: 1px solid var(--color-border-2);
  background: var(--color-bg-2);
  color: var(--color-text-3);
  font: inherit;
  font-size: var(--fs-hint);
  cursor: pointer;
}

.ui-chart-range:last-child {
  border-right: 0;
}

.ui-chart-range:hover,
.ui-chart-range.is-active {
  background: rgba(var(--primary-6), 0.1);
  color: rgb(var(--primary-6));
}

.ui-chart-range.is-active {
  font-weight: 600;
}

.ui-chart-refresh {
  display: inline-grid;
  width: var(--control-height-sm);
  height: var(--control-height-sm);
  place-items: center;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
  background: var(--color-bg-2);
  color: var(--color-text-2);
  cursor: pointer;
}

.ui-chart-refresh:hover {
  border-color: rgb(var(--primary-6));
  color: rgb(var(--primary-6));
}

.ui-chart-legend {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-12);
  margin-top: var(--sp-8);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.ui-chart-legend-item {
  display: inline-flex;
  align-items: center;
  gap: var(--sp-4);
}

.ui-chart-legend-dot {
  width: var(--sp-8);
  height: var(--sp-8);
  border-radius: var(--border-radius-round);
  background: rgb(var(--primary-6));
}

.ui-chart-legend-dot.is-success {
  background: rgb(var(--success-6));
}

.ui-chart-legend-dot.is-warning {
  background: rgb(var(--warning-6));
}

.ui-chart-legend-dot.is-danger {
  background: rgb(var(--danger-6));
}

.ui-chart-legend-dot.is-neutral {
  background: var(--color-text-3);
}

.ui-chart-canvas {
  display: flex;
  min-height: var(--size-200);
  flex: 1;
  flex-direction: column;
  justify-content: center;
  margin-top: var(--sp-8);
  min-width: 0;
}

.ui-chart-canvas > :slotted(svg),
.ui-chart-canvas > :slotted(canvas) {
  width: 100%;
  height: 100%;
}

/* The loading block takes the plotting area: the wrapper stretches with the
   canvas, and `height: auto` drops the library's fixed square so the block
   stretches with it. The floor keeps it visible where a fill canvas has none. */
.ui-chart-skeleton {
  display: flex;
  flex: 1;
  min-height: var(--size-140);
}

.ui-chart-skeleton-plot {
  width: 100%;
  height: auto;
  flex: 1;
}

/* Opt-in: a chart placed in a fixed-height grid row drops the plotting floor. */
.ui-chart-canvas.is-fill {
  min-height: 0;
}

@media (max-width: 720px) {
  .ui-chart-head {
    align-items: stretch;
    flex-direction: column;
  }

  .ui-chart-tools {
    justify-content: flex-start;
  }

  .ui-chart-ranges {
    max-width: 100%;
    overflow-x: auto;
  }
}
</style>
