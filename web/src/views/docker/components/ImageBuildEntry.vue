<script setup lang="ts">
// Build an image from an uploaded context. The archive is a .tar.gz of the build
// directory; the agent extracts it with the same safe extractor the file manager
// uses and runs docker build. Progress is polled, not streamed.
import { computed, ref, watch } from 'vue'
import {
  buildImage,
  cancelBuild,
  describeDockerError,
  getBuildStatus,
  type DockerBuildProgress,
} from '../../../api/docker'
import { UiAlert, UiButton, UiInput, UiModal, UiTag, toast } from '../../../components/ui'

const emit = defineEmits<{ (e: 'built'): void }>()

const visible = ref(false)
const tag = ref('')
const dockerfile = ref('Dockerfile')
const file = ref<File | null>(null)
const busy = ref(false)
const error = ref('')
const progress = ref<DockerBuildProgress | null>(null)
let timer: number | null = null

const running = computed(() => progress.value?.running === true)
const canStart = computed(() => !!file.value && !!tag.value.trim() && !busy.value)

function stopTimer() {
  if (timer !== null) {
    window.clearInterval(timer)
    timer = null
  }
}

function reset() {
  stopTimer()
  tag.value = ''
  dockerfile.value = 'Dockerfile'
  file.value = null
  error.value = ''
  progress.value = null
  busy.value = false
}

function open() {
  reset()
  visible.value = true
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
  try {
    progress.value = await buildImage(file.value, tag.value.trim(), dockerfile.value.trim())
    timer = window.setInterval(() => {
      void poll()
    }, 1500)
  } catch (e) {
    busy.value = false
    error.value = describeDockerError(e)
    toast.error(`构建失败：${error.value}`)
  }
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
</script>

<template>
  <UiButton @click="open">构建镜像</UiButton>

  <UiModal
    v-model:visible="visible"
    title="构建镜像"
    :width="720"
    :footer="false"
    :mask-closable="false"
  >
    <UiAlert type="info" title="上传构建上下文">
      选择构建目录的 <code>.tar.gz</code>（包含 Dockerfile）；agent 解压到面板目录后执行
      <code>docker build</code>。上下文上限 512 MiB / 5000 个条目。
    </UiAlert>
    <UiAlert v-if="error" type="error" title="构建失败">{{ error }}</UiAlert>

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
      <div class="actions">
        <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
        <UiButton type="primary" :loading="busy" :disabled="!canStart" @click="submit">
          开始构建
        </UiButton>
      </div>
    </template>

    <template v-else>
      <div class="bar">
        <span class="mono">{{ progress.tag }}</span>
        <UiTag v-if="progress.done" size="small" color="green">完成</UiTag>
        <UiTag v-else-if="progress.failed" size="small" color="red">失败</UiTag>
        <UiTag v-else-if="progress.canceled" size="small" color="orange">已取消</UiTag>
        <UiTag v-else size="small" color="arcoblue">构建中</UiTag>
        <div class="bar-actions">
          <UiButton v-if="running" size="small" @click="cancel">取消构建</UiButton>
          <UiButton v-else size="small" @click="visible = false">关闭</UiButton>
        </div>
      </div>
      <pre class="log">{{ progress.output || '等待构建输出…' }}</pre>
      <p v-if="progress.image_id" class="hint mono">image {{ progress.image_id }}</p>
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
