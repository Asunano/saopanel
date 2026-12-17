<script setup lang="ts">
// Preview and edit in one place: readFile fills the textarea (<=1MB, binary
// refused by the API client); save writes through the conditional PUT that
// names the version it replaces. A truncated file is shown but never saved:
// writing back the first megabyte would silently drop the rest.
import { computed, ref, watch } from 'vue'
import {
  describeFileError,
  downloadUrl,
  readFile,
  writeText,
  type FileEntry,
} from '../../../api/file'
import { UiAlert, UiButton, UiModal, UiSkeleton, UiTag } from '../../../components/ui'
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
// Every load and save owns a token: switching files (or closing and reopening)
// while a read/write is in flight must not let the older answer fill the newer
// editor, and a save must not mark a different file as clean.
let loadToken = 0
const validPath = computed(() => {
  const path = props.entry?.path ?? ''
  return path.startsWith('/') && !path.includes('\u0000')
})
const dirty = computed(() => content.value !== original.value)
const canSave = computed(
  () =>
    props.writable &&
    validPath.value &&
    dirty.value &&
    !truncated.value &&
    !binary.value &&
    !props.busy &&
    !loading.value &&
    !saving.value,
)

async function load() {
  const token = ++loadToken
  loading.value = true
  error.value = ''
  binary.value = false
  truncated.value = false
  content.value = ''
  original.value = ''
  if (!props.entry) {
    loading.value = false
    return
  }
  if (!validPath.value) {
    error.value = '文件路径无效：必须是绝对路径'
    loading.value = false
    return
  }
  try {
    const res = await readFile(props.entry.path)
    if (token !== loadToken) return
    binary.value = res.binary
    truncated.value = res.truncated
    content.value = res.binary ? '' : res.content
    original.value = content.value
  } catch (e) {
    if (token !== loadToken) return
    error.value = describeFileError(e)
  } finally {
    if (token === loadToken) loading.value = false
  }
}

watch(visible, (open) => {
  if (open) {
    void load()
    return
  }
  loadToken += 1
  loading.value = false
  discardOpen.value = false
})

// The page can point the open editor at another file (e.g. after a refresh);
// reload through the same token path so the older read cannot land last.
watch(
  () => props.entry?.path,
  (path, previous) => {
    if (!visible.value || !path || path === previous) return
    void load()
  },
)

async function save() {
  if (!props.entry || !canSave.value) return
  const token = loadToken
  const path = props.entry.path
  saving.value = true
  error.value = ''
  try {
    await writeText(props.entry.path, content.value)
    if (token !== loadToken || props.entry?.path !== path) return
    original.value = content.value
    emit('saved')
  } catch (e) {
    if (token !== loadToken || props.entry?.path !== path) return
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
    :busy="saving"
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
    <!-- A bare "正在读取…" named nothing: the file body is text, so the placeholder is text lines. -->
    <UiSkeleton v-if="loading" :animation="true" :rows="8" />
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
        保存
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
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.path {
  color: var(--color-text-3);
}


.editor {
  width: 100%;
  min-height: var(--size-360);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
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
