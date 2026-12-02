<script setup lang="ts">
// Runtime categories are a first-class list filter, not a dropdown: the
// counts tell an operator what is on this host before they search. Keys are
// the same values the API uses, so the URL filter and the rows cannot drift.
export interface SiteRuntimeTab {
  key: string
  title: string
  count: number
}

const props = defineProps<{ items: SiteRuntimeTab[]; modelValue: string }>()
const emit = defineEmits<{ (e: 'update:modelValue', key: string): void }>()

function select(key: string) {
  if (key !== props.modelValue) emit('update:modelValue', key)
}

function onKeydown(event: KeyboardEvent) {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  const buttons = Array.from(
    (event.currentTarget as HTMLElement).querySelectorAll<HTMLButtonElement>(
      '[role="tab"]:not([disabled])',
    ),
  )
  if (!buttons.length) return
  event.preventDefault()
  const current = buttons.indexOf(document.activeElement as HTMLButtonElement)
  let next = current
  if (event.key === 'Home') next = 0
  else if (event.key === 'End') next = buttons.length - 1
  else if (event.key === 'ArrowLeft') next = current <= 0 ? buttons.length - 1 : current - 1
  else next = current < 0 || current >= buttons.length - 1 ? 0 : current + 1
  buttons[next]?.focus()
  const key = buttons[next]?.dataset.runtimeKey
  if (key) select(key)
}
</script>

<template>
  <div class="runtime-tabs" role="tablist" aria-label="站点运行时分类" @keydown="onKeydown">
    <button
      v-for="item in items"
      :key="item.key"
      type="button"
      role="tab"
      class="runtime-tab"
      :class="{ 'is-active': item.key === modelValue }"
      :data-runtime-key="item.key"
      :aria-selected="item.key === modelValue"
      :tabindex="item.key === modelValue ? 0 : -1"
      @click="select(item.key)"
    >
      <span>{{ item.title }}</span>
      <span class="runtime-count">{{ item.count }}</span>
    </button>
  </div>
</template>

<style scoped>
.runtime-tabs {
  display: flex;
  min-width: 0;
  gap: var(--sp-4);
  overflow-x: auto;
  border-bottom: 1px solid var(--color-border-2);
  scrollbar-width: none;
}

.runtime-tabs::-webkit-scrollbar {
  display: none;
}

.runtime-tab {
  display: inline-flex;
  flex: 0 0 auto;
  min-height: var(--control-height);
  align-items: center;
  gap: var(--sp-8);
  padding: 0 var(--sp-12);
  border: 0;
  border-bottom: 2px solid transparent;
  background: transparent;
  color: var(--color-text-3);
  font: inherit;
  font-size: var(--fs-body);
  white-space: nowrap;
  cursor: pointer;
}

.runtime-tab:hover {
  background: var(--color-fill-1);
  color: var(--color-text-1);
}

.runtime-tab.is-active {
  border-bottom-color: rgb(var(--primary-6));
  color: rgb(var(--primary-6));
  font-weight: 600;
}

.runtime-count {
  min-width: var(--size-18);
  padding: 0 var(--sp-4);
  border-radius: var(--border-radius-round);
  background: var(--color-fill-2);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  font-variant-numeric: tabular-nums;
  font-weight: 500;
  line-height: 1.5;
  text-align: center;
}

.runtime-tab.is-active .runtime-count {
  background: rgba(var(--primary-6), 0.12);
  color: rgb(var(--primary-6));
}
</style>
