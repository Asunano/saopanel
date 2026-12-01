<script setup lang="ts">
// The row's secondary actions. Keeping them in a sheet means the table has
// one predictable "more" entry instead of six small buttons per row, and the
// destructive one still hands off to the typed-path confirmation.
import { computed } from 'vue'
import type { FileEntry } from '../../../api/file'
import { UiButton, UiModal } from '../../../components/ui'

const props = defineProps<{ entry: FileEntry | null }>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{
  (e: 'edit', entry: FileEntry): void
  (e: 'rename', entry: FileEntry): void
  (e: 'copy', entry: FileEntry): void
  (e: 'move', entry: FileEntry): void
  (e: 'delete', entry: FileEntry): void
  (e: 'permission', entry: FileEntry): void
  (e: 'extract', entry: FileEntry): void
}>()

const isFile = computed(() => !!props.entry && !props.entry.dir)
const isArchive = computed(
  () => isFile.value && /\.(zip|tar\.gz|tgz)$/i.test(props.entry?.name ?? ''),
)

function pick(kind: 'edit' | 'rename' | 'copy' | 'move' | 'delete' | 'permission' | 'extract') {
  const entry = props.entry
  if (!entry) return
  visible.value = false
  if (kind === 'edit') emit('edit', entry)
  else if (kind === 'rename') emit('rename', entry)
  else if (kind === 'copy') emit('copy', entry)
  else if (kind === 'move') emit('move', entry)
  else if (kind === 'permission') emit('permission', entry)
  else if (kind === 'extract') emit('extract', entry)
  else emit('delete', entry)
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="entry ? `更多操作 · ${entry.name}` : '更多操作'"
    :width="520"
    :footer="false"
    @cancel="visible = false"
  >
    <div v-if="entry" class="target">
      <span class="kind">{{ entry.dir ? '目录' : '文件' }}</span>
      <span class="mono">{{ entry.path }}</span>
    </div>
    <div class="actions">
      <UiButton v-if="isFile" long @click="pick('edit')">编辑内容</UiButton>
      <UiButton long @click="pick('rename')">重命名</UiButton>
      <UiButton long @click="pick('copy')">复制到…</UiButton>
      <UiButton long @click="pick('move')">移动到…</UiButton>
      <UiButton v-if="isArchive" long @click="pick('extract')">解压…</UiButton>
      <UiButton long @click="pick('permission')">权限与所有者…</UiButton>
      <UiButton long status="danger" @click="pick('delete')">删除</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.target {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: var(--sp-8);
  margin-bottom: var(--sp-16);
  color: var(--color-text-2);
  word-break: break-all;
}

.kind {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  min-width: 0;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}
</style>
