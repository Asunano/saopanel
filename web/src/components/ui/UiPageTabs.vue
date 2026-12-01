<script setup lang="ts">
// Page-level category tabs. Views never spell a tab library themselves; this
// wrapper owns the roving focus, lazy mounting and the URL-facing item shape.
// The header is a real tablist rather than a shrinking control, so a phone
// scrolls the categories instead of truncating the last one.
import { computed, nextTick, reactive, ref, useId, watch } from 'vue'

export interface PageTab {
  key: string
  title: string
  disabled?: boolean
  badge?: string | number
  tone?: 'neutral' | 'success' | 'warning' | 'danger'
  hint?: string
}

const props = withDefaults(
  defineProps<{
    items: PageTab[]
    activeKey: string
    ariaLabel?: string
  }>(),
  { ariaLabel: '页面分类' },
)
const emit = defineEmits<{ (e: 'update:activeKey', key: string): void }>()

const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const track = ref<HTMLElement | null>(null)
const mounted = reactive(new Set<string>())

const active = computed(() => {
  const item = props.items.find((entry) => entry.key === props.activeKey)
  return item && !item.disabled ? item.key : (props.items.find((entry) => !entry.disabled)?.key ?? '')
})

function tabID(key: string): string {
  return `ui-tab-${uid}-${key.replace(/[^a-zA-Z0-9_-]/g, '-')}`
}

function panelID(key: string): string {
  return `ui-tab-panel-${uid}-${key.replace(/[^a-zA-Z0-9_-]/g, '-')}`
}

function select(key: string) {
  const item = props.items.find((entry) => entry.key === key)
  if (!item || item.disabled || key === active.value) return
  mounted.add(key)
  emit('update:activeKey', key)
}

function onKeydown(event: KeyboardEvent) {
  const keys = ['ArrowLeft', 'ArrowRight', 'Home', 'End']
  if (!keys.includes(event.key)) return
  const buttons = Array.from(
    track.value?.querySelectorAll<HTMLButtonElement>('[role="tab"]:not([disabled])') ?? [],
  )
  if (buttons.length === 0) return
  event.preventDefault()
  const current = buttons.indexOf(document.activeElement as HTMLButtonElement)
  let next = current
  if (event.key === 'Home') next = 0
  else if (event.key === 'End') next = buttons.length - 1
  else if (event.key === 'ArrowLeft') next = current <= 0 ? buttons.length - 1 : current - 1
  else next = current < 0 || current >= buttons.length - 1 ? 0 : current + 1
  const key = buttons[next]?.dataset.tabKey
  if (!key) return
  select(key)
  void nextTick(() => buttons[next]?.focus())
}

watch(
  active,
  (key) => {
    if (key) mounted.add(key)
  },
  { immediate: true },
)

watch(
  () => props.items.map((item) => `${item.key}:${item.disabled ? '1' : '0'}`).join('|'),
  () => {
    const first = props.items.find((item) => !item.disabled)
    if (first && !props.items.some((item) => item.key === props.activeKey && !item.disabled)) {
      emit('update:activeKey', first.key)
    }
  },
)
</script>

<template>
  <div class="ui-page-tabs">
    <div class="ui-page-tabs-head">
      <div ref="track" class="ui-page-tabs-track" role="tablist" :aria-label="ariaLabel" @keydown="onKeydown">
        <button
          v-for="item in items"
          :id="tabID(item.key)"
          :key="item.key"
          type="button"
          role="tab"
          class="ui-page-tab"
          :class="{ 'is-active': item.key === active }"
          :data-tab-key="item.key"
          :aria-selected="item.key === active"
          :aria-controls="panelID(item.key)"
          :tabindex="item.key === active ? 0 : -1"
          :disabled="item.disabled"
          :title="item.hint"
          @click="select(item.key)"
        >
          <span>{{ item.title }}</span>
          <span
            v-if="item.badge !== undefined && item.badge !== ''"
            class="ui-page-tab-badge"
            :class="`is-${item.tone ?? 'neutral'}`"
          >
            {{ item.badge }}
          </span>
        </button>
      </div>
      <div v-if="$slots.extra" class="ui-page-tabs-extra">
        <slot name="extra" />
      </div>
    </div>

    <div
      v-for="item in items"
      v-show="item.key === active"
      :id="panelID(item.key)"
      :key="`panel-${item.key}`"
      class="ui-page-tabs-panel"
      role="tabpanel"
      :aria-labelledby="tabID(item.key)"
      :hidden="item.key !== active"
      :tabindex="0"
    >
      <div v-if="mounted.has(item.key)" class="ui-tab-panel">
        <slot :name="`tab-${item.key}`" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.ui-page-tabs {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
  width: 100%;
  min-width: 0;
}

.ui-page-tabs-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  justify-content: space-between;
  gap: var(--sp-8) var(--sp-16);
  border-bottom: 1px solid var(--color-border-2);
}

.ui-page-tabs-track {
  display: flex;
  min-width: 0;
  gap: var(--sp-4);
  overflow-x: auto;
  scrollbar-width: none;
}

.ui-page-tabs-track::-webkit-scrollbar {
  display: none;
}

.ui-page-tab {
  display: inline-flex;
  flex: 0 0 auto;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-8) var(--sp-12);
  border: 0;
  border-bottom: 2px solid transparent;
  background: transparent;
  color: var(--color-text-3);
  cursor: pointer;
  font: inherit;
  font-size: var(--fs-body);
  line-height: 1.5;
  white-space: nowrap;
  transition:
    color 0.16s ease,
    border-color 0.16s ease,
    background-color 0.16s ease;
}

.ui-page-tab:hover:not(:disabled) {
  background: var(--color-fill-1);
  color: var(--color-text-1);
}

.ui-page-tab.is-active {
  border-bottom-color: rgb(var(--primary-6));
  color: rgb(var(--primary-6));
  font-weight: 600;
}

.ui-page-tab:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}

.ui-page-tab-badge {
  display: inline-flex;
  min-width: 18px;
  min-height: 18px;
  align-items: center;
  justify-content: center;
  padding: 0 var(--sp-4);
  border-radius: var(--border-radius-round);
  background: var(--color-fill-2);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  font-weight: 500;
  line-height: 1;
}

.ui-page-tab-badge.is-success {
  background: rgba(var(--success-6), 0.12);
  color: rgb(var(--success-6));
}

.ui-page-tab-badge.is-warning {
  background: rgba(var(--warning-6), 0.14);
  color: rgb(var(--warning-6));
}

.ui-page-tab-badge.is-danger {
  background: rgba(var(--danger-6), 0.12);
  color: rgb(var(--danger-6));
}

.ui-page-tabs-extra {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  padding-bottom: var(--sp-4);
}

.ui-page-tabs-panel {
  min-width: 0;
  outline: none;
}

.ui-tab-panel {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
  min-width: 0;
}

@media (max-width: 720px) {
  .ui-page-tabs-head {
    align-items: stretch;
  }

  .ui-page-tabs-track,
  .ui-page-tabs-extra {
    flex-basis: 100%;
  }

  .ui-page-tabs-track {
    flex-wrap: wrap;
    gap: 0 var(--sp-4);
    overflow: visible;
  }

  .ui-page-tab {
    padding-inline: var(--sp-8);
  }
}
</style>
