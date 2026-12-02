<script setup lang="ts">
// A row shows at most two actions. Everything else lives in one keyboard
// usable menu; danger items stay in that menu and may start a new visual group.
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import UiIcon from './UiIcon.vue'

export interface RowActionItem {
  key: string
  label: string
  danger?: boolean
  disabled?: boolean
  title?: string
  dividerBefore?: boolean
}

const props = withDefaults(
  defineProps<{
    actions: RowActionItem[]
    maxVisible?: number
    menuLabel?: string
  }>(),
  { maxVisible: 2, menuLabel: '更多操作' },
)

const emit = defineEmits<{ (e: 'action', key: string, item: RowActionItem): void }>()

const limit = computed(() => Math.min(2, Math.max(1, props.maxVisible)))
const visible = computed(() => props.actions.slice(0, limit.value))
const overflow = computed(() => props.actions.slice(limit.value))
const hasMenu = computed(() => overflow.value.length > 0)

const trigger = ref<HTMLButtonElement | null>(null)
const menu = ref<HTMLElement | null>(null)
const open = ref(false)
const style = ref<Record<string, string>>({})

function choose(item: RowActionItem) {
  if (item.disabled) return
  close(true)
  emit('action', item.key, item)
}

function items(): HTMLButtonElement[] {
  return Array.from(
    menu.value?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]:not([disabled])') ?? [],
  )
}

function focusAt(index: number) {
  const list = items()
  if (!list.length) return
  const next = (index + list.length) % list.length
  list[next]?.focus()
}

function place() {
  if (!trigger.value) return
  const rect = trigger.value.getBoundingClientRect()
  const width = menu.value?.offsetWidth || 200
  const height =
    menu.value?.offsetHeight ||
    overflow.value.length * 32 + overflow.value.filter((item) => item.dividerBefore).length * 8
  const left = Math.min(
    Math.max(8, rect.right - width),
    Math.max(8, window.innerWidth - width - 8),
  )
  const below = rect.bottom + 4
  const top =
    below + height > window.innerHeight - 8
      ? Math.max(8, rect.top - height - 4)
      : below
  style.value = {
    left: `${left}px`,
    top: `${top}px`,
  }
}

function openMenu() {
  if (!hasMenu.value) return
  open.value = true
  void nextTick(() => {
    place()
    focusAt(0)
  })
}

function close(restore = false) {
  if (!open.value) return
  open.value = false
  if (restore) void nextTick(() => trigger.value?.focus())
}

function toggle() {
  if (open.value) close(false)
  else openMenu()
}

function onDocumentPointer(event: PointerEvent) {
  const target = event.target as Node
  if (trigger.value?.contains(target) || menu.value?.contains(target)) return
  close(false)
}

function onViewportChange() {
  close(false)
}

function onMenuKeydown(event: KeyboardEvent) {
  const list = items()
  const index = list.indexOf(document.activeElement as HTMLButtonElement)
  if (event.key === 'Escape') {
    event.preventDefault()
    close(true)
  } else if (event.key === 'ArrowDown') {
    event.preventDefault()
    focusAt(index + 1)
  } else if (event.key === 'ArrowUp') {
    event.preventDefault()
    focusAt(index - 1)
  } else if (event.key === 'Home') {
    event.preventDefault()
    focusAt(0)
  } else if (event.key === 'End') {
    event.preventDefault()
    focusAt(list.length - 1)
  } else if (event.key === 'Tab') {
    close(false)
  }
}

watch(open, (value) => {
  if (value) {
    document.addEventListener('pointerdown', onDocumentPointer, true)
    window.addEventListener('resize', onViewportChange)
    window.addEventListener('scroll', onViewportChange, true)
  } else {
    document.removeEventListener('pointerdown', onDocumentPointer, true)
    window.removeEventListener('resize', onViewportChange)
    window.removeEventListener('scroll', onViewportChange, true)
  }
})

onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onDocumentPointer, true)
  window.removeEventListener('resize', onViewportChange)
  window.removeEventListener('scroll', onViewportChange, true)
})
</script>

<template>
  <div class="ui-row-actions">
    <button
      v-for="item in visible"
      :key="item.key"
      type="button"
      class="ui-row-action"
      :class="{ 'is-danger': item.danger }"
      :disabled="item.disabled"
      :title="item.title"
      @click="choose(item)"
    >
      {{ item.label }}
    </button>
    <button
      v-if="hasMenu"
      ref="trigger"
      type="button"
      class="ui-row-more"
      :aria-label="menuLabel"
      aria-haspopup="menu"
      :aria-expanded="open"
      @click="toggle"
      @keydown.down.prevent="openMenu"
    >
      <UiIcon name="more" :size="16" />
    </button>
  </div>

  <Teleport to="body">
    <div
      v-if="open"
      ref="menu"
      class="ui-row-menu"
      :style="style"
      role="menu"
      :aria-label="menuLabel"
      @keydown="onMenuKeydown"
    >
      <template v-for="item in overflow" :key="item.key">
        <div v-if="item.dividerBefore" class="ui-row-menu-divider" role="separator" />
        <button
          type="button"
          class="ui-row-menu-item"
          :class="{ 'is-danger': item.danger }"
          role="menuitem"
          :disabled="item.disabled"
          :title="item.title"
          @click="choose(item)"
        >
          {{ item.label }}
        </button>
      </template>
    </div>
  </Teleport>
</template>

<style scoped>
.ui-row-actions {
  display: inline-flex;
  align-items: center;
  justify-content: flex-end;
  gap: var(--sp-4);
  white-space: nowrap;
}

.ui-row-action,
.ui-row-more {
  display: inline-flex;
  min-height: var(--control-height-sm);
  align-items: center;
  justify-content: center;
  padding: 0 var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
  background: var(--color-bg-2);
  color: var(--color-text-1);
  font: inherit;
  font-size: var(--fs-hint);
  cursor: pointer;
}

.ui-row-more {
  width: var(--control-height-sm);
  padding: 0;
}

.ui-row-action:hover:not(:disabled),
.ui-row-more:hover:not(:disabled) {
  border-color: rgb(var(--primary-6));
  color: rgb(var(--primary-6));
}

.ui-row-action.is-danger {
  color: rgb(var(--danger-6));
}

.ui-row-action.is-danger:hover:not(:disabled) {
  border-color: rgb(var(--danger-6));
}

.ui-row-action:disabled,
.ui-row-more:disabled {
  cursor: not-allowed;
  opacity: 0.45;
}

.ui-row-menu {
  position: fixed;
  z-index: var(--z-menu);
  display: flex;
  width: var(--size-200);
  max-width: calc(100vw - var(--sp-16));
  flex-direction: column;
  padding: var(--sp-4);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-popup);
  box-shadow: var(--shadow-tooltip);
}

.ui-row-menu-item {
  min-height: var(--sp-32);
  padding: 0 var(--sp-8);
  border: 0;
  border-radius: var(--border-radius-small);
  background: transparent;
  color: var(--color-text-1);
  font: inherit;
  font-size: var(--fs-table);
  text-align: left;
  cursor: pointer;
}

.ui-row-menu-item:hover:not(:disabled),
.ui-row-menu-item:focus-visible {
  background: var(--color-fill-1);
}

.ui-row-menu-item.is-danger {
  color: rgb(var(--danger-6));
}

.ui-row-menu-item.is-danger:hover:not(:disabled) {
  background: rgba(var(--danger-6), 0.08);
}

.ui-row-menu-item:disabled {
  cursor: not-allowed;
  opacity: 0.45;
}

.ui-row-menu-divider {
  height: 1px;
  margin: var(--sp-4) 0;
  background: var(--color-border-2);
}
</style>
