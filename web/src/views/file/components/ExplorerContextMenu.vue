<script setup lang="ts">
// Right-click menu. One entry or the whole selection: the page decides which
// list an action receives, this component only names the action. On a desktop
// the popup is Arco's dropdown, anchored at the pointer; on a phone it stays a
// bottom sheet, which a dropdown anchored to a row cannot be.
import { computed, ref, useId, watch } from 'vue'
import type { FileEntry } from '../../../api/file'
import { useDropdownKeyboard } from '../../../composables/useDropdownKeyboard'
import { UiDropdown, UiDropdownItem } from '../../../components/ui'

interface MenuItem {
  key: string
  label: string
  run: () => void
  danger?: boolean
  disabled?: boolean
  divider?: boolean
}

const props = defineProps<{
  x: number
  y: number
  entry: FileEntry | null
  selectedCount: number
  canPaste: boolean
  clipboardMode: 'copy' | 'cut' | null
  sheet?: boolean
}>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{
  (e: 'open'): void
  (e: 'edit'): void
  (e: 'download'): void
  (e: 'rename'): void
  (e: 'copy'): void
  (e: 'cut'): void
  (e: 'paste'): void
  (e: 'delete'): void
  (e: 'permanent-delete'): void
  (e: 'properties'): void
  (e: 'permissions'): void
  (e: 'compress'): void
  (e: 'extract'): void
  (e: 'new-folder'): void
  (e: 'new-file'): void
  (e: 'upload'): void
  (e: 'refresh'): void
}>()

// One list feeds both forms, so the sheet and the dropdown can never offer
// different actions.
const items = computed<MenuItem[]>(() => {
  const list: MenuItem[] = []
  const add = (
    key: string,
    run: () => void,
    label: string,
    extra: Omit<MenuItem, 'key' | 'run' | 'label'> = {},
  ) => {
    list.push({ key, run, label, ...extra })
  }
  const divider = () => {
    list.push({ key: `divider-${list.length}`, label: '', run: () => {}, divider: true })
  }
  const entry = props.entry
  if (entry) {
    if (entry.dir) add('open', () => emit('open'), '打开')
    else add('edit', () => emit('edit'), '编辑')
    if (!entry.dir) add('download', () => emit('download'), '下载')
    divider()
    add('copy', () => emit('copy'), '复制')
    add('cut', () => emit('cut'), '剪切')
    if (props.selectedCount <= 1) add('rename', () => emit('rename'), '重命名 (F2)')
    divider()
    add('properties', () => emit('properties'), '属性')
    if (props.selectedCount === 1) add('permissions', () => emit('permissions'), '权限与所有者')
    add('compress', () => emit('compress'), '压缩所选')
    if (!entry.dir && props.selectedCount === 1 && isArchive(entry)) {
      add('extract', () => emit('extract'), '解压到…')
    }
    divider()
    const count = props.selectedCount > 1 ? ` ${props.selectedCount} 项` : ''
    add('delete', () => emit('delete'), `删除${count}`, { danger: true })
    add('permanent-delete', () => emit('permanent-delete'), '永久删除…', { danger: true })
  } else {
    add('new-folder', () => emit('new-folder'), '新建文件夹')
    add('new-file', () => emit('new-file'), '新建文件')
    add('upload', () => emit('upload'), '上传文件…')
    add('paste', () => emit('paste'), `粘贴${props.clipboardMode === 'cut' ? '（移动）' : ''}`, {
      disabled: !props.canPaste,
    })
    divider()
    add('refresh', () => emit('refresh'), '刷新')
  }
  return list
})

function run(action: () => void) {
  action()
  visible.value = false
}

function isArchive(entry: FileEntry): boolean {
  return /\.(zip|tar\.gz|tgz)$/i.test(entry.name)
}

// The page opens the menu (v-model:visible) at the pointer, and Arco's dropdown
// positions its popup against its trigger — a zero-size anchor at (x, y) is
// that trigger. Arco ships no menu roles and no key handling, so the roles and
// the element the focus returns to live here, and the roving focus in
// useDropdownKeyboard.
const menuId = `explorer-context-menu-${useId()}`
const origin = ref<HTMLElement | null>(null)

function close(restore = false) {
  if (!visible.value) return
  visible.value = false
  if (restore) restoreFocus()
}

// A keyboard activation unmounts the option that holds the focus; give it back
// to whatever opened the menu. A pointer click (detail >= 1) leaves the focus
// where the browser put it.
function choose(item: MenuItem, event: MouseEvent) {
  run(item.run)
  if (event.detail === 0) restoreFocus()
}

function restoreFocus() {
  if (origin.value?.isConnected) origin.value.focus()
}

