<script setup lang="ts">
// Import an image archive. The upload goes to the panel's inbox and the agent
// loads it with the Engine API, so no CLI and no path from the browser.
import { ref } from 'vue'
import { describeDockerError, loadImage, type DockerImageLoadResult } from '../../../api/docker'
import { UiAlert, UiButton, UiModal, toast } from '../../../components/ui'

const emit = defineEmits<{ (e: 'loaded'): void }>()

const visible = ref(false)
const busy = ref(false)
const error = ref('')
const result = ref<DockerImageLoadResult | null>(null)

function open() {
  error.value = ''
  result.value = null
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
  try {
    result.value = await loadImage(file)
    toast.success(
      result.value.loaded.length
        ? `已导入 ${result.value.loaded.join('、')}`
        : '已导入镜像归档',
    )
    emit('loaded')
  } catch (e) {
    error.value = describeDockerError(e)
    toast.error(`导入失败：${error.value}`)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiButton @click="open">导入镜像</UiButton>

  <UiModal v-model:visible="visible" title="导入镜像" :width="620" :footer="false">
    <UiAlert type="info" title="上传镜像归档">
      支持 <code>docker save</code> 生成的 tar 或 tar.gz；最大 4 GiB。文件只作为导入源的临时文件。
    </UiAlert>
    <UiAlert v-if="error" type="error" title="导入失败">{{ error }}</UiAlert>
    <UiAlert v-if="result" type="success" title="导入完成">
      {{ result.loaded.length ? result.loaded.join('、') : '镜像已导入' }}
      <template #action>
        <span class="hint">{{ result.bytes }} 字节</span>
      </template>
    </UiAlert>
    <div class="actions">
      <UiButton :disabled="busy" @click="visible = false">关闭</UiButton>
      <label class="pick">
        <input type="file" accept=".tar,.tar.gz,.tgz,application/x-tar" :disabled="busy" @change="pick" />
        <span>{{ busy ? '导入中…' : '选择归档并导入' }}</span>
      </label>
    </div>
    <pre v-if="result?.output" class="log">{{ result.output }}</pre>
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

.pick {
  position: relative;
  display: inline-flex;
  padding: var(--sp-4) var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  color: var(--color-text-1);
  cursor: pointer;
  font-size: var(--fs-hint);
}

.pick input {
  position: absolute;
  inset: 0;
  opacity: 0;
  cursor: pointer;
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

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
