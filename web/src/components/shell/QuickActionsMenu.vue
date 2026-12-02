<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import ShellIcon from './ShellIcon.vue'

interface QuickItem {
  key: string
  label: string
  icon: string
  path?: string
  shortcut?: string
}

const emit = defineEmits<{ palette: []; refresh: [] }>()
const router = useRouter()
const open = ref(false)
const root = ref<HTMLElement | null>(null)
const menu = ref<HTMLElement | null>(null)
const trigger = ref<HTMLButtonElement | null>(null)

const items: QuickItem[] = [
  { key: 'refresh', label: '刷新当前页', icon: 'refresh' },
  { key: 'palette', label: '命令面板', icon: 'search', shortcut: 'Ctrl K' },
  { key: 'terminal', label: '打开终端', icon: 'terminal', path: '/terminal' },
  { key: 'logs', label: '打开日志', icon: 'logs', path: '/logs' },
  { key: 'security', label: '打开安全', icon: 'shield', path: '/security' },
  { key: 'settings', label: '打开设置', icon: 'settings', path: '/settings' },
]

function firstItem(): HTMLButtonElement | undefined {
  return menu.value?.querySelector<HTMLButtonElement>('[role="menuitem"]') ?? undefined
}

function close(restore = true): void {
  if (!open.value) return
  open.value = false
  if (restore) void nextTick(() => trigger.value?.focus())
}

function toggle(): void {
  open.value = !open.value
  if (open.value) void nextTick(() => firstItem()?.focus())
}

function select(item: QuickItem): void {
  open.value = false
  if (item.key === 'refresh') emit('refresh')
  else if (item.key === 'palette') emit('palette')
  else if (item.path) void router.push(item.path)
}

function onMenuKey(event: KeyboardEvent): void {
  if (event.key === 'Escape') {
    event.preventDefault()
    close()
    return
  }
  if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return
  const nodes = Array.from(menu.value?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]') ?? [])
  if (!nodes.length) return
  event.preventDefault()
  const current = nodes.indexOf(document.activeElement as HTMLButtonElement)
  if (event.key === 'Home') nodes[0].focus()
  else if (event.key === 'End') nodes[nodes.length - 1].focus()
  else if (event.key === 'ArrowDown') nodes[(current + 1 + nodes.length) % nodes.length].focus()
  else nodes[(current - 1 + nodes.length) % nodes.length].focus()
}

function onPointer(event: PointerEvent): void {
  if (!open.value) return
  if (!root.value?.contains(event.target as Node)) close(false)
}

function onKey(event: KeyboardEvent): void {
  if (event.key === 'Escape' && open.value) close()
}

function onFocusOut(event: FocusEvent): void {
  if (!open.value) return
  if (!root.value?.contains(event.relatedTarget as Node)) open.value = false
}

onMounted(() => {
  document.addEventListener('pointerdown', onPointer)
  document.addEventListener('keydown', onKey)
})
onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onPointer)
  document.removeEventListener('keydown', onKey)
})
</script>

<template>
  <div ref="root" class="qa-root" @focusout="onFocusOut">
    <button
      ref="trigger"
      type="button"
      class="qa-trigger"
      aria-label="快捷操作"
      aria-haspopup="menu"
      aria-controls="shell-quick-menu"
      :aria-expanded="open"
      @click="toggle"
    >
      <ShellIcon name="more" :size="18" />
    </button>

    <div
      v-if="open"
      id="shell-quick-menu"
      ref="menu"
      class="qa-menu"
      role="menu"
      aria-label="快捷操作"
      @keydown="onMenuKey"
    >
      <button
        v-for="item in items"
        :key="item.key"
        type="button"
        class="qa-item"
        role="menuitem"
        tabindex="-1"
        @click="select(item)"
      >
        <ShellIcon :name="item.icon" :size="15" />
        <span class="qa-label">{{ item.label }}</span>
        <kbd v-if="item.shortcut" class="qa-shortcut">{{ item.shortcut }}</kbd>
      </button>
    </div>
  </div>
</template>

<style scoped>
.qa-root {
  position: relative;
}

.qa-trigger {
  display: grid;
  width: var(--control-height-sm);
  height: var(--control-height-sm);
  padding: 0;
  place-items: center;
  border: 0;
  border-radius: var(--border-radius-small);
  background: transparent;
  color: var(--color-text-2);
  cursor: pointer;
}

.qa-trigger:hover,
.qa-trigger[aria-expanded='true'] {
  background: var(--color-fill-2);
  color: var(--color-text-1);
}

.qa-menu {
  position: absolute;
  top: calc(100% + var(--sp-8));
  right: 0;
  z-index: var(--z-topmenu);
  display: flex;
  min-width: var(--size-200);
  flex-direction: column;
  padding: var(--sp-4);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-popup);
  box-shadow: var(--shadow-menu);
}

.qa-item {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  width: 100%;
  padding: var(--sp-8) var(--sp-12);
  border: 0;
  border-radius: var(--border-radius-small);
  background: transparent;
  color: var(--color-text-1);
  font: inherit;
  font-size: var(--fs-body);
  text-align: left;
  cursor: pointer;
}

.qa-item:hover,
.qa-item:focus-visible {
  background: var(--color-fill-2);
}

.qa-label {
  flex: 1;
}

.qa-shortcut {
  padding: 0 var(--sp-4);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
  color: var(--color-text-3);
  font-family: inherit;
  font-size: var(--fs-hint);
}
</style>