// A disabled option carries aria-disabled, so the arrows step over it.
const { onMenuKeydown, focusFirst } = useDropdownKeyboard({
  optionSelector: '[role="menuitem"]:not([aria-disabled="true"])',
  isOpen: () => visible.value,
  close,
})

watch(visible, (value) => {
  if (!value) return
  origin.value = document.activeElement instanceof HTMLElement ? document.activeElement : null
  focusFirst(() => document.getElementById(menuId))
})
</script>

<template>
  <template v-if="sheet">
    <button
      v-if="visible"
      type="button"
      class="sheet-scrim"
      aria-label="关闭菜单"
      @click="visible = false"
    />
    <div v-if="visible" class="menu sheet" role="menu" @contextmenu.prevent>
      <p v-if="entry" class="sheet-title">{{ entry.name }}</p>
      <template v-for="item in items" :key="item.key">
        <span v-if="item.divider" class="sep" role="separator" />
        <button
          v-else
          type="button"
          role="menuitem"
          class="item"
          :class="{ danger: item.danger }"
          :disabled="item.disabled"
          @click="choose(item, $event)"
        >
          {{ item.label }}
        </button>
      </template>
    </div>
  </template>

  <UiDropdown
    v-else
    :id="menuId"
    v-model:popup-visible="visible"
    trigger="contextMenu"
    position="bl"
    :popup-offset="0"
    role="menu"
    :aria-label="entry ? `操作 ${entry.name}` : '目录操作'"
    @keydown="onMenuKeydown"
  >
    <span class="anchor" :style="{ left: `${x}px`, top: `${y}px` }" aria-hidden="true" />
    <template #content>
      <template v-for="item in items" :key="item.key">
        <li v-if="item.divider" class="ui-dropdown-divider" role="separator" />
        <UiDropdownItem
          v-else
          :class="{ 'is-danger': item.danger }"
          :disabled="item.disabled"
          :aria-disabled="item.disabled"
          role="menuitem"
          tabindex="-1"
          @click="choose(item, $event)"
          @contextmenu.prevent
        >
          {{ item.label }}
        </UiDropdownItem>
      </template>
    </template>
  </UiDropdown>
</template>

<style scoped>
/* The desktop popup is Arco's dropdown; the only thing this file positions is
   the zero-size anchor Arco measures the pointer position from. */
.anchor {
  position: fixed;
  width: 0;
  height: 0;
}

/* A phone gets a bottom sheet: a 15-item popover anchored to a row would run
   off the screen, and the sheet keeps every item reachable with one thumb. */
.menu {
  position: fixed;
  z-index: var(--z-popover);
  overflow-y: auto;
  padding: var(--sp-4);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-2);
  box-shadow: var(--shadow-menu);
}
.item {
  display: block;
  width: 100%;
  padding: var(--sp-8) var(--sp-12);
  border: 0;
  border-radius: var(--border-radius-small);
  background: transparent;
  color: var(--color-text-1);
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.item:hover:not(:disabled) { background: var(--color-fill-2); }
.item:disabled { color: var(--color-text-4); cursor: default; }
.item.danger { color: rgb(var(--danger-6)); }
.sep { display: block; height: 1px; margin: var(--sp-4) 0; background: var(--color-border-2); }

.sheet-scrim {
  position: fixed;
  inset: 0;
  z-index: var(--z-lift);
  border: 0;
  background: var(--color-mask-bg);
  /* Same defocus as the modal mask: the sheet is a modal surface on a phone,
     and the page behind it should recede the same way. */
  backdrop-filter: blur(2px);
  animation: explorer-scrim-in 0.16s ease both;
}

.menu.sheet {
  right: var(--sp-8);
  bottom: calc(var(--sp-8) + env(safe-area-inset-bottom));
  left: var(--sp-8);
  top: auto;
  max-height: 68dvh;
  padding: var(--sp-8);
  box-shadow: var(--shadow-overlay);
  animation: explorer-sheet-in 0.18s ease both;
}

.menu.sheet .item {
  padding: var(--sp-12);
  font-size: var(--fs-body);
}

.sheet-title {
  margin: 0 0 var(--sp-4);
  padding: var(--sp-4) var(--sp-12) var(--sp-8);
  overflow-wrap: anywhere;
  border-bottom: 1px solid var(--color-border-2);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@keyframes explorer-sheet-in {
  from { opacity: 0; transform: translateY(var(--sp-8)); }
  to { opacity: 1; transform: none; }
}

@keyframes explorer-scrim-in {
  from { opacity: 0; }
  to { opacity: 1; }
}

/* A sheet has no other state change to fall back on: reduced motion drops the
   fade, the slide and the backdrop blur, and the sheet simply appears. */
@media (prefers-reduced-motion: reduce) {
  .menu,
  .sheet-scrim { animation: none; }

  .sheet-scrim { backdrop-filter: none; }
}
</style>
