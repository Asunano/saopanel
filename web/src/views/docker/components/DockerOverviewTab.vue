<script setup lang="ts">
// The overview answers "how much of each object, and how much disk" the way the
// reference does: six stat cards (容器 / 编排 / 镜像 / 网络 / 存储卷 / 仓库)
// with per-kind footprint where the daemon reports one, then one 整体情况 card
// for the Engine facts, the disk split and the container state. The container
// list lives in the 容器 tab; a KPI click is the way there.
import { computed, onMounted, ref, watch } from 'vue'
import {
  describeDockerError,
  getDockerHost,
  listDockerNetworks,
  type DockerHostStatus,
  type DockerStatus,
} from '../../../api/docker'
import { listDockerRegistries } from '../../../api/dockerRegistries'
import { UiButton, UiCard, UiIcon, UiTag, statusColor } from '../../../components/ui'
import { formatBytes } from '../format'
import DockerEngineCard from './DockerEngineCard.vue'
import DockerNote from './DockerNote.vue'
import DockerStatusBar from './DockerStatusBar.vue'

const props = defineProps<{
  status: DockerStatus
  networkCount?: number | null
  refreshToken?: number
}>()
const emit = defineEmits<{
  (e: 'navigate', key: string): void
  (e: 'network-count', total: number): void
}>()

const networkTotal = ref<number | null>(null)
const networkLoading = ref(false)
const networkError = ref('')
const host = ref<DockerHostStatus | null>(null)
const hostError = ref('')
const registryTotal = ref<number | null>(null)
const registryError = ref('')

const stopped = computed(() =>
  Math.max(0, props.status.containers_total - props.status.containers_running),
)
const runningRatio = computed(() =>
  props.status.containers_total
    ? props.status.containers_running / props.status.containers_total
    : 0,
)
const df = computed(() => host.value?.engine?.system_df ?? host.value?.system_df ?? null)
const volumeTotal = computed(() => host.value?.volumes ?? host.value?.engine?.volumes ?? null)

function footprint(key: 'containers_size' | 'images_size' | 'volumes_size'): string {
  if (!df.value) return '占用空间 —'
  return `占用空间 ${formatBytes(df.value[key])}`
}

const kpis = computed(() => [
  {
    key: 'containers',
    label: '容器数量',
    value: props.status.containers_total,
    meta: footprint('containers_size'),
    hint: `${props.status.containers_running} 运行中 · ${stopped.value} 已停止`,
    icon: 'box',
    target: 'containers',
  },
  {
    key: 'compose',
    label: '编排数量',
    value: props.status.compose_projects,
    meta: 'Docker Compose 项目',
    hint: `${Math.round(runningRatio.value * 100)}% 容器正在运行`,
    icon: 'apps',
    target: 'compose',
  },
  {
    key: 'images',
    label: '镜像数量',
    value: props.status.images,
    meta: footprint('images_size'),
    hint: '宿主机本地镜像',
    icon: 'folder',
    target: 'images',
  },
  {
    key: 'networks',
    label: '网络数量',
    value: networkTotal.value ?? '—',
    meta: 'Docker 网络',
    hint: networkError.value ? '网络计数读取失败' : '已创建的网络',
    icon: 'globe',
    target: 'networks',
  },
  {
    key: 'volumes',
    label: '存储卷数量',
    value: volumeTotal.value ?? '—',
    meta: footprint('volumes_size'),
    hint: hostError.value ? '存储卷计数读取失败' : '匿名与命名卷',
    icon: 'database',
    target: 'volumes',
  },
  {
    key: 'registries',
    label: '镜像仓库数量',
    value: registryTotal.value ?? '—',
    meta: '面板保存的凭据',
    hint: registryError.value ? '仓库计数读取失败' : '已配置的仓库',
    icon: 'home',
    target: 'registries',
  },
])

async function loadNetworks() {
  if (networkLoading.value) return
  networkLoading.value = true
  networkError.value = ''
  try {
    const result = await listDockerNetworks()
    networkTotal.value = result.total ?? result.count ?? 0
    emit('network-count', networkTotal.value)
  } catch (e) {
    networkTotal.value = null
    networkError.value = describeDockerError(e)
  } finally {
    networkLoading.value = false
  }
}

async function loadHost() {
  hostError.value = ''
  try {
    host.value = await getDockerHost()
  } catch (e) {
    host.value = null
    hostError.value = describeDockerError(e)
  }
}

