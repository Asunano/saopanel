<script setup lang="ts">
// Import an image archive. The browser uploads it straight to the agent's inbox
// (init -> chunks -> complete), then load names only that agent path. The panel
// never stores the archive and the browser never chooses a path.
import { onBeforeUnmount, ref, watch } from 'vue'
import {
  describeDockerError,
  loadImage,
  uploadImageArchive,
  type DockerImageLoadResult,
} from '../../../api/docker'
import { UiAlert, UiButton, UiModal, UiProgress, UiSpin, toast } from '../../../components/ui'

const emit = defineEmits<{ (e: 'loaded'): void }>()

const visible = ref(false)
const busy = ref(false)
const error = ref('')
const result = ref<DockerImageLoadResult | null>(null)
const percent = ref(0)
const phase = ref<'idle' | 'uploading' | 'loading'>('idle')
const fileInput = ref<HTMLInputElement | null>(null)
let controller: AbortController | null = null
let unmounted = false

function open() {
  controller?.abort()
  controller = null
  error.value = ''
  result.value = null
  percent.value = 0
  phase.value = 'idle'
  busy.value = false
  visible.value = true
}

async function pick(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || busy.value) return
  busy.value = true
  error.value = ''
  percent.value = 0
  phase.value = 'uploading'
  controller = new AbortController()
  try {
    const archive = await uploadImageArchive(
      'load',
      file,
      (value) => {
        percent.value = value
      },
      controller.signal,
    )
    // Unmounting aborts the upload. A context that still completed in the same
    // tick must not start an import nobody is watching any more.
    if (unmounted) return
    phase.value = 'loading'
    result.value = await loadImage(archive.path)
    toast.success(
      result.value.loaded.length
        ? `已导入 ${result.value.loaded.join('、')}`
        : '已导入镜像归档',
    )
    emit('loaded')
  } catch (e) {
    // The dialog stays open and shows this inline; a toast would repeat it.
    error.value = describeDockerError(e)
  } finally {
    controller = null
    phase.value = 'idle'
    busy.value = false
  }
}

function cancelUpload() {
  controller?.abort()
}

watch(visible, (open) => {
  // Closing the dialog must not leave an upload running in the background.
  if (!open) controller?.abort()
})

// Leaving the page must not leave the upload behind: it would still call
// loadImage() after the dialog is gone.
onBeforeUnmount(() => {
  unmounted = true
  controller?.abort()
  controller = null
})
</script>

<template>
  <UiButton @click="open">导入镜像</UiButton>

  <UiModal v-model:visible="visible" title="导入镜像" :width="620" :busy="busy">
    <UiAlert type="info" title="上传镜像归档">
      支持 <code>docker save</code> 生成的 tar 或 tar.gz；最大 4 GiB。归档直接流式上传到节点，
      由节点导入后删除，面板不保存副本。导入由节点执行，最长约 5 分钟，期间请保持弹窗打开。
    </UiAlert>
    <UiAlert v-if="error" type="error" title="导入失败" role="alert">{{ error }}</UiAlert>
    <UiAlert v-if="result" type="success" title="导入完成">
      {{ result.loaded.length ? result.loaded.join('、') : '镜像已导入' }}
      <template #action>
        <span class="hint">{{ result.bytes }} 字节</span>
      </template>
    </UiAlert>
    <div v-if="phase === 'uploading'" class="upload" aria-live="polite">
      <!-- Arco's percent is a 0–1 ratio; the upload reports 0–100. -->
      <UiProgress
        :percent="Math.min(1, Math.max(0, percent / 100))"
        :show-text="false"
        size="large"
      />
      <div class="upload-line">
        <span>正在上传归档：{{ percent }}%</span>
        <UiButton size="small" @click="cancelUpload">取消上传</UiButton>
      </div>
    </div>
    <!-- The sentence says what the node is doing, so it stays as the tip of Arco's spin. -->
    <UiSpin v-else-if="phase === 'loading'" tip="归档已上传，节点正在导入…" />
    <pre v-if="result?.output" class="log" tabindex="0">{{ result.output }}</pre>
    <template #footer>
      <div class="actions">
        <UiButton :disabled="busy" @click="visible = false">关闭</UiButton>
        <input
          ref="fileInput"
          class="visually-hidden"
          type="file"
          tabindex="-1"
          accept=".tar,.tar.gz,.tgz,application/x-tar"
          :disabled="busy"
          @change="pick"
        />
        <UiButton :disabled="busy" @click="fileInput?.click()">
          {{ busy ? '导入中…' : '选择归档并导入' }}
        </UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}


.upload {
  margin-top: var(--sp-12);
}

.upload-line {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
  margin-top: var(--sp-4);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.log {
  max-height: var(--size-240);
  margin: var(--sp-12) 0 0;
  padding: var(--sp-8);
  overflow: auto;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-1);
  color: var(--color-text-2);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  white-space: pre-wrap;
}

</style>
