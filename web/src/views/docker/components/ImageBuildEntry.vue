<script setup lang="ts">
// Build an image from a context the browser uploads straight to the agent. The
// archive is a .tar.gz of the build directory; the agent extracts it with the
// same safe extractor the file manager uses and runs docker build. The panel
// never stages the context: uploadImageArchive returns the agent inbox path,
// and buildImage only names that path. Build progress is polled, not streamed.
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import {
  buildImage,
  cancelBuild,
  describeDockerError,
  getBuildStatus,
  uploadImageArchive,
  type DockerBuildProgress,
} from '../../../api/docker'
import { UiAlert, UiButton, UiInput, UiModal, UiProgress, UiTag, toast } from '../../../components/ui'

const emit = defineEmits<{ (e: 'built'): void }>()

const visible = ref(false)
const tag = ref('')
const dockerfile = ref('Dockerfile')
const file = ref<File | null>(null)
const busy = ref(false)
const error = ref('')
const progress = ref<DockerBuildProgress | null>(null)
const uploadPercent = ref(0)
let timer: number | null = null
let controller: AbortController | null = null
let unmounted = false

const running = computed(() => progress.value?.running === true)
const uploading = computed(() => busy.value && progress.value === null)
const canStart = computed(() => !!file.value && !!tag.value.trim() && !busy.value)

function stopTimer() {
  if (timer !== null) {
    window.clearInterval(timer)
    timer = null
  }
}

function reset() {
  stopTimer()
  controller?.abort()
  controller = null
  tag.value = ''
  dockerfile.value = 'Dockerfile'
  file.value = null
  error.value = ''
  progress.value = null
  uploadPercent.value = 0
  busy.value = false
}

function startTimer() {
  stopTimer()
  timer = window.setInterval(() => {
    void poll()
  }, 1500)
}

function open() {
  reset()
  visible.value = true
  void attachRunning()
}

// Re-attach to a build that is still running on the agent: the dialog can be
// left behind by a route change, and the agent keeps building. Without this the
// operator could neither see it nor cancel it.
async function attachRunning(): Promise<void> {
  try {
    const status = await getBuildStatus()
    if (unmounted || !visible.value || busy.value || progress.value) return
    if (!status.running) return
    progress.value = status
    busy.value = true
    startTimer()
  } catch {
    // An unavailable status must not block the form.
  }
}

function pick(event: Event) {
  const input = event.target as HTMLInputElement
  file.value = input.files?.[0] ?? null
}

async function poll() {
  try {
    const status = await getBuildStatus()
    progress.value = status
    if (!status.running) {
      stopTimer()
      busy.value = false
      if (status.done) {
        toast.success(`构建完成：${status.tag}`)
        emit('built')
      } else if (status.failed) {
        error.value = status.error || '构建失败'
      }
    }
  } catch (e) {
    stopTimer()
    busy.value = false
    error.value = describeDockerError(e)
  }
}

async function submit() {
  if (!canStart.value || !file.value) return
  busy.value = true
  error.value = ''
  uploadPercent.value = 0
  controller = new AbortController()
  try {
    const archive = await uploadImageArchive(
      'build',
      file.value,
      (percent) => {
        uploadPercent.value = percent
      },
      controller.signal,
    )
    // Unmounting aborts the upload. A context that still completed in the same
    // tick must not start a build nobody is watching any more.
    if (unmounted) return
    progress.value = await buildImage(
      archive.path,
      tag.value.trim(),
      dockerfile.value.trim(),
    )
    if (unmounted) return
    startTimer()
  } catch (e) {
    busy.value = false
    // The dialog stays open and shows this inline; a toast would repeat it.
    error.value = describeDockerError(e)
  } finally {
    controller = null
  }
}

function cancelUpload() {
  controller?.abort()
}

async function cancel() {
  try {
    progress.value = await cancelBuild()
  } catch (e) {
    error.value = describeDockerError(e)
  }
}

watch(visible, (open) => {
  if (!open) stopTimer()
})

// Leaving the page must not leave a poll timer or an upload behind: the upload
// would still call buildImage() after the dialog is gone.
onBeforeUnmount(() => {
  unmounted = true
  stopTimer()
  controller?.abort()
  controller = null
})
</script>

<template>
  <UiButton @click="open">构建镜像</UiButton>

  <!-- The 取消 button is disabled while an upload or a build is in flight, and
       Esc / the close icon must not be a way around it: closing mid-upload would
       leave the upload running and still start the build afterwards. -->
  <UiModal
    v-model:visible="visible"
    title="构建镜像"
    :width="720"
    :busy="busy"
    @cancel="!busy && (visible = false)"
  >
    <UiAlert type="info" title="上传构建上下文">
      选择构建目录的 <code>.tar.gz</code>（包含 Dockerfile）；agent 解压到面板目录后执行
      <code>docker build</code>。上下文上限 512 MiB / 5000 个条目。
    </UiAlert>
    <UiAlert v-if="error" type="error" title="构建失败" role="alert">{{ error }}</UiAlert>

    <template v-if="!progress">
      <label class="field">
        <span>镜像 tag（必须带 tag）</span>
        <UiInput v-model="tag" placeholder="app:1.0" :disabled="busy" />
      </label>
      <label class="field">
        <span>Dockerfile 文件名</span>
        <UiInput v-model="dockerfile" placeholder="Dockerfile" :disabled="busy" />
      </label>
      <label class="field">
        <span>上下文 archive</span>
        <input type="file" accept=".tar.gz,.tgz,application/gzip" :disabled="busy" @change="pick" />
      </label>
      <div v-if="uploading" class="upload" aria-live="polite">
        <!-- Arco's percent is a 0–1 ratio; the upload reports 0–100. -->
        <UiProgress
          :percent="Math.min(1, Math.max(0, uploadPercent / 100))"
          :show-text="false"
          size="large"
        />
        <div class="upload-line">
          <span>正在把上下文传到节点：{{ uploadPercent }}%</span>
          <UiButton size="small" @click="cancelUpload">取消上传</UiButton>
        </div>
      </div>
    </template>

    <template v-else>
      <div class="bar" aria-live="polite">
        <span class="mono">{{ progress.tag }}</span>
        <UiTag v-if="progress.done" size="small" color="green">完成</UiTag>
        <UiTag v-else-if="progress.failed" size="small" color="red">失败</UiTag>
        <UiTag v-else-if="progress.canceled" size="small" color="orange">已取消</UiTag>
        <UiTag v-else size="small" color="arcoblue">构建中</UiTag>
      </div>
      <pre class="log" tabindex="0">{{ progress.output || '等待构建输出…' }}</pre>
      <p v-if="progress.image_id" class="hint mono">image {{ progress.image_id }}</p>
    </template>

    <template #footer>
      <div v-if="!progress" class="actions">
        <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
        <UiButton type="primary" :loading="busy" :disabled="!canStart" @click="submit">
          开始构建
        </UiButton>
      </div>
      <div v-else class="actions">
        <UiButton v-if="running" size="small" @click="cancel">取消构建</UiButton>
        <UiButton v-else size="small" @click="visible = false">关闭</UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
}

.field span {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin: var(--sp-12) 0 var(--sp-8);
}

.bar-actions {
  display: flex;
  gap: var(--sp-8);
  margin-left: auto;
}

.log {
  max-height: var(--size-420);
  margin: 0;
  padding: var(--sp-12);
  overflow: auto;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-1);
  color: var(--color-text-2);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  line-height: 1.45;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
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

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.hint {
  margin: var(--sp-8) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
