<script setup lang="ts">
// One dialog for the four path-shaped writes. mkdir and rename take a bare
// name (the page joins it to the parent); copy and move take a full path so a
// cross-directory move is possible. The page runs the approved write and
// closes the dialog on success.
import { computed, ref, watch } from 'vue'
import type { FileEntry } from '../../../api/file'
import { UiAlert, UiButton, UiInput, UiModal } from '../../../components/ui'
import { joinPath, parentDir, type PathDialogKind } from '../useFileBrowser'

const props = defineProps<{
  kind: PathDialogKind
  entry: FileEntry | null
  currentDir: string
  busy: boolean
}>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'submit', value: string): void }>()
const value = ref('')
const error = ref('')

const meta = computed(() => {
  switch (props.kind) {
    case 'mkdir':
      return {
        title: '新建文件夹',
        label: '文件夹名称',
        hint: `将在 ${props.currentDir} 下创建；名称不能包含 /`,
        placeholder: '新文件夹名称',
      }
    case 'rename':
      return {
        title: '重命名',
        label: '新名称',
        hint: '在同一目录内改名；目标已存在时后端会拒绝。',
        placeholder: props.entry?.name ?? '',
      }
    case 'copy':
      return {
        title: '复制',
        label: '目标路径（绝对路径）',
        hint: '把文件或目录复制到目标路径；目录会递归复制。',
        placeholder: '/绝对路径/到/目标',
      }
    default:
      return {
        title: '移动',
        label: '目标路径（绝对路径）',
        hint: '把文件或目录移动到目标路径；可以跨目录。',
        placeholder: '/绝对路径/到/目标',
      }
  }
})

const initial = computed(() => {
  if (!props.entry) return ''
  switch (props.kind) {
    case 'rename':
      return props.entry.name
    case 'copy':
      return joinPath(parentDir(props.entry.path), `${props.entry.name}.copy`)
    case 'move':
      return joinPath(props.currentDir, props.entry.name)
    default:
      return ''
  }
})

function reset() {
  value.value = initial.value
  error.value = ''
}

watch(visible, (open) => {
  if (open) reset()
})
watch(() => props.kind, reset)

function submit() {
  const text = value.value.trim()
  if (!text) {
    error.value = '请填写名称或路径'
    return
  }
  const bareName = props.kind === 'mkdir' || props.kind === 'rename'
  if (bareName && (text.includes('/') || text === '.' || text === '..')) {
    error.value = '名称不能包含 /，也不能是 . 或 ..'
    return
  }
  if (!bareName && !text.startsWith('/')) {
    error.value = '目标必须是绝对路径（以 / 开头）'
    return
  }
  emit('submit', text)
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="meta.title"
    :width="640"
    :footer="false"
    @cancel="visible = false"
  >
    <p v-if="entry" class="mono source">{{ entry.path }}</p>
    <UiAlert type="info" :title="meta.hint" />
    <div class="field">
      <label class="label" for="file-path-dialog-input">{{ meta.label }}</label>
      <UiInput
        id="file-path-dialog-input"
        v-model="value"
        :placeholder="meta.placeholder"
        autocomplete="off"
        @keyup.enter="submit"
      />
    </div>
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
    <div class="actions">
      <UiButton @click="visible = false">取消</UiButton>
      <UiButton type="primary" :loading="busy" @click="submit">{{ meta.title }}</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.source {
  margin: 0 0 var(--sp-8);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  word-break: break-all;
}

.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: var(--sp-12) 0;
}

.label {
  color: var(--color-text-2);
  font-size: var(--fs-body);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}
</style>
