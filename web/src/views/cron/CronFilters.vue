<script setup lang="ts">
// Type filter as a row of Arco buttons: the chip look is the library's own
// primary/outline pair, so this page owns no border, radius or hover state.
// The row only scrolls horizontally when it cannot fit; that is layout, not skin.
import { UiButton } from '../../components/ui'
import type { CronFilter } from './useCronPage'

withDefaults(
  defineProps<{ counts?: Partial<Record<CronFilter, number>> }>(),
  { counts: () => ({}) },
)
const typeFilter = defineModel<CronFilter>('typeFilter', { required: true })

const filters: { key: CronFilter; label: string }[] = [
  { key: 'all', label: '全部' },
  { key: 'shell', label: 'Shell' },
  { key: 'backup', label: '备份' },
  { key: 'url', label: 'URL' },
  { key: 'log', label: '日志' },
]
</script>

<template>
  <div class="chips" role="group" aria-label="任务类型筛选">
    <UiButton
      v-for="item in filters"
      :key="item.key"
      size="small"
      :type="typeFilter === item.key ? 'primary' : 'outline'"
      :aria-pressed="typeFilter === item.key"
      @click="typeFilter = item.key"
    >
      {{ item.label }} <span class="count">{{ counts?.[item.key] ?? 0 }}</span>
    </UiButton>
  </div>
</template>

<style scoped>
.chips {
  display: flex;
  min-width: 0;
  flex: 1 1 200px;
  gap: var(--sp-8);
  overflow-x: auto;
  overscroll-behavior-x: contain;
  scrollbar-width: thin;
  white-space: nowrap;
}

/* A scrolling row must not squeeze the buttons below their own label. */
.chips > * {
  flex: 0 0 auto;
}

/* The button is a flex box, which drops the whitespace between the label and
   the count; the gap has to be a margin. */
.count {
  margin-left: var(--sp-4);
  font-variant-numeric: tabular-nums;
}
</style>
