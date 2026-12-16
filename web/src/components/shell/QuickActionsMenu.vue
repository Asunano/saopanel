<script setup lang="ts">
import { ref, useId, watch, type ComponentPublicInstance } from 'vue'
import { useRouter } from 'vue-router'
import { useDropdownKeyboard } from '../../composables/useDropdownKeyboard'
import { UiButton, UiDropdown, UiDropdownItem, UiIcon } from '../ui'

interface QuickItem {
  key: string
  label: string
  icon: string
  path?: string
  shortcut?: string
}

const emit = defineEmits<{ palette: []; refresh: [] }>()
const router = useRouter()

const items: QuickItem[] = [
  { key: 'refresh', label: '刷新当前页', icon: 'refresh' },
  { key: 'palette', label: '命令面板', icon: 'search', shortcut: 'Ctrl K' },
  { key: 'terminal', label: '打开终端', icon: 'terminal', path: '/terminal' },
  { key: 'logs', label: '打开日志', icon: 'logs', path: '/logs' },
  { key: 'security', label: '打开安全', icon: 'shield', path: '/security' },
  { key: 'settings', label: '打开设置', icon: 'settings', path: '/settings' },
]

// The menu is Arco's dropdown: it positions, teleports and closes the popup. It
// ships no menu roles and no key handling, so the roles live here and the keys
// in useDropdownKeyboard.
const menuId = `shell-quick-menu-${useId()}`
// The trigger is an Arco button now, so the template ref is the wrapper
// instance and the focus calls go through its root element.
const trigger = ref<ComponentPublicInstance | null>(null)

function focusTrigger(): void {
  ;(trigger.value?.$el as HTMLElement | undefined)?.focus()
}
const open = ref(false)

function close(restore = false): void {
  if (!open.value) return
  open.value = false
  if (restore) focusTrigger()
}

function select(key: string): void {
  const item = items.find((candidate) => candidate.key === key)
  if (!item) return
  if (item.key === 'refresh') emit('refresh')
  else if (item.key === 'palette') emit('palette')
  else if (item.path) void router.push(item.path)
  // Arco closes the popup on select, which unmounts the option that has the
  // focus; the trigger takes it back instead of the focus falling to <body>.
  focusTrigger()
}

// No quick action is ever disabled, so every menuitem is a step.
const { onMenuKeydown, focusFirst, focusAt } = useDropdownKeyboard({
  optionSelector: '[role="menuitem"]',
  isOpen: () => open.value,
  close,
})

function onTriggerKey(event: KeyboardEvent): void {
  if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
    event.preventDefault()
    if (!open.value) open.value = true
    else focusAt(document.getElementById(menuId), event.key === 'ArrowDown' ? 0 : -1)
  } else if (event.key === 'Escape') {
    close(true)
  }
}

watch(open, () => focusFirst(() => document.getElementById(menuId)))
</script>

<template>
  <UiDropdown
    :id="menuId"
    v-model:popup-visible="open"
    trigger="click"
    position="br"
    :popup-max-height="480"
    role="menu"
    aria-label="快捷操作"
    @select="(key) => select(String(key))"
    @keydown="onMenuKeydown"
  >
    <UiButton
      ref="trigger"
      class="qa-trigger"
      type="text"
      size="small"
      aria-label="快捷操作"
      aria-haspopup="menu"
      :aria-controls="menuId"
      :aria-expanded="open"
      @keydown="onTriggerKey"
    >
      <template #icon><UiIcon name="more" :size="18" /></template>
    </UiButton>

    <template #content>
      <UiDropdownItem
        v-for="item in items"
        :key="item.key"
        :value="item.key"
        role="menuitem"
        tabindex="-1"
      >
        <template #icon><UiIcon :name="item.icon" :size="15" /></template>
        {{ item.label }}
        <kbd v-if="item.shortcut" class="qa-shortcut">{{ item.shortcut }}</kbd>
      </UiDropdownItem>
    </template>
  </UiDropdown>
</template>

<style scoped>
/* Arco's text button owns the size, the hover and the focus ring; the only
   state it has no equivalent for is "menu is open". */
.qa-trigger[aria-expanded='true'] {
  background: var(--color-fill-2);
}

.qa-shortcut {
  margin-left: var(--sp-8);
  padding: 0 var(--sp-4);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
  color: var(--color-text-3);
  font-family: inherit;
  font-size: var(--fs-hint);
}
</style>
