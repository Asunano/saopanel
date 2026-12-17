<script setup lang="ts">
// Popconfirm forwards to Arco's <a-popconfirm> and owns the parts of a
// confirmation popup Arco 2.59 leaves out: focus moves into the popup once it
// opens (onto Cancel, the least destructive button), Escape closes it, focus
// returns to the opener when it closes from the keyboard or the popup's own
// buttons, and the popup carries dialog semantics named by its message.
//
// The look, position and trigger stay Arco's. No style is added here, so the
// wrapper cannot drift from the library's popup.
import { computed, nextTick, onBeforeUnmount, ref, useId, watch } from 'vue'

defineOptions({ inheritAttrs: false })

const props = withDefaults(
  defineProps<{
    popupVisible?: boolean
    defaultPopupVisible?: boolean
  }>(),
  { popupVisible: undefined, defaultPopupVisible: false },
)
const emit = defineEmits<{
  (e: 'update:popupVisible', visible: boolean): void
  (e: 'popupVisibleChange', visible: boolean): void
}>()

const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const popupSelector = `[data-ui-popconfirm="${uid}"]`
const popupContentId = `ui-popconfirm-${uid}-content`

// Uncontrolled visibility mirrors Arco's defaultPopupVisible; a caller that
// passes popupVisible keeps ownership, and Escape/close only requests the new
// value through the same events Arco emits.
const open = ref(props.defaultPopupVisible)
const visible = computed(() => props.popupVisible ?? open.value)

let opener: HTMLElement | null = null
let settled = false
let restoreOnClose = true
let frame = 0
let generation = 0

function findPopup(): HTMLElement | null {
  return document.querySelector<HTMLElement>(popupSelector)
}

function focusable(root: HTMLElement): HTMLElement[] {
  return Array.from(
    root.querySelectorAll<HTMLElement>(
      'button:not([disabled]), a[href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])',
    ),
  ).filter((element) => element.tabIndex >= 0)
}

function decorate(popup: HTMLElement) {
  if (!popup.hasAttribute('role')) popup.setAttribute('role', 'alertdialog')
  const message = popup.querySelector<HTMLElement>('.arco-popconfirm-content')
  if (!message) return
  if (!message.id) message.id = popupContentId
  if (!popup.hasAttribute('aria-label') && !popup.hasAttribute('aria-labelledby')) {
    popup.setAttribute('aria-labelledby', message.id)
  }
}

function onDocumentKeydown(event: KeyboardEvent) {
  if (event.key !== 'Escape' || event.defaultPrevented) return
  event.preventDefault()
  event.stopPropagation()
  requestClose()
}

function onDocumentMousedown(event: MouseEvent) {
  const target = event.target
  if (!(target instanceof Node)) return
  const popup = findPopup()
  if (popup?.contains(target)) return
  if (opener?.contains(target)) return
  // An outside click belongs to whatever was clicked; only keyboard and the
  // popup's own buttons hand focus back to the opener.
  restoreOnClose = false
}

function bindDocument() {
  if (settled) return
  settled = true
  document.addEventListener('keydown', onDocumentKeydown, true)
  document.addEventListener('mousedown', onDocumentMousedown, true)
}

function unbindDocument() {
  if (!settled) return
  settled = false
  document.removeEventListener('keydown', onDocumentKeydown, true)
  document.removeEventListener('mousedown', onDocumentMousedown, true)
}

function emitVisible(next: boolean) {
  if (props.popupVisible === undefined) open.value = next
  emit('update:popupVisible', next)
  emit('popupVisibleChange', next)
}

function requestClose() {
  emitVisible(false)
}

function onPopupVisibleChange(next: boolean) {
  emitVisible(next)
}

function startOpen() {
  if (typeof document === 'undefined') return
  generation += 1
  const run = generation
  restoreOnClose = true
  const active = document.activeElement
  opener = active instanceof HTMLElement && active !== document.body && active !== document.documentElement
    ? active
    : null
  bindDocument()
  let attempts = 0
  const enter = () => {
    if (run !== generation || !visible.value) return
    const popup = findPopup()
    if (!popup) {
      attempts += 1
      if (attempts <= 8) frame = requestAnimationFrame(enter)
      return
    }
    decorate(popup)
    const target = focusable(popup)[0] ?? popup
    if (target === popup) popup.tabIndex = -1
    target.focus({ preventScroll: true })
  }
  void nextTick(enter)
}

function startClose() {
  generation += 1
  if (typeof document === 'undefined') return
  if (frame) cancelAnimationFrame(frame)
  frame = 0
  unbindDocument()
  const popup = findPopup()
  const target = restoreOnClose && opener?.isConnected ? opener : null
  const active = document.activeElement
  restoreOnClose = true
  opener = null
  if (!target) return
  // Restore only when the focus was in the popup or dropped to the document;
  // a click that landed on another control keeps that control's focus.
  const focusedInside = active === null || active === document.body || active === document.documentElement
    || active === target
    || (popup?.contains(active) ?? false)
  if (!focusedInside) return
  void nextTick(() => {
    if (target.isConnected) target.focus({ preventScroll: true })
  })
}

watch(
  visible,
  (isOpen, wasOpen) => {
    if (isOpen) startOpen()
    else if (wasOpen) startClose()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  generation += 1
  if (frame) cancelAnimationFrame(frame)
  frame = 0
  unbindDocument()
})
</script>

<template>
  <a-popconfirm
    v-bind="$attrs"
    :popup-visible="visible"
    :data-ui-popconfirm="uid"
    @popup-visible-change="onPopupVisibleChange"
  >
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-popconfirm>
</template>
