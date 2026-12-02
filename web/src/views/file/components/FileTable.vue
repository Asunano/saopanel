<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { downloadUrl, type FileEntry } from '../../../api/file'
import {
  EmptyState,
  TableFooter,
  UiButton,
  UiIcon,
  UiSkeleton,
  UiTable,
} from '../../../components/ui'
import FileActionsModal from './FileActionsModal.vue'
import FileCardList from './FileCardList.vue'
import FileGrid from './FileGrid.vue'
import { formatSize, formatTime } from './format'

const props = defineProps<{
  entries: FileEntry[]
  loading: boolean
  writable: boolean
  busy: boolean
  selected: (string | number)[]
  view: 'list' | 'grid'
  unavailable?: boolean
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
  (e: 'upload-request'): void
  (e: 'mkdir-request'): void
  (e: 'compress'): void
  (e: 'update:selected', keys: (string | number)[]): void
}>()

const moreOpen = ref(false)
const moreEntry = ref<FileEntry | null>(null)
const dragging = ref(false)
const mobileQuery = window.matchMedia('(max-width: 720px)')
const mobile = ref(mobileQuery.matches)

function syncMobile() {
  mobile.value = mobileQuery.matches
}

onMounted(() => mobileQuery.addEventListener('change', syncMobile))
onBeforeUnmount(() => mobileQuery.removeEventListener('change', syncMobile))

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

const directoryCount = computed(() => props.entries.filter((entry) => entry.dir).length)
const fileCount = computed(() => props.entries.length - directoryCount.value)
const totalSize = computed(() =>
  props.entries.reduce((sum, entry) => sum + (entry.dir ? 0 : Math.max(0, entry.size)), 0),
)
const columns = [
  { title: '名称', dataIndex: 'name', slotName: 'name', width: 360 },
  { title: '大小', dataIndex: 'size', slotName: 'size', width: 100 },
  { title: '权限', dataIndex: 'mode', slotName: 'mode', width: 130 },
  { title: '修改时间', dataIndex: 'mod_time', slotName: 'modTime', width: 170 },
  { title: '操作', dataIndex: 'path', slotName: 'actions', width: 160 },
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
    <div class="file-view">
      <div v-if="loading && !entries.length" class="loading-pane">
        <UiSkeleton :animation="true" />
      </div>
      <div v-else-if="!entries.length" class="empty-pane">
        <EmptyState
          :title="unavailable ? '无法读取允许访问的目录' : '这个目录还是空的'"
          :reason="unavailable ? '目录根列表没有加载成功。' : '当前目录没有可显示的文件或子目录。'"
          :next="unavailable ? '检查 panel.yaml 的 policy 段落，然后点击重新读取目录。' : '拖拽文件到此区域，或使用上方的上传与新建按钮。'"
        >
          <template v-if="!unavailable" #actions>
            <UiButton v-if="writable" type="primary" @click="emit('upload-request')">
              上传文件
            </UiButton>
            <UiButton v-if="writable" @click="emit('mkdir-request')">新建文件夹</UiButton>
            <span v-if="!writable" class="hint">当前目录只读。</span>
          </template>
        </EmptyState>
      </div>
      <div v-else-if="view === 'grid'" class="file-grid-scroll">
        <FileGrid
          :entries="entries"
          :selected="selected"
          :writable="writable"
          :busy="busy"
          @open="emit('open', $event)"
          @more="openMore"
          @update:selected="selectKeys"
        />
      </div>
      <div v-else class="file-list-area">
        <p class="scroll-hint">窄屏可左右滑动查看完整列</p>
        <div v-if="mobile" class="file-card-scroll">
          <FileCardList
            :entries="entries"
            :selected="selected"
            :writable="writable"
            :busy="busy"
            @open="emit('open', $event)"
            @more="openMore"
            @update:selected="selectKeys"
          />
        </div>
        <div v-else class="file-table-scroll">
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
            <template #name="{ record }">
              <button type="button" class="name" @click="emit('open', record)">
                <UiIcon :name="record.dir ? 'folder' : 'file-text'" />
                <span class="mono">{{ record.name }}</span>
              </button>
            </template>

            <template #size="{ record }">{{ formatSize(record.size, record.dir) }}</template>

            <template #mode="{ record }">
              <code class="mono">{{ record.mode ?? record.perm ?? '—' }}</code>
            </template>

            <template #modTime="{ record }">{{ formatTime(record.mod_time) }}</template>

            <template #actions="{ record }">
              <div class="actions">
                <UiButton v-if="record.dir" size="small" type="primary" @click="emit('open', record)">
                  进入
                </UiButton>
                <UiButton v-else size="small" type="primary" :href="downloadUrl(record.path)">
                  下载
                </UiButton>
                <UiButton v-if="writable" size="small" :disabled="busy" @click="openMore(record)">
                  更多
                </UiButton>
              </div>
            </template>
          </UiTable>
        </div>
      </div>
    </div>

    <div v-if="selected.length" class="batch-bar" role="status">
      <span>已选 {{ selected.length }} 项</span>
      <UiButton size="small" :disabled="!writable || busy" @click="emit('compress')">
        压缩所选
      </UiButton>
      <UiButton size="small" @click="emit('update:selected', [])">清空选择</UiButton>
    </div>

    <TableFooter
      :total="entries.length"
      :shown="entries.length"
      :selection-count="selected.length"
      selection-label="项"
      displayed-only
    >
      <template #summary>
        <span>{{ directoryCount }} 个目录 · {{ fileCount }} 个文件 · {{ formatSize(totalSize) }}</span>
      </template>
    </TableFooter>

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
.file-drop {
  position: relative;
  display: flex;
  min-width: 0;
  max-width: 100%;
  min-height: 0;
  flex: 1;
  flex-direction: column;
}

.file-view {
  display: flex;
  min-height: 0;
  flex: 1;
  flex-direction: column;
}

.file-grid-scroll,
.file-table-scroll,
.file-card-scroll {
  height: 100%;
  max-width: 100%;
  overflow: auto;
  overscroll-behavior: contain;
}

.file-table-scroll {
  overflow-x: auto;
}

.file-table-scroll :deep(table) {
  min-width: 960px;
}

.file-list-area {
  display: flex;
  min-height: 0;
  flex: 1;
  flex-direction: column;
}

.scroll-hint {
  display: none;
  margin: 0 0 var(--sp-8);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.loading-pane,
.empty-pane {
  display: flex;
  height: 100%;
  align-items: center;
  justify-content: center;
  padding: var(--sp-16);
}

.batch-bar {
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin-top: var(--sp-8);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid rgba(var(--primary-6), 0.3);
  border-radius: var(--border-radius-medium);
  background: rgba(var(--primary-6), 0.06);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.name {
  display: inline-flex;
  max-width: 360px;
  align-items: center;
  gap: var(--sp-8);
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

.mono {
  font-family: var(--font-family-code);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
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
  .scroll-hint {
    display: none;
  }

  .name {
    max-width: none;
    align-items: flex-start;
  }

  .name .mono {
    overflow: visible;
    overflow-wrap: anywhere;
    text-overflow: clip;
    white-space: normal;
  }
}

@media (min-width: 721px) and (max-width: 1400px) {
  .scroll-hint {
    display: block;
  }
}
</style>
