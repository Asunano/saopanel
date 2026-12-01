<script setup lang="ts">
// The listing. Directories sort first; the name is the open/preview control
// and the row actions open the write tools, each one approved by the page.
// A row never grows more than three visible controls; the rest live in the
// "more" sheet so a phone does not turn every row into a button wall.
import { ref } from 'vue'
import { downloadUrl, type FileEntry } from '../../../api/file'
import { UiButton, UiEmpty, UiIcon, UiTable, UiTag } from '../../../components/ui'
import FileActionsModal from './FileActionsModal.vue'
import { formatSize, formatTime } from './format'

const props = defineProps<{
  entries: FileEntry[]
  loading: boolean
  writable: boolean
  busy: boolean
  selected: (string | number)[]
}>()
const emit = defineEmits<{
  (e: 'open', entry: FileEntry): void
  (e: 'drop', files: File[]): void
  (e: 'edit', entry: FileEntry): void
  (e: 'rename', entry: FileEntry): void
  (e: 'copy', entry: FileEntry): void
  (e: 'move', entry: FileEntry): void
  (e: 'delete', entry: FileEntry): void
  (e: 'permission', entry: FileEntry): void
  (e: 'extract', entry: FileEntry): void
  (e: 'update:selected', keys: (string | number)[]): void
}>()

const moreOpen = ref(false)
const moreEntry = ref<FileEntry | null>(null)
const dragging = ref(false)

function openMore(entry: FileEntry) {
  moreEntry.value = entry
  moreOpen.value = true
}

const rowSelection = {
  type: 'checkbox' as const,
  showCheckedAll: true,
}

function selectKeys(keys: (string | number)[]) {
  emit('update:selected', keys)
}

function hasFiles(event: DragEvent): boolean {
  return Array.from(event.dataTransfer?.types ?? []).includes('Files')
}

function onDragEnter(event: DragEvent) {
  if (!props.writable || props.busy || !hasFiles(event)) return
  dragging.value = true
}

function onDragOver(event: DragEvent) {
  if (!event.dataTransfer) return
  event.dataTransfer.dropEffect = props.writable && !props.busy ? 'copy' : 'none'
}

function onDragLeave(event: DragEvent) {
  const current = event.currentTarget as HTMLElement | null
  const next = event.relatedTarget as Node | null
  if (current && next && current.contains(next)) return
  dragging.value = false
}

function onDrop(event: DragEvent) {
  dragging.value = false
  if (!props.writable || props.busy) return
  const files = Array.from(event.dataTransfer?.files ?? [])
  if (files.length) emit('drop', files)
}

const columns = [
  { title: '名称', dataIndex: 'name', slotName: 'name', width: 360 },
  { title: '类型', dataIndex: 'dir', slotName: 'kind', width: 90 },
  { title: '大小', dataIndex: 'size', slotName: 'size', width: 110 },
  { title: '权限', dataIndex: 'mode', slotName: 'mode', width: 100 },
  { title: '修改时间', dataIndex: 'mod_time', slotName: 'modTime', width: 180 },
  { title: '操作', dataIndex: 'path', slotName: 'actions', width: 220 },
]
</script>

<template>
  <div
    class="file-drop"
    @dragenter.prevent="onDragEnter"
    @dragover.prevent="onDragOver"
    @dragleave="onDragLeave"
    @drop.prevent="onDrop"
  >
    <div class="file-table-scroll">
      <UiTable
        :columns="columns"
        :data="entries"
        :loading="loading"
        :pagination="false"
        :scroll="{ x: '100%', minWidth: 1060 }"
        :bordered="false"
        :row-selection="rowSelection"
        :selected-keys="selected"
        row-key="path"
        stripe
        @update:selected-keys="selectKeys"
      >
        <template #empty>
          <UiEmpty description="这个目录还是空的">
            <p class="empty-hint">
              {{
                writable
                  ? '拖拽文件到此区域，或使用上方的“上传文件”按钮。'
                  : '当前目录只读，没有可显示的条目。'
              }}
            </p>
          </UiEmpty>
        </template>

        <template #name="{ record }">
          <button type="button" class="name" @click="emit('open', record)">
            <UiIcon :name="record.dir ? 'folder' : 'file-text'" />
            <span class="mono">{{ record.name }}</span>
          </button>
        </template>

        <template #kind="{ record }">
          <UiTag size="small" :color="record.dir ? 'arcoblue' : 'gray'">
            {{ record.dir ? '目录' : '文件' }}
          </UiTag>
        </template>

        <template #size="{ record }">{{ formatSize(record.size, record.dir) }}</template>

        <template #mode="{ record }">
          <code class="mono">{{ record.mode ?? '—' }}</code>
        </template>

        <template #modTime="{ record }">{{ formatTime(record.mod_time) }}</template>

        <template #actions="{ record }">
          <div class="actions">
            <UiButton v-if="record.dir" size="small" type="primary" @click="emit('open', record)">
              进入
            </UiButton>
            <template v-else>
              <UiButton size="small" type="primary" @click="emit('open', record)">预览</UiButton>
              <UiButton size="small" :href="downloadUrl(record.path)">下载</UiButton>
            </template>
            <UiButton
              v-if="writable"
              size="small"
              :disabled="busy"
              @click="openMore(record)"
            >
              更多
            </UiButton>
          </div>
        </template>
      </UiTable>
    </div>

    <div v-if="dragging" class="drop-overlay" role="status">
      <UiIcon name="folder" :size="24" />
      <span>松开鼠标，上传到当前目录</span>
    </div>
  </div>

  <FileActionsModal
    v-model:visible="moreOpen"
    :entry="moreEntry"
    @edit="emit('edit', $event)"
    @rename="emit('rename', $event)"
    @copy="emit('copy', $event)"
    @move="emit('move', $event)"
    @delete="emit('delete', $event)"
    @permission="emit('permission', $event)"
    @extract="emit('extract', $event)"
  />
</template>

<style scoped>
/* Arco keeps the table fluid; on a phone that squeezes every column into a few characters, so the table gets a readable floor and the wrapper, not the document, scrolls sideways. */
.file-drop {
  position: relative;
  min-width: 0;
  max-width: 100%;
}

.file-table-scroll {
  max-width: 100%;
  overflow-x: auto;
  overscroll-behavior-x: contain;
}

.file-table-scroll :deep(table) {
  min-width: 960px;
}

.name {
  display: inline-flex;
  align-items: center;
  gap: var(--sp-8);
  max-width: 360px;
  padding: 0;
  border: 0;
  background: none;
  color: rgb(var(--primary-6));
  cursor: pointer;
  font: inherit;
  text-align: left;
}

.name:hover {
  text-decoration: underline;
}

.name .mono {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.empty-hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.drop-overlay {
  position: absolute;
  inset: 0;
  z-index: 2;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: var(--sp-8);
  border: 1px dashed rgb(var(--primary-6));
  background: var(--color-bg-2);
  color: rgb(var(--primary-6));
  font-size: var(--fs-body);
  pointer-events: none;
}

@media (max-width: 720px) {
  .name {
    align-items: flex-start;
    max-width: none;
  }

  .name .mono {
    overflow: visible;
    overflow-wrap: anywhere;
    text-overflow: clip;
    white-space: normal;
  }
}
</style>
