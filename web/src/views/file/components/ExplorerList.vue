<script setup lang="ts">
// The right pane's details/list table. It owns row geometry, mouse selection
// and drag sources; the page owns what an action means.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { FileEntry } from '../../../api/file'
import { EmptyState, UiButton, UiIcon, UiSkeleton, UiTag } from '../../../components/ui'
import { baseName, formatSize, formatTime, formatTimeShort, type SortKey } from '../useFileExplorer'

const props = defineProps<{
  entries: FileEntry[]
  selected: string[]
  loading: boolean
  loadingMore: boolean
  busy: boolean
  view: 'details' | 'list'
  hasMore: boolean
  total: number
  currentDir: string
  sortKey: SortKey
  sortDir: 1 | -1
  hidden: boolean; hiddenCount: number
}>()
const emit = defineEmits<{
  (e: 'select', entry: FileEntry, event: MouseEvent): void
  (e: 'toggle', entry: FileEntry): void
  (e: 'open', entry: FileEntry): void
  (e: 'context', entry: FileEntry | null, event: MouseEvent): void
  (e: 'sort', key: SortKey): void
  (e: 'load-more'): void
  (e: 'upload-files', files: File[], dest?: string): void
  (e: 'move-paths', dest: string, paths: string[]): void
  (e: 'select-all'): void
  (e: 'clear-selection'): void
  (e: 'menu', entry: FileEntry, rect: { left: number; right: number; top: number; bottom: number }): void
  (e: 'toggle-hidden'): void; // opening dot entries from the empty-state CTA
}>()

// The details table has seven columns and no room for them on a phone: below
// 720px the row keeps name + time, which is what an operator acts on.
const narrow = ref(typeof window !== 'undefined' && window.matchMedia('(max-width: 720px)').matches)
let media: MediaQueryList | null = null
const showDetails = computed(() => props.view === 'details' && !narrow.value)

function syncNarrow(event?: MediaQueryListEvent) {
  narrow.value = event ? event.matches : Boolean(media?.matches)
}

onMounted(() => {
  media = window.matchMedia('(max-width: 720px)')
  syncNarrow()
  media.addEventListener('change', syncNarrow)
})

onBeforeUnmount(() => media?.removeEventListener('change', syncNarrow))

const selectedSet = computed(() => new Set(props.selected))
const allSelected = computed(() => props.entries.length > 0 && props.entries.every((entry) => selectedSet.value.has(entry.path)))
const someSelected = computed(() => props.entries.some((entry) => selectedSet.value.has(entry.path)))
const internalMime = 'application/x-saopanel-paths'

// The header checkbox mirrors the browser select-all contract: checked selects
// every row, checked again clears them, and a partial selection shows the
// native indeterminate mark instead of pretending the directory is fully
// selected.
function toggleAll() {
  if (allSelected.value) emit('clear-selection')
  else emit('select-all')
}

function sortMark(key: SortKey): string {
  if (props.sortKey !== key) return ''
  return props.sortDir === 1 ? ' ↑' : ' ↓'
}

// aria-sort belongs on the column header (the element with the columnheader
// role), not on the button inside it: it tells assistive tech which column the
// table is ordered by, and in which direction.
function ariaSort(key: SortKey): 'ascending' | 'descending' | 'none' {
  if (props.sortKey !== key) return 'none'
  return props.sortDir === 1 ? 'ascending' : 'descending'
}

function onDragStart(event: DragEvent, entry: FileEntry) {
  const paths = selectedSet.value.has(entry.path) ? props.selected : [entry.path]
  event.dataTransfer?.setData(internalMime, JSON.stringify(paths))
  if (event.dataTransfer) event.dataTransfer.effectAllowed = 'move'
}

function pathsOf(event: DragEvent): string[] {
  const raw = event.dataTransfer?.getData(internalMime)
  if (!raw) return []
  try {
    return JSON.parse(raw) as string[]
  } catch {
    return []
  }
}

function onDragOver(event: DragEvent) {
  if (event.dataTransfer) event.dataTransfer.dropEffect = 'move'
  event.preventDefault()
}

