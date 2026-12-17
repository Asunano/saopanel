<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  describeDockerError,
  inspectContainer,
  type DockerContainer,
  type DockerContainerDetail,
  type DockerEnvVar,
  type DockerMount,
} from '../../../api/docker'
import {
  UiAlert,
  UiButton,
  UiDescriptions,
  UiModal,
  UiSkeleton,
  UiTable,
  UiTag,
} from '../../../components/ui'
import {
  containerState,
  formatBytes,
  formatDockerTime,
  formatUnix,
  healthLabel,
  portsText,
  shortID,
} from '../format'

const props = defineProps<{ container: DockerContainer | null }>()
const visible = defineModel<boolean>('visible', { required: true })

const detail = ref<DockerContainerDetail | null>(null)
const loading = ref(false)
const error = ref('')
let loadId = 0

const mountColumns = [
  { title: '类型', slotName: 'type', width: 90 },
  { title: '来源', slotName: 'source', width: 280 },
  { title: '容器路径', slotName: 'destination', width: 260 },
  { title: '权限', slotName: 'mode', width: 120 },
]

const envColumns = [
  { title: '变量', slotName: 'name', width: 260 },
  { title: '值', slotName: 'value' },
]

function envValue(item: DockerEnvVar): string {
  return item.redacted ? '******' : item.value
}

const rows = computed(() => {
  const item = detail.value
  if (!item) return []
  return [
    { label: '容器 ID', value: item.id },
    { label: '镜像', value: item.image },
    { label: '镜像 ID', value: item.image_id || '—' },
    { label: '状态', value: containerState(item.state).label },
    { label: '健康检查', value: healthLabel(item.health) || '—' },
    { label: '重启策略', value: item.restart_policy || 'no' },
    {
      label: '内存限额',
      value: item.memory_limit ? formatBytes(item.memory_limit) : '不限制',
    },
    {
      label: 'CPU 限额',
      value: item.nano_cpus ? `${(item.nano_cpus / 1_000_000_000).toFixed(2)} 核` : '不限制',
    },
    { label: 'PID', value: String(item.pid ?? 0) },
    { label: '退出码', value: String(item.exit_code ?? 0) },
    { label: '创建时间', value: formatUnix(item.created) },
    { label: '启动时间', value: formatDockerTime(item.started_at) },
    { label: '结束时间', value: formatDockerTime(item.finished_at) },
    { label: '端口', value: portsText(item.ports).join('，') || '未发布端口' },
    { label: 'Compose 项目', value: item.compose_project || '—' },
    { label: 'Compose 服务', value: item.compose_service || '—' },
    { label: '工作目录', value: item.compose_working_dir || '—' },
    {
      label: '托管来源',
      value: item.managed ? `应用商店 ${item.app_id || ''} ${item.app_version || ''}`.trim() : '非面板托管',
    },
  ]
})

function mounts(value: DockerMount): string {
  return value.source || value.name || value.type
}

async function load() {
  const container = props.container
  if (!container) return
  const request = ++loadId
  loading.value = true
  error.value = ''
  detail.value = null
  try {
    const result = await inspectContainer(container.id)
    if (request === loadId) {
      // Inspect does not read the list endpoint's published-port projection.
      // The row already has the safe ports; keep them rather than showing an
      // apparently unpublished container.
      detail.value = {
        ...result,
        ports: result.ports?.length ? result.ports : (container.ports ?? []),
      }
    }
  } catch (e) {
    if (request === loadId) error.value = describeDockerError(e)
  } finally {
    if (request === loadId) loading.value = false
  }
}

watch(
  [visible, () => props.container?.id],
  ([open]) => {
    if (open) void load()
  },
)
</script>

<template>
  <UiModal
    :visible="visible"
    :title="container ? `容器详情 · ${container.name}` : '容器详情'"
    :width="920"
    @cancel="visible = false"
  >
    <UiAlert v-if="error" type="error" title="读取容器详情失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>
    <UiSkeleton v-else-if="loading" :animation="true" />

    <template v-else-if="detail">
      <div class="summary">
        <UiTag :color="containerState(detail.state).color" size="large">
          {{ containerState(detail.state).label }}
        </UiTag>
        <span class="mono">{{ shortID(detail.id) }}</span>
        <span v-if="detail.platform" class="hint">{{ detail.platform }}</span>
      </div>

      <UiDescriptions
        :data="rows"
        :column="{ xs: 1, sm: 2, md: 2, lg: 2, xl: 2, xxl: 2 }"
      />

      <section class="section">
        <h3 class="section-title">网络</h3>
        <div v-if="detail.networks?.length" class="tags">
          <UiTag v-for="network in detail.networks" :key="network" size="small">
            {{ network }}
          </UiTag>
        </div>
        <span v-else class="hint">没有网络信息</span>
      </section>

      <section class="section">
        <h3 class="section-title">挂载</h3>
        <UiTable
          v-if="detail.mounts?.length"
          :columns="mountColumns"
          :data="detail.mounts"
          :pagination="false"
          :scroll="{ x: 740 }"
          row-key="destination"
          size="small"
        >
          <template #type="{ record }">{{ record.type }}</template>
          <template #source="{ record }">
            <span class="mono">{{ mounts(record) }}</span>
          </template>
          <template #destination="{ record }">
            <span class="mono">{{ record.destination }}</span>
          </template>
          <template #mode="{ record }">
            <UiTag :color="record.rw ? 'orange' : 'green'" size="small">
              {{ record.rw ? '读写' : '只读' }}
            </UiTag>
          </template>
        </UiTable>
        <span v-else class="hint">没有挂载卷</span>
      </section>

      <section v-if="detail.entrypoint?.length || detail.cmd?.length" class="section">
        <h3 class="section-title">启动命令</h3>
        <pre class="command">{{ [...(detail.entrypoint ?? []), ...(detail.cmd ?? [])].join(' ') }}</pre>
      </section>

      <section v-if="detail.env?.length" class="section">
        <h3 class="section-title">环境变量</h3>
        <UiTable
          :columns="envColumns"
          :data="detail.env"
          :pagination="false"
          :scroll="{ x: 640 }"
          row-key="name"
          size="small"
        >
          <template #name="{ record }">
            <span class="mono">{{ record.name }}</span>
          </template>
          <template #value="{ record }">
            <span class="mono" :class="{ masked: record.redacted }">{{ envValue(record) }}</span>
            <UiTag v-if="record.truncated" size="small">已截断</UiTag>
          </template>
        </UiTable>
        <p class="hint">
          名称形如密码、令牌、私钥，或值本身带有凭据（URL 用户信息、PEM、签名令牌）的变量已用
          ****** 遮盖；原始值只存在于节点 agent 与容器内。
        </p>
      </section>
      <span v-else class="hint">没有环境变量</span>
    </template>

    <template #footer>
      <div class="actions">
        <UiButton @click="visible = false">关闭</UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.summary,
.tags,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.summary {
  margin-bottom: var(--sp-16);
}

.section {
  margin-top: var(--sp-16);
}

.section-title {
  margin: 0 0 var(--sp-8);
  font-size: var(--fs-body);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-24);
}

.command {
  max-height: var(--size-120);
  margin: 0;
  padding: var(--sp-12);
  overflow: auto;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-fill-1);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.masked {
  color: var(--color-text-3);
  letter-spacing: 0.1em;
}

</style>
