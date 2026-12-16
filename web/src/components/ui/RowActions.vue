<script setup lang="ts">
// A row shows at most two actions. Everything else lives in one keyboard
// usable menu; danger items stay in that menu and may start a new visual group.
// maxVisible=0 keeps every action in the menu, so a row can offer one trigger.
// The menu itself is Arco's dropdown: it owns the popup, its position and its
// closing. It ships no menu roles and no key handling, so the roles live here
// and the keys live in useDropdownKeyboard.
import { computed, ref, useId, watch, type ComponentPublicInstance } from 'vue'
import { useDropdownKeyboard } from '../../composables/useDropdownKeyboard'
import UiButton from './UiButton.vue'
import UiDropdown from './UiDropdown.vue'
import UiDropdownItem from './UiDropdownItem.vue'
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
    triggerText?: string
  }>(),
  { maxVisible: 2, menuLabel: '更多操作', triggerText: '' },
)

const emit = defineEmits<{ (e: 'action', key: string, item: RowActionItem): void }>()

const limit = computed(() => Math.min(2, Math.max(0, props.maxVisible)))
const visible = computed(() => props.actions.slice(0, limit.value))
const overflow = computed(() => props.actions.slice(limit.value))
const triggerLabel = computed(() => props.triggerText.trim())
const hasMenu = computed(() => overflow.value.length > 0)

// The popup is teleported to <body>, so the trigger names it: aria-controls
// points at the id, and focusAt() finds the options through the same id.
const menuId = `ui-row-menu-${useId()}`
const trigger = ref<ComponentPublicInstance | null>(null)
const open = ref(false)
// Arco caps a dropdown list at 200px, which would hide the destructive half of
// a nine-action row menu below a scrollbar. The cap is the 480 size token, and
// a menu taller than that scrolls inside it.
const menuMaxHeight = 480

function choose(item: RowActionItem) {
  if (item.disabled) return
  emit('action', item.key, item)
}

function focusTrigger() {
  ;(trigger.value?.$el as HTMLElement | undefined)?.focus()
}

function close(restore = false) {
  if (!open.value) return
  open.value = false
  if (restore) focusTrigger()
}

function onSelect(key: string) {
  const item = overflow.value.find((candidate) => candidate.key === key)
  if (!item || item.disabled) return
  emit('action', item.key, item)
  // Arco closes the popup on select, which unmounts the option that has the
  // focus; the trigger takes it back instead of the focus falling to <body>.
  focusTrigger()
}

// A disabled option carries aria-disabled, so the arrows step over it.
const { onMenuKeydown, focusFirst, focusAt } = useDropdownKeyboard({
  optionSelector: '[role="menuitem"]:not([aria-disabled="true"])',
  isOpen: () => open.value,
  close,
})

function onTriggerKeydown(event: KeyboardEvent) {
  if (!hasMenu.value) return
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
  <div class="ui-row-actions">
    <!-- The visible actions are the same Arco button as the trigger: one row,
         one control. `html-type` is Arco's name for the button's type
         attribute, so the row never submits a form it happens to sit in. -->
    <UiButton
      v-for="item in visible"
      :key="item.key"
      html-type="button"
      size="small"
      :status="item.danger ? 'danger' : undefined"
      :disabled="item.disabled"
      :title="item.title"
      @click="choose(item)"
    >
      {{ item.label }}
    </UiButton>
    <UiDropdown
      v-if="hasMenu"
      :id="menuId"
      v-model:popup-visible="open"
      trigger="click"
      position="br"
      :popup-max-height="menuMaxHeight"
      role="menu"
      :aria-label="menuLabel"
      @select="(key) => onSelect(String(key))"
      @keydown="onMenuKeydown"
    >
      <UiButton
        ref="trigger"
        class="ui-row-more"
        :class="{ 'has-text': triggerLabel }"
        size="small"
        :aria-label="triggerLabel || menuLabel"
        :aria-controls="menuId"
        aria-haspopup="menu"
        :aria-expanded="open"
        @keydown="onTriggerKeydown"
      >
        <span v-if="triggerLabel">{{ triggerLabel }}</span>
        <UiIcon name="more" :size="16" />
      </UiButton>
      <template #content>
        <template v-for="item in overflow" :key="item.key">
          <li v-if="item.dividerBefore" class="ui-dropdown-divider" role="separator" />
          <UiDropdownItem
            :value="item.key"
            :disabled="item.disabled"
            :aria-disabled="item.disabled"
            role="menuitem"
            tabindex="-1"
            :title="item.title"
            :class="{ 'is-danger': item.danger }"
          >
            {{ item.label }}
          </UiDropdownItem>
        </template>
      </template>
    </UiDropdown>
  </div>
</template>

<style scoped>
.ui-row-actions {
  display: inline-flex;
  align-items: center;
  justify-content: flex-end;
  gap: var(--sp-4);
  white-space: nowrap;
}

/* The trigger is Arco's small button, so its border, colour and focus ring are
   the library's. Only the shape is narrowed: icon-only it is the square the
   density tokens call for, and with a label it keeps the library's padding and
   just gains the gap between the label and the icon. */
.ui-row-more:not(.has-text) {
  width: var(--control-height-sm);
  padding: 0;
}

.ui-row-more.has-text {
  gap: var(--sp-4);
}
</style>