function onDrop(event: DragEvent) {
  const files = Array.from(event.dataTransfer?.files ?? [])
  if (files.length) {
    event.preventDefault()
    emit('upload-files', files)
    return
  }
  const paths = pathsOf(event)
  if (paths.length) {
    event.preventDefault()
    emit('move-paths', props.currentDir, paths)
  }
}

function onRowDrop(event: DragEvent, entry: FileEntry) {
  if (!entry.dir) return
  const files = Array.from(event.dataTransfer?.files ?? [])
  if (files.length) {
    event.preventDefault()
    event.stopPropagation()
    // The row is a drop destination of its own: an external file lands in the
    // folder it was dropped on, not in the listing's current directory.
    emit('upload-files', files, entry.path)
    return
  }
  const paths = pathsOf(event)
  if (paths.filter((path) => path !== entry.path).length) {
    event.preventDefault()
    event.stopPropagation()
    emit('move-paths', entry.path, paths.filter((path) => path !== entry.path))
  }
}

// Touch has no reliable double click: on a phone the name cell is the open
// target (folder navigates, file previews), while the checkbox still selects.
function onMenu(entry: FileEntry, event: MouseEvent) {
  event.stopPropagation()
  const target = event.currentTarget as HTMLElement
  emit('menu', entry, target.getBoundingClientRect())
}

function onNameClick(entry: FileEntry, event: MouseEvent) {
  if (!narrow.value) return
  event.stopPropagation()
  emit('open', entry)
}

// The name is the row's keyboard entry point for "open". It is a role=button
// span rather than a <button> because a button is an atomic inline box: the
// cell's text-overflow would stop ellipsizing a long name, and the link marker
// and the sensitive tag that follow it would be pushed out of the clipped cell.
function onNameKey(entry: FileEntry, event: KeyboardEvent) {
  if (event.key !== 'Enter' && event.key !== ' ') return
  event.preventDefault()
  // The page opens the selected row on Enter at window level; the row's own
  // name must not open a second time.
  event.stopPropagation()
  keyboardOpen(entry)
}

// A click that no pointer produced (an assistive technology activating the
// button) is an activation, so it opens. A real click keeps the mouse
// contract: select through the row on desktop, open on a phone via onNameClick.
function onNameActivate(entry: FileEntry, event: MouseEvent) {
  if (event.detail !== 0) return
  event.stopPropagation()
  keyboardOpen(entry)
}

// Opening a folder replaces the listing, which destroys the name that had the
// focus. When the new listing is in, the focus goes to the first row's name so
// the keyboard stays in the table. A pointer open is untouched, and a file
// opens the editor, which takes the focus itself.
const root = ref<HTMLElement | null>(null)
const reopen = ref(false)

function keyboardOpen(entry: FileEntry) {
  if (entry.dir) reopen.value = true
  emit('open', entry)
}

watch(() => props.loading, (loading) => {
  if (loading || !reopen.value) return
  reopen.value = false
  void nextTick(() => {
    const current = document.activeElement
    // Only when the focus was dropped (or is still in the table): a user who
    // moved on while the listing loaded keeps their place.
    if (current && current !== document.body && !root.value?.contains(current)) return
    root.value?.querySelector<HTMLElement>('.table tbody tr .name .label')?.focus()
  })
})

function onScroll(event: Event) {
  const el = event.target as HTMLElement
  if (el.scrollTop + el.clientHeight >= el.scrollHeight - 160 && props.hasMore) emit('load-more')
}
</script>

