<script setup lang="ts">
// Preview and edit in one place: file.read (<=1MB, binary refused by the
// tool) fills the textarea; save goes through file.write with its own
// approval. A truncated file is shown but never saved: writing back the
// first megabyte would silently drop the rest.
import { computed, ref, watch } from 'vue'
import { ApiError } from '../../../api'
import {
  describeFileError,
  downloadUrl,
  readFile,
  writeText,
  type FileEntry,
} from '../../../api/file'
import { UiAlert, UiButton, UiModal, UiTag } from '../../../components/ui'
import { formatSize } from './format'

const props = defineProps<{ entry: FileEntry | null; busy: boolean; writable: boolean }>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'saved'): void; (e: 'cancel'): void }>()
const content = ref('')
const original = ref('')
const truncated = ref(false)
const binary = ref(false)
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const discardOpen = ref(false)
const dirty = computed(() => content.value !== original.value)
const canSave = computed(
  () =>
    props.writable &&
    dirty.value &&
    !truncated.value &&
    !binary.value &&
    !props.busy &&
    !loading.value &&
    !saving.value,
)

async function load() {
  if (!props.entry) return
  loading.value = true
  error.value = ''
  binary.value = false
  truncated.value = false
  content.value = ''
  original.value = ''
  try {
    const res = await readFile(props.entry.path)
    content.value = res.content
    original.value = res.content
    truncated.value = res.truncated
  } catch (e) {
    if (e instanceof ApiError && e.code === 'args_invalid' && /binary/i.test(e.message)) {
      binary.value = true
    } else {
      error.value = describeFileError(e)
    }
  } finally {
    loading.value = false
  }
}

watch(visible, (open) => {
  if (open) void load()
  else discardOpen.value = false
})

async function save() {
  if (!props.entry || !canSave.value) return
  saving.value = true
  error.value = ''
  try {
    await writeText(props.entry.path, content.value)
    original.value = content.value
    emit('saved')
  } catch (e) {
    error.value = describeFileError(e)
  } finally {
    saving.value = false
  }
}

function requestClose() {
  if (saving.value) return
  if (!dirty.value) {
    emit('cancel')
    return
  }
  discardOpen.value = true
}

function discard() {
  discardOpen.value = false
  emit('cancel')
}

</script>

<template>
  <UiModal
    :visible="visible"
    :title="entry ? `预览 · ${entry.name}` : '预览'"
    :width="900"
    :footer="false"
    @cancel="requestClose"
  >
    <div v-if="entry" class="meta">
      <span class="mono path">{{ entry.path }}</span>
      <UiTag size="small" color="gray">{{ formatSize(entry.size) }}</UiTag>
      <UiTag v-if="dirty" size="small" color="orange">未保存</UiTag>
    </div>
    <UiAlert v-if="binary" type="warning" title="二进制文件">
      该文件不是文本，无法在线预览或编辑；请下载后用本地编辑器打开。
    </UiAlert>
    <UiAlert v-else-if="truncated" type="warning" title="文件超过 1MB">
      只显示前 1MB 内容；为避免覆盖剩余部分，在线保存已禁用，请下载后编辑。
    </UiAlert>
    <UiAlert v-else-if="!writable" type="info" title="只读目录">
      当前文件所在目录只读，可以预览和下载，但不能在线保存。
    </UiAlert>
    <UiAlert v-if="error" type="error" title="读取或保存失败">{{ error }}</UiAlert>
    <div v-if="loading" class="hint">正在读取…</div>
    <textarea
      v-else-if="!binary && (!error || !!content || !!original)"
      v-model="content"
      class="editor"
      aria-label="文件内容"
      spellcheck="false"
      :readonly="truncated || !writable"
    ></textarea>
    <div class="actions">
      <UiButton v-if="entry" :href="downloadUrl(entry.path)">下载</UiButton>
      <UiButton @click="requestClose">关闭</UiButton>
      <UiButton
        v-if="writable && !binary && !truncated"
        type="primary"
        :loading="saving || busy"
        :disabled="!canSave"
        @click="save"
      >
        保存（需审批）
      </UiButton>
    </div>
  </UiModal>

  <UiModal
    v-model:visible="discardOpen"
    title="放弃未保存的修改？"
    :width="480"
    :footer="false"
    @cancel="discardOpen = false"
  >
    <p class="hint">关闭后本次修改不会保存，文件内容保持不变。</p>
    <div class="actions">
      <UiButton @click="discardOpen = false">继续编辑</UiButton>
      <UiButton status="danger" @click="discard">放弃修改</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin-bottom: var(--sp-8);
  word-break: break-all;
}

.mono,
.editor {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: var(--fs-hint);
}

.path {
  color: var(--color-text-3);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.editor {
  width: 100%;
  min-height: 360px;
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: 2px;
  line-height: 1.5;
  resize: vertical;
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
}
</style>
