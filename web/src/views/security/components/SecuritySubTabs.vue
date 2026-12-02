<script setup lang="ts">
// Secondary categories inside one security group. This is deliberately a
// lighter segmented bar than UiPageTabs: the primary bar owns the page-level
// category, this one only switches the panel below it.
import { StatusTag, type StatusTone } from '../../../components/ui'

export interface SubTab {
  key: string
  title: string
  badge?: string | number
  tone?: StatusTone
  hint?: string
  disabled?: boolean
}

const props = withDefaults(
  defineProps<{ items: SubTab[]; activeKey: string; ariaLabel?: string }>(),
  { ariaLabel: '二级分类' },
)
const emit = defineEmits<{ (e: 'update:activeKey', key: string): void }>()

function select(item: SubTab) {
  if (!item.disabled && item.key !== props.activeKey) emit('update:activeKey', item.key)
}

function onKeydown(event: KeyboardEvent) {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  const buttons = Array.from(
    (event.currentTarget as HTMLElement).querySelectorAll<HTMLButtonElement>(
      '[role="tab"]:not([disabled])',
    ),
  )
  if (buttons.length === 0) return
  event.preventDefault()
  const current = buttons.indexOf(document.activeElement as HTMLButtonElement)
  let next = current
  if (event.key === 'Home') next = 0
  else if (event.key === 'End') next = buttons.length - 1
  else if (event.key === 'ArrowLeft') next = current <= 0 ? buttons.length - 1 : current - 1
  else next = current < 0 || current >= buttons.length - 1 ? 0 : current + 1
  const key = buttons[next]?.dataset.subKey
  if (!key) return
  emit('update:activeKey', key)
  buttons[next]?.focus()
}
</script>

<template>
  <div class="sub-tabs" role="tablist" :aria-label="ariaLabel" @keydown="onKeydown">
    <button
      v-for="item in items"
      :key="item.key"
      type="button"
      role="tab"
      class="sub-tab"
      :class="{ 'is-active': item.key === activeKey }"
      :data-sub-key="item.key"
      :aria-selected="item.key === activeKey"
      :tabindex="item.key === activeKey ? 0 : -1"
      :disabled="item.disabled"
      :title="item.hint"
      @click="select(item)"
    >
      <span>{{ item.title }}</span>
      <StatusTag
        v-if="item.badge !== undefined && item.badge !== ''"
        :tone="item.tone ?? 'neutral'"
        :text="String(item.badge)"
      />
    </button>
  </div>
</template>

<style scoped>
.sub-tabs {
  position: sticky;
  top: 0;
  z-index: var(--z-tabs);
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
  min-width: 0;
  padding: var(--sp-4) 0;
  border-bottom: 1px solid var(--color-border-2);
  background: var(--color-bg-1);
}

.sub-tab {
  display: inline-flex;
  flex: 0 0 auto;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-4) var(--sp-12);
  border: 1px solid transparent;
  border-radius: var(--border-radius-medium);
  background: transparent;
  color: var(--color-text-2);
  cursor: pointer;
  font: inherit;
  font-size: var(--fs-body);
  line-height: 1.5;
  transition:
    color 0.16s ease,
    border-color 0.16s ease,
    background-color 0.16s ease;
}

.sub-tab:hover:not(:disabled) {
  background: var(--color-fill-1);
  color: var(--color-text-1);
}

.sub-tab.is-active {
  border-color: var(--color-border-2);
  background: var(--color-bg-2);
  color: rgb(var(--primary-6));
  font-weight: 600;
  box-shadow: inset 0 -2px 0 rgb(var(--primary-6));
}

.sub-tab:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}

@media (max-width: 720px) {
  .sub-tabs {
    flex-wrap: nowrap;
    overflow-x: auto;
    padding-bottom: var(--sp-4);
  }
}
</style>