<template>
  <div ref="root" class="list" @dragover="onDragOver" @drop="onDrop" @click.self="emit('context', null, $event)">
    <div v-if="loading" class="state"><UiSkeleton :rows="8" /></div>
    <EmptyState
      v-else-if="!entries.length"
      kind="empty"
      :title="hiddenCount > 0 && !hidden ? '没有可见文件' : '这个文件夹是空的'" :reason="hiddenCount > 0 && !hidden ? '这里只有以 . 开头的隐藏项（例如 .ssh、.bashrc）；终端 ls 也默认不显示它们。' : '可以新建文件夹或文件，也可以把文件拖到这里上传。'"
      :next="hiddenCount > 0 && !hidden ? `发现 ${hiddenCount} 个隐藏项` : ''"
    >
      <template v-if="hiddenCount > 0 && !hidden" #actions><UiButton type="primary" @click="emit('toggle-hidden')">显示 {{ hiddenCount }} 个隐藏项</UiButton></template>
    </EmptyState>
    <div
      v-else
      class="scroll"
      @scroll="onScroll"
      @click.self="emit('context', null, $event)"
      @contextmenu.self.prevent="emit('context', null, $event)"
    >
      <table class="table">
        <thead>
          <tr>
            <th class="check">
              <input
                type="checkbox"
                :checked="allSelected"
                :indeterminate="someSelected && !allSelected"
                :aria-label="allSelected ? '取消全选' : '全选'"
                @change="toggleAll"
              />
            </th>
            <!-- The cell keeps the pointer target: a click anywhere in it sorts.
                 The button inside is what the keyboard focuses, and its native
                 click (Enter, Space or a pointer) bubbles to the same handler,
                 so one press is one sort. -->
            <th class="name" :aria-sort="ariaSort('name')" @click="emit('sort', 'name')">
              <button type="button" class="sort">名称<span aria-hidden="true">{{ sortMark('name') }}</span></button>
            </th>
            <th v-if="showDetails" class="size" :aria-sort="ariaSort('size')" @click="emit('sort', 'size')">
              <button type="button" class="sort">大小<span aria-hidden="true">{{ sortMark('size') }}</span></button>
            </th>
            <th v-if="showDetails" class="type" :aria-sort="ariaSort('type')" @click="emit('sort', 'type')">
              <button type="button" class="sort">类型<span aria-hidden="true">{{ sortMark('type') }}</span></button>
            </th>
            <th class="time" :aria-sort="ariaSort('mod_time')" @click="emit('sort', 'mod_time')">
              <button type="button" class="sort">修改时间<span aria-hidden="true">{{ sortMark('mod_time') }}</span></button>
            </th>
            <th v-if="showDetails" class="perm" :aria-sort="ariaSort('perm')" @click="emit('sort', 'perm')">
              <button type="button" class="sort">权限<span aria-hidden="true">{{ sortMark('perm') }}</span></button>
            </th>
            <th v-if="showDetails" class="owner">所有者</th>
            <th class="actions" aria-label="操作"></th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="entry in entries"
            :key="entry.path"
            :class="{ selected: selectedSet.has(entry.path), folder: entry.dir }"
            draggable="true"
            @dragstart="onDragStart($event, entry)"
            @dragover="entry.dir && onDragOver($event)"
            @drop="onRowDrop($event, entry)"
            @click="emit('select', entry, $event)"
            @dblclick="emit('open', entry)"
            @contextmenu.prevent="emit('context', entry, $event)"
          >
            <td class="check" @click.stop>
              <input
                type="checkbox"
                :checked="selectedSet.has(entry.path)"
                :aria-label="`选择 ${entry.name}`"
                @change="emit('toggle', entry)"
              />
            </td>
            <td class="name" @click="onNameClick(entry, $event)">
              <span class="icon"><UiIcon :name="entry.dir ? 'folder' : 'file-text'" :size="14" /></span>
              <!-- Focusable so the keyboard can open the row from its name;
                   the pointer keeps the row's own click and double click. -->
              <span
                class="label"
                role="button"
                tabindex="0"
                :title="entry.link_target || entry.path"
                @keydown="onNameKey(entry, $event)"
                @click="onNameActivate(entry, $event)"
              >{{ entry.name }}</span>
              <span v-if="entry.symlink" class="link" title="符号链接">↪</span>
              <UiTag
                v-if="entry.sensitive"
                class="sensitive"
                size="small"
                color="red"
                title="敏感文件：密钥、密码或面板 secret"
              >
                敏感
              </UiTag>
            </td>
            <td v-if="showDetails" class="size mono">{{ entry.dir ? '—' : formatSize(entry.size) }}</td>
            <td v-if="showDetails" class="type">{{ entry.symlink ? '链接' : entry.dir ? '文件夹' : '文件' }}</td>
            <td class="time">{{ narrow ? formatTimeShort(entry.mod_time) : formatTime(entry.mod_time) }}</td>
            <td v-if="showDetails" class="perm mono">{{ entry.perm }}</td>
            <td v-if="showDetails" class="owner mono">{{ entry.uid }}:{{ entry.gid }}</td>
            <td class="actions" @click.stop>
              <UiButton
                class="row-menu"
                type="text"
                size="mini"
                :aria-label="`操作 ${entry.name}`"
                aria-haspopup="menu"
                title="操作"
                @click="onMenu(entry, $event)"
              >
                <UiIcon name="more" :size="14" />
              </UiButton>
            </td>
          </tr>
        </tbody>
      </table>
      <div class="more">
        <UiButton v-if="hasMore" size="small" :loading="loadingMore" @click="emit('load-more')">
          加载更多（已显示 {{ entries.length }}/{{ total }}）
        </UiButton>
        <span v-else class="hint">已显示全部 {{ entries.length }} 项</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.list { display: flex; min-height: 0; flex: 1; flex-direction: column; overflow: hidden; }
