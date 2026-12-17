<script setup lang="ts">
// Trash sheet. Restore is the safe default; purge is a two-click destructive
// action because the approval already carries the destructive risk class and
// the bytes are gone afterwards.
import { computed, ref, watch } from 'vue'
import type { FileTrashEntry } from '../../../api/file'
import { UiAlert, UiButton, UiEmpty, UiModal, UiTable, UiTag } from '../../../components/ui'
import { formatSize, formatTime } from './format'
import { useNarrow } from '../../../composables/useNarrow'

const props = defineProps<{
  entries: FileTrashEntry[]
  keepDays: number
  root: string
  loading: boolean
  busy: boolean
  error: string
}>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{
  (e: 'refresh'): void
  (e: 'restore', id: string): void
  (e: 'purge', id: string): void
  (e: 'clear'): void
}>()

const confirmPurge = ref('')
const confirmClear = ref(false)

watch(visible, (open) => {
  confirmPurge.value = ''
  confirmClear.value = false
  if (open) emit('refresh')
})

function purge(entry: FileTrashEntry) {
  if (confirmPurge.value !== entry.id) {
    confirmPurge.value = entry.id
    return
  }
  confirmPurge.value = ''
  emit('purge', entry.id)
}

function clearAll() {
  if (!confirmClear.value) {
    confirmClear.value = true
    return
  }
  confirmClear.value = false
  emit('clear')
}

const desktopColumns = [
  { title: '原路径', dataIndex: 'original_path', slotName: 'path', width: 360 },
  { title: '类型', dataIndex: 'dir', slotName: 'kind', width: 80 },
  { title: '大小', dataIndex: 'size', slotName: 'size', width: 90 },
  { title: '删除时间', dataIndex: 'deleted_at', slotName: 'deleted', width: 170 },
  { title: '过期时间', dataIndex: 'expires_at', slotName: 'expires', width: 170 },
  { title: '操作', dataIndex: 'id', slotName: 'actions', width: 160 },
]
const narrow = useNarrow()
// The dialog is capped to the viewport; on a phone only the path and the two
// actions fit, the dates stay in the desktop table.
const mobileColumns = [
  { title: '原路径', dataIndex: 'original_path', slotName: 'path' },
  { title: '操作', dataIndex: 'id', slotName: 'actions', width: 150 },
]
const columns = computed(() => (narrow.value ? mobileColumns : desktopColumns))
const scroll = computed(() => ({ x: '100%', minWidth: narrow.value ? 0 : 1030 }))
</script>

<template>
  <UiModal :visible="visible" title="回收站" :width="1080" :footer="false" :busy="busy" @cancel="visible = false">
    <div class="meta">
      <span>保留 {{ keepDays }} 天；过期条目在启动或打开回收站时自动清理。</span>
      <span class="mono">{{ root }}</span>
    </div>
    <UiAlert type="warning" title="彻底删除不可恢复">
      优先使用“恢复”。彻底删除单条或清空回收站都会永久移除数据；操作仍会写审批与审计。
    </UiAlert>
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
    <div class="scroll">
      <UiTable
        :columns="columns"
        :data="entries"
        :loading="loading"
        :pagination="false"
        :scroll="scroll"
        row-key="id"
        size="small"
        stripe
      >
        <template #empty>
          <UiEmpty description="回收站是空的">
            <p class="hint">删除的文件会先进入这里，默认保留 7 天。</p>
          </UiEmpty>
        </template>
        <template #path="{ record }">
          <span class="mono path">{{ record.original_path }}</span>
        </template>
        <template #kind="{ record }">
          <UiTag size="small" :color="record.dir ? 'arcoblue' : 'gray'">
            {{ record.dir ? '目录' : '文件' }}
          </UiTag>
        </template>
        <template #size="{ record }">{{ formatSize(record.size, record.dir) }}</template>
        <template #deleted="{ record }">{{ formatTime(record.deleted_at) }}</template>
        <template #expires="{ record }">{{ formatTime(record.expires_at) }}</template>
        <template #actions="{ record }">
          <div class="actions">
            <UiButton size="small" type="primary" :disabled="busy" @click="emit('restore', record.id)">
              恢复
            </UiButton>
            <UiButton
              size="small"
              status="danger"
              :disabled="busy"
              @click="purge(record)"
            >
              {{ confirmPurge === record.id ? '确认彻底删除' : '彻底删除' }}
            </UiButton>
          </div>
        </template>
      </UiTable>
    </div>
    <div class="footer">
      <UiButton :loading="loading" @click="emit('refresh')">刷新</UiButton>
      <UiButton status="danger" :disabled="busy || !entries.length" @click="clearAll">
        {{ confirmClear ? '确认清空回收站' : '清空回收站' }}
      </UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.meta {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: var(--sp-8);
  margin-bottom: var(--sp-12);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.scroll {
  max-width: 100%;
  overflow-x: auto;
}

.path {
  word-break: break-all;
}

.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.footer {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}
</style>
