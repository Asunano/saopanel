<script setup lang="ts">
// Destructive confirm: the operator types the full path. The approval is
// minted only after that, and the backend still refuses a non-empty directory.
import { computed, ref, watch } from 'vue'
import type { FileEntry } from '../../../api/file'
import { UiAlert, UiButton, UiInput, UiModal, UiTag } from '../../../components/ui'
import { formatSize } from './format'

const props = defineProps<{ entry: FileEntry | null; busy: boolean }>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'confirm'): void }>()
const typed = ref('')
const ready = computed(() => !!props.entry && typed.value === props.entry.path)

watch(visible, (open) => {
  if (open) typed.value = ''
})
</script>

<template>
  <UiModal
    :visible="visible"
    title="移入回收站"
    :width="640"
    :footer="false"
    @cancel="visible = false"
  >
    <UiAlert type="warning" title="可在回收站恢复">
      文件或目录会移入回收站，默认保留 7 天；删除前会写入快照，并记录审批与审计。彻底删除需在回收站再次确认。请输入完整路径确认。
    </UiAlert>
    <div v-if="entry" class="target">
      <UiTag size="small" :color="entry.dir ? 'arcoblue' : 'gray'">
        {{ entry.dir ? '目录' : '文件' }}
      </UiTag>
      <span class="mono">{{ entry.path }}</span>
      <span class="hint">{{ formatSize(entry.size, entry.dir) }}</span>
    </div>
    <div class="field">
      <label class="label" for="file-delete-confirm">完整路径</label>
      <UiInput
        id="file-delete-confirm"
        v-model="typed"
        :placeholder="entry?.path"
        autocomplete="off"
      />
    </div>
    <div class="actions">
      <UiButton @click="visible = false">取消</UiButton>
      <UiButton
        type="primary"
        status="danger"
        :loading="busy"
        :disabled="!ready"
        @click="emit('confirm')"
      >
        移入回收站
      </UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.target {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin: var(--sp-12) 0;
  word-break: break-all;
}

.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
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
