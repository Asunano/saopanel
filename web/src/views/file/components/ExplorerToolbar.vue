<script setup lang="ts">
// Explorer's two command rows: history/address/search on top, actions below.
// Every action is an emit; the page owns selection and confirmation.
import { nextTick, ref, watch } from 'vue'
import { UiBreadcrumb, UiBreadcrumbItem, UiButton, UiIcon, UiInput, UiSelect } from '../../../components/ui'

const props = defineProps<{
  currentDir: string
  breadcrumbs: { name: string; path: string }[]
  canBack: boolean
  canForward: boolean
  canUp: boolean
  loading: boolean
  busy: boolean
  selectedCount: number
  hidden: boolean
  view: 'details' | 'list'
  canPaste: boolean
  clipboardMode: 'copy' | 'cut' | null
  searchLoading: boolean
  searchQuery: string
  searchActive?: boolean
}>()
const emit = defineEmits<{
  (e: 'back'): void
  (e: 'forward'): void
  (e: 'up'): void
  (e: 'refresh'): void
  (e: 'navigate', path: string): void
  (e: 'new-folder'): void
  (e: 'new-file'): void
  (e: 'upload'): void
  (e: 'download'): void
  (e: 'copy'): void
  (e: 'cut'): void
  (e: 'paste'): void
  (e: 'rename'): void
  (e: 'delete'): void
  (e: 'properties'): void
  (e: 'permissions'): void
  (e: 'compress'): void
  (e: 'extract'): void
  (e: 'trash'): void
  (e: 'toggle-hidden'): void
  (e: 'view', value: 'details' | 'list'): void
  (e: 'search'): void
  (e: 'clear-search'): void
  (e: 'update:searchQuery', value: string): void
}>()

const viewOptions = [
  { label: '详细信息', value: 'details' },
  { label: '列表', value: 'list' },
]
const address = ref(props.currentDir)
const editing = ref(false)
const root = ref<HTMLElement | null>(null)
watch(() => props.currentDir, (value) => { address.value = value })

function submitAddress() {
  const text = address.value.trim()
  if (text.startsWith('/')) emit('navigate', text)
  editing.value = false
}

// Entering the address editor removes the crumbs, and the edit button with
// them, from the DOM. A keyboard user would be dropped on <body>, so the focus
// follows into the input; a pointer click keeps the old behaviour of leaving
// the focus alone.
function startEditing(followFocus: boolean) {
  editing.value = true
  if (followFocus) void nextTick(() => root.value?.querySelector<HTMLInputElement>('.address input')?.focus())
}

// detail 0 is a keyboard or assistive-technology activation of the edit
// button; detail >= 1 is a pointer click.
function onEditClick(event: MouseEvent) {
  startEditing(event.detail === 0)
}
</script>

<template>
  <header ref="root" class="toolbar">
    <div class="row nav-row">
      <UiButton size="small" :disabled="!canBack" title="后退" @click="emit('back')">←</UiButton>
      <UiButton size="small" :disabled="!canForward" title="前进" @click="emit('forward')">→</UiButton>
      <UiButton size="small" :disabled="!canUp" title="上级" @click="emit('up')">↑</UiButton>
      <UiButton size="small" :loading="loading" title="刷新" @click="emit('refresh')">
        <UiIcon name="refresh" :size="14" />
      </UiButton>
      <div v-if="!editing" class="crumbs" @click="editing = true">
        <!-- The path is Arco's breadcrumb: its items are links, so they take
             the focus and Enter works. The href is the address this page can
             be opened at, which is what a middle click then gets. -->
        <UiBreadcrumb label="当前路径">
          <UiBreadcrumbItem v-for="crumb in breadcrumbs" :key="crumb.path">
            <a
              :href="`?path=${encodeURIComponent(crumb.path)}`"
              :title="crumb.path"
              @click.prevent.stop="emit('navigate', crumb.path)"
            >
              {{ crumb.name === '/' ? '服务器' : crumb.name }}
            </a>
          </UiBreadcrumbItem>
        </UiBreadcrumb>
        <!-- The pencil is the keyboard entry to the address editor: an Arco
             text button, so it takes focus and Enter/Space work. The container
             still opens the editor for a pointer. -->
        <UiButton
          class="edit-hint"
          type="text"
          size="mini"
          title="点击编辑路径"
          aria-label="编辑路径"
          @click.stop="onEditClick"
        >
          ✎
        </UiButton>
      </div>
      <UiInput
        v-else
        v-model="address"
        class="address"
        autocomplete="off"
        placeholder="/绝对路径"
        @press-enter="submitAddress"
        @blur="submitAddress"
      />
      <div class="search">
        <UiInput
          :model-value="searchQuery"
          class="search-input"
          size="small"
          placeholder="在当前目录搜索"
          aria-label="在当前目录搜索"
          @update:model-value="emit('update:searchQuery', String($event))"
          @press-enter="emit('search')"
        />
        <UiButton size="small" :loading="searchLoading" @click="emit('search')">搜索</UiButton>
        <UiButton size="small" @click="emit('clear-search')">清除</UiButton>
      </div>
      <UiButton class="hidden-toggle" size="small" @click="emit('toggle-hidden')">隐藏文件：{{ hidden ? '显示' : '隐藏' }}</UiButton>
      <span class="view-field" role="group" aria-label="视图模式">
        <UiSelect
          :model-value="view"
          :options="viewOptions"
          size="small"
          @change="emit('view', $event as 'details' | 'list')"
        />
      </span>
    </div>
    <div class="row actions">
      <UiButton size="small" :disabled="busy" @click="emit('new-folder')">新建文件夹</UiButton>
      <UiButton size="small" :disabled="busy" @click="emit('new-file')">新建文件</UiButton>
      <UiButton size="small" :disabled="busy" @click="emit('upload')">上传</UiButton>
      <UiButton size="small" :disabled="!canPaste || busy" @click="emit('paste')">
        粘贴{{ clipboardMode === 'cut' ? '（移动）' : '' }}
      </UiButton>
      <span class="divider" />
      <UiButton size="small" @click="emit('trash')">回收站</UiButton>
      <UiButton class="hidden-toggle-mobile" size="small" @click="emit('toggle-hidden')">
        隐藏项：{{ hidden ? '显示' : '隐藏' }}
      </UiButton>
    </div>
    <!-- Row-level actions live at the right of each item; this bar appears only
         for a directory selection and handles the bulk case. While search
         results replace the listing there is no directory selection to act on,
         so the bar is hidden instead of offering actions against hidden rows. -->
    <div v-if="selectedCount > 1 && !searchActive" class="row selection">
      <span class="selection-count">批量操作</span>
      <UiButton size="small" @click="emit('download')">下载</UiButton>
      <span class="divider" />
      <UiButton size="small" @click="emit('copy')">复制</UiButton>
      <UiButton size="small" @click="emit('cut')">剪切</UiButton>
      <UiButton size="small" :disabled="selectedCount !== 1" @click="emit('rename')">重命名</UiButton>
      <UiButton size="small" status="danger" @click="emit('delete')">删除</UiButton>
      <span class="divider" />
      <UiButton size="small" @click="emit('properties')">属性</UiButton>
      <UiButton size="small" :disabled="selectedCount !== 1" @click="emit('permissions')">权限</UiButton>
      <UiButton size="small" @click="emit('compress')">压缩</UiButton>
      <UiButton size="small" :disabled="selectedCount !== 1" @click="emit('extract')">解压</UiButton>
    </div>
  </header>