.state { padding: var(--sp-16); }
.scroll { min-height: 0; flex: 1; overflow: auto; }
.table { width: 100%; border-collapse: collapse; table-layout: fixed; }
/* A file listing needs a sticky header, drag sources and a column set that
   shrinks on a phone, so it is a hand-built table rather than <UiTable>. What
   it must not do is invent its own table skin: the header surface and the
   hover fill are the tokens Arco paints its own table with (neutral-2 for the
   header, fill-1 for a hovered row), so the two table kinds in the panel read
   as one. */
th {
  position: sticky;
  top: 0;
  z-index: var(--z-local);
  padding: var(--sp-8) var(--sp-8);
  border-bottom: 1px solid var(--color-border-2);
  background: var(--color-neutral-2);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  font-weight: 500;
  text-align: left;
  cursor: pointer;
  user-select: none;
}
td { padding: var(--sp-8) var(--sp-8); border-bottom: 1px solid var(--color-border-2); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
/* The sort control is a real button so that Enter and Space work, but it must
   not restyle the header: it takes the cell's type, colour and alignment, and
   adds no box of its own. */
.sort {
  padding: 0;
  border: 0;
  background: transparent;
  color: inherit;
  font: inherit;
  text-align: inherit;
  cursor: pointer;
}
tbody tr { touch-action: manipulation; }
tbody tr:hover { background: var(--color-fill-1); }
tbody tr.selected { background: var(--color-primary-light-1); }
tbody tr.folder .label { font-weight: 500; }
.check { width: 36px; }
.name { width: auto; }
.size { width: 100px; text-align: right; }
.type { width: 90px; }
/* toLocaleString() is as long as "12/12/2026, 10:50:56 AM" in an en-US
   browser, which does not fit 180px and loses the seconds to an ellipsis. */
.time { width: var(--size-220); }
.perm { width: 90px; }
.owner { width: 100px; }
.actions { width: var(--sp-32); text-align: right; }
.name .icon { display: inline-flex; vertical-align: middle; margin-right: var(--sp-4); color: rgb(var(--primary-6)); }
.name .label { vertical-align: middle; }
.link { margin-left: var(--sp-4); color: var(--color-text-3); }
/* Arco paints the pill; only its place in the name cell is ours. */
.sensitive { margin-left: var(--sp-4); vertical-align: middle; }
.more { display: flex; justify-content: center; padding: var(--sp-12); }

@media (max-width: 720px) {
  .time { width: var(--size-120); }
  .check { width: var(--sp-32); }
  .actions { width: var(--sp-32); }
  .row-menu { width: var(--sp-32); height: var(--sp-32); }
  th,
  td { padding: var(--sp-8) var(--sp-4); }
  .name .icon { margin-right: var(--sp-4); }
}
</style>