async function loadRegistries() {
  registryError.value = ''
  try {
    registryTotal.value = (await listDockerRegistries()).length
  } catch (e) {
    registryTotal.value = null
    registryError.value = describeDockerError(e)
  }
}

function retryCounts() {
  void loadNetworks()
  void loadHost()
  void loadRegistries()
}

// A failed counter read is a standing state of this card, not a moment: it
// belongs next to the card's own status instead of pushing the 整体情况 card
// down with a full-width alert between the KPIs and it.
const countError = computed(() => networkError.value || hostError.value || registryError.value)

// The badge and this KPI share one number: when a network create/delete on
// another tab updates the page count, sync it here instead of showing a stale
// card until a manual refresh.
watch(
  () => props.networkCount,
  (value) => {
    if (typeof value === 'number') networkTotal.value = value
  },
  { immediate: true },
)

// The host snapshot carries the disk footprint and the volume count, and it is
// not part of the page status. A prune (or any other tab-driven change) bumps
// the page token, so the overview reloads it instead of showing the numbers
// the page was opened with.
watch(
  () => props.refreshToken,
  () => retryCounts(),
)

onMounted(() => {
  void loadNetworks()
  void loadHost()
  void loadRegistries()
})
</script>

<template>
  <div class="overview">
    <DockerStatusBar :status="status" />

    <section class="resource-section" aria-labelledby="docker-resource-title">
      <UiCard class="resource-card">
        <div class="resource-body">
          <header class="section-head">
            <div>
              <h2 id="docker-resource-title">资源概览</h2>
              <DockerNote title="资源概览">
                <p>点击资源卡进入对应列表；数量来自本机 Docker daemon。</p>
              </DockerNote>
            </div>
            <UiTag size="small" :color="statusColor(status.containers_running ? 'success' : 'neutral')">
              {{ `${status.containers_running} / ${status.containers_total} 运行中` }}
            </UiTag>
            <template v-if="countError">
              <UiTag size="small" color="orange" :title="`${countError} 其余数字仍来自 Docker 状态接口。`">
                部分计数读取失败
              </UiTag>
            </template>
            <UiButton size="mini" :loading="networkLoading" @click="retryCounts">
              {{ countError ? '重试' : '刷新' }}
            </UiButton>
          </header>
          <div class="kpis">
            <button
              v-for="item in kpis"
              :key="item.key"
              type="button"
              class="stat"
              :aria-label="`查看${item.label}`"
              @click="emit('navigate', item.target)"
            >
              <span class="stat-copy">
                <span class="stat-label">{{ item.label }}</span>
                <strong class="stat-value">{{ item.value }}</strong>
                <span class="stat-meta">{{ item.meta }}</span>
                <span class="stat-hint">{{ item.hint }}</span>
              </span>
              <UiIcon class="stat-icon" :name="item.icon" :size="56" />
            </button>
          </div>
        </div>
      </UiCard>
    </section>

    <DockerEngineCard :status="status" />
  </div>
</template>

<style scoped>
.overview {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-12);
  overflow-y: auto;
}

.resource-section {
  display: flex;
  flex: 0 0 auto;
  min-width: 0;
  flex-direction: column;
  overflow: hidden;
}

.resource-card {
  flex: 0 0 auto;
}

.resource-body {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.section-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-8);
}

.section-head h2 {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.kpis {
  display: grid;
  grid-template-columns: repeat(6, minmax(0, 1fr));
  gap: var(--sp-8);
}

.stat {
  position: relative;
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-12);
  overflow: hidden;
  border: 1px solid var(--color-border-1);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-1);
  color: var(--color-text-1);
  cursor: pointer;
  font: inherit;
  text-align: left;
}

.stat:hover,
.stat:focus-visible {
  border-color: rgba(var(--primary-6), 0.4);
  background: var(--color-fill-1);
}

.stat-copy {
  position: relative;
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.stat-label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.stat-value {
  color: var(--color-text-1);
  font-size: var(--fs-metric);
  font-variant-numeric: tabular-nums;
  line-height: 1.1;
}

.stat-meta,
.stat-hint {
  overflow: hidden;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.stat-icon {
  position: absolute;
  right: var(--sp-8);
  top: 50%;
  color: rgb(var(--primary-6));
  opacity: 0.1;
  transform: translateY(-50%);
  pointer-events: none;
}

@media (max-width: 1200px) {
  .kpis {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}

@media (max-width: 720px) {
  .kpis {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