</template>

<style scoped>
/* The card body is already bg-2 and the hairline is this row's only separator:
   a second background here would paint the same surface twice. */
.toolbar { padding: var(--sp-8) var(--sp-12); border-bottom: 1px solid var(--color-border-2); }
.row { display: flex; align-items: center; gap: var(--sp-4); min-width: 0; }
.row + .row { margin-top: var(--sp-8); }
.actions { flex-wrap: wrap; }
.selection { flex-wrap: wrap; padding-top: var(--sp-4); border-top: 1px dashed var(--color-border-2); }
.selection-count { color: var(--color-text-3); font-size: var(--fs-hint); white-space: nowrap; }
/* The path is a click-to-edit address box, not a second input: the crumbs are
   Arco's breadcrumb and the box around them only shows that the path can be
   edited. The hover fill and the I-beam are that affordance; the real Arco
   input takes over as soon as it is clicked. */
.crumbs {
  display: flex;
  min-width: 0;
  flex: 1;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-4) var(--sp-8);
  border-radius: var(--border-radius-small);
  overflow: auto;
  cursor: text;
}

.crumbs:hover { background: var(--color-fill-1); }
/* The trail stays on one line and the box scrolls, the way the row of buttons
   did; the crumbs themselves are Arco's. */
.crumbs nav { white-space: nowrap; }
/* The pencil only takes the I-beam, which the crumbs handed down before it
   became a button. */
.edit-hint { cursor: text; }
.address { flex: 1; }
.search { display: flex; align-items: center; gap: var(--sp-4); }
.view-field { display: inline-flex; width: 110px; }
.view-field > * { width: 100%; }
.divider { width: 1px; height: 20px; margin: 0 var(--sp-4); background: var(--color-border-2); }
.hidden-toggle-mobile { display: none; }

@media (max-width: 720px) {
  /* Three rows instead of six: grid keeps the four history buttons and the
     breadcrumb on one line, the search owns the next line, and the action
     strip is one swipeable row. Hidden-file and view switches are desktop
     affordances; the topbar node chip replaces the page-level node row. */
  .toolbar { padding: var(--sp-8); }
  .nav-row {
    display: grid;
    grid-template-columns: repeat(4, auto) minmax(0, 1fr);
    align-items: center;
    gap: var(--sp-4);
  }
  .crumbs { grid-column: 5; min-width: 0; }
  .address { grid-column: 5; }
  .search { grid-column: 1 / -1; }
  .search-input { flex: 1 1 auto; min-width: 0; }
  .hidden-toggle,
  .view-field { display: none; }

  .hidden-toggle-mobile { display: inline-flex; order: -1; }
  .actions,
  .selection { flex-wrap: nowrap; overflow-x: auto; padding-bottom: var(--sp-4); }
  .actions > *,
  .selection > * { flex: 0 0 auto; }
  .actions .divider { display: none; }
  .toolbar .ui-button { min-height: var(--control-height); }
}
</style>
