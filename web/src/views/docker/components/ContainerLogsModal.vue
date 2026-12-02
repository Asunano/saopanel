<script setup lang="ts">
import { ref, watch } from 'vue'
import {
  describeDockerError,
  getContainerLogs,
  isDockerPermissionDenied,
  type DockerContainer,
} from '../../../api/docker'
import {
  UiAlert,
  UiButton,
  UiEmpty,
  UiModal,
  UiSelect,
  UiTag,
} from '../../../components/ui'

const props = defineProps<{ container: DockerContainer | null }>()
const visible = defineModel<boolean>('visible', { required: true })

const tailOptions = [100, 200, 500, 1000].map((value) => ({
  label: `最近 ${value} 行`,
  value,
}))
const tail = ref(200)
const logs = ref('')
const bytes = ref(0)
const truncated = ref(false)
const loading = ref(false)
const error = ref('')
const denied = ref(false)
let loadId = 0

async function load() {
  const container = props.container
  if (!container) return
  const request = ++loadId
  loading.value = true
  error.value = ''
  denied.value = false
  logs.value = ''
  bytes.value = 0
  truncated.value = false
  try {
    const result = await getContainerLogs(container.id, Number(tail.value))
    if (request !== loadId) return
    logs.value = result.logs ?? ''
    bytes.value = result.bytes
    truncated.value = result.truncated
  } catch (e) {
    if (request !== loadId) return
    denied.value = isDockerPermissionDenied(e)
    error.value = describeDockerError(e)
  } finally {
    if (request === loadId) loading.value = false
  }
}

watch(
  [visible, () => props.container?.id],
  ([open]) => {
    if (!open) return
    tail.value = 200
    void load()
  },
)
</script>

<template>
  <UiModal
    :visible="visible"
    :title="container ? `容器日志 · ${container.name}` : '容器日志'"
    :width="960"
    :footer="false"
    @cancel="visible = false"
  >
    <div class="toolbar">
      <div class="tail-field">
        <UiSelect v-model="tail" :options="tailOptions" />
      </div>
      <UiButton :loading="loading" @click="load">刷新</UiButton>
      <span class="hint">stdout + stderr，单次最多 512 KiB；选择行数后点刷新。</span>
    </div>

    <UiAlert v-if="denied" type="warning" title="容器不在白名单内">
      {{ error }}
      <div class="meta">
        <UiTag size="small" color="red">permission_denied</UiTag>
      </div>
      <p class="hint">
        列表和详情仍可查看，但日志、资源与写操作受 docker.allowed_containers
        限制。请管理员在 panel.yaml 加入容器名后重启面板。
      </p>
    </UiAlert>
    <UiAlert v-else-if="error" type="error" title="读取容器日志失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>

    <div v-if="!denied" class="log-shell">
      <div v-if="loading" class="loading">正在读取日志…</div>
      <pre v-else-if="logs">{{ logs }}</pre>
      <UiEmpty v-else-if="!error" description="这个容器暂时没有日志输出" />
    </div>

    <div class="footer">
      <div class="meta">
        <UiTag size="small" color="gray">{{ bytes }} bytes</UiTag>
        <UiTag v-if="truncated" size="small" color="orange">已截断</UiTag>
      </div>
      <UiButton @click="visible = false">关闭</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.toolbar,
.footer,
.meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.toolbar {
  margin-bottom: var(--sp-12);
}

.tail-field {
  flex: 0 0 var(--size-160);
  width: var(--size-160);
  max-width: 100%;
}

.log-shell {
  min-height: var(--size-240);
  max-height: 56vh;
  overflow: auto;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-fill-1);
}

.log-shell pre {
  margin: 0;
  padding: var(--sp-12);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  line-height: 1.6;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.loading {
  padding: var(--sp-16);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.footer {
  justify-content: space-between;
  margin-top: var(--sp-16);
}

.hint {
  margin: var(--sp-4) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
