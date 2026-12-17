<script setup lang="ts">
import { ref, watch } from 'vue'
import {
  describeDockerError,
  getContainerStats,
  isDockerPermissionDenied,
  type DockerContainer,
  type DockerStats,
} from '../../../api/docker'
import {
  UiAlert,
  UiButton,
  UiModal,
  UiSkeleton,
  UiTag,
} from '../../../components/ui'
import { formatBytes, formatDockerTime, formatPercent } from '../format'

const props = defineProps<{ container: DockerContainer | null }>()
const visible = defineModel<boolean>('visible', { required: true })

const stats = ref<DockerStats | null>(null)
const loading = ref(false)
const error = ref('')
const denied = ref(false)
let loadId = 0

async function load(refresh = false) {
  const container = props.container
  if (!container) return
  const request = ++loadId
  loading.value = true
  error.value = ''
  denied.value = false
  try {
    // 刷新 asks the agent for a new sample; opening the dialog takes the
    // cached one.
    const result = await getContainerStats(container.id, refresh)
    if (request === loadId) stats.value = result
  } catch (e) {
    if (request !== loadId) return
    stats.value = null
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
    stats.value = null
    void load()
  },
)
</script>

<template>
  <UiModal
    :visible="visible"
    :title="container ? `资源占用 · ${container.name}` : '资源占用'"
    :width="760"
    @cancel="visible = false"
  >
    <div class="toolbar">
      <span class="hint">一次 Docker stats 快照；agent 侧最多缓存 60 秒，「刷新」会强制重新采样。</span>
      <UiButton :loading="loading" @click="load(true)">刷新</UiButton>
    </div>

    <UiAlert v-if="denied" type="warning" title="容器不在白名单内">
      {{ error }}
      <div class="meta">
        <UiTag size="small" color="red">permission_denied</UiTag>
      </div>
      <p class="hint">
        列表和详情仍可查看，但资源、日志与写操作受 docker.allowed_containers
        限制。请管理员在 panel.yaml 加入容器名后重启面板。
      </p>
    </UiAlert>
    <UiAlert v-else-if="error" type="error" title="读取资源占用失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load(true)">重试</UiButton>
      </template>
    </UiAlert>

    <UiSkeleton v-else-if="loading" :animation="true" />

    <template v-else-if="stats">
      <div class="metrics">
        <div class="metric">
          <span class="label">CPU</span>
          <strong class="value">{{ formatPercent(stats.cpu_percent) }}</strong>
        </div>
        <div class="metric">
          <span class="label">内存</span>
          <strong class="value">{{ formatBytes(stats.memory_usage) }}</strong>
          <span class="hint">
            限额 {{ stats.memory_limit ? formatBytes(stats.memory_limit) : '无限制' }} ·
            {{ formatPercent(stats.memory_percent) }}
          </span>
        </div>
        <div class="metric">
          <span class="label">进程数</span>
          <strong class="value">{{ stats.pids }}</strong>
        </div>
        <div class="metric">
          <span class="label">网络</span>
          <strong class="value">
            ↓ {{ formatBytes(stats.network_rx) }} · ↑ {{ formatBytes(stats.network_tx) }}
          </strong>
        </div>
        <div class="metric">
          <span class="label">块 IO</span>
          <strong class="value">
            读 {{ formatBytes(stats.block_read) }} · 写 {{ formatBytes(stats.block_write) }}
          </strong>
        </div>
        <div class="metric">
          <span class="label">采样时间</span>
          <strong class="value">{{ formatDockerTime(stats.read_at) }}</strong>
        </div>
      </div>
    </template>

    <template #footer>
      <div class="footer">
        <UiTag size="small" color="gray">容器 ID {{ stats?.container_id?.slice(0, 12) || '—' }}</UiTag>
        <UiButton @click="visible = false">关闭</UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.toolbar,
.footer,
.metrics,
.metric {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
}

.toolbar,
.footer {
  align-items: center;
  justify-content: space-between;
}

.toolbar {
  margin-bottom: var(--sp-12);
}

.metrics {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  gap: var(--sp-12);
}

.metric {
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-fill-1);
}

.label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.value {
  overflow-wrap: anywhere;
  font-size: var(--fs-section);
  font-variant-numeric: tabular-nums;
}

.footer {
  margin-top: var(--sp-16);
}

.hint {
  margin: var(--sp-4) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
