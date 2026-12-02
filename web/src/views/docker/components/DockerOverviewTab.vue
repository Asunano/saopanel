<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  describeDockerError,
  listNetworksPage,
  type DockerStatus,
} from '../../../api/docker'
import { StatusTag, UiAlert, UiButton } from '../../../components/ui'
import DockerRecentContainers from './DockerRecentContainers.vue'
import DockerStatusBar from './DockerStatusBar.vue'

const props = defineProps<{ status: DockerStatus }>()
const emit = defineEmits<{
  (e: 'navigate', key: string): void
  (e: 'network-count', total: number): void
}>()

const networkTotal = ref<number | null>(null)
const networkLoading = ref(false)
const networkError = ref('')

const stopped = computed(() =>
  Math.max(0, props.status.containers_total - props.status.containers_running),
)
const runningRatio = computed(() =>
  props.status.containers_total
    ? props.status.containers_running / props.status.containers_total
    : 0,
)

const kpis = computed(() => [
  {
    key: 'containers',
    label: '容器',
    value: props.status.containers_total,
    hint: '本机全部容器',
    target: 'containers',
  },
  {
    key: 'running',
    label: '运行中',
    value: props.status.containers_running,
    hint: `${Math.round(runningRatio.value * 100)}% 正在运行`,
    target: 'containers',
  },
  {
    key: 'stopped',
    label: '已停止',
    value: stopped.value,
    hint: '停止或其他状态',
    target: 'containers',
  },
  {
    key: 'images',
    label: '镜像',
    value: props.status.images,
    hint: '宿主机本地镜像',
    target: 'images',
  },
  {
    key: 'networks',
    label: '网络',
    value: networkTotal.value ?? '—',
    hint: networkError.value ? '网络计数读取失败' : 'Docker 网络',
    target: 'networks',
  },
  {
    key: 'compose',
    label: 'Compose',
    value: props.status.compose_projects,
    hint: '已识别项目',
    target: 'compose',
  },
])

async function loadNetworks() {
  if (networkLoading.value) return
  networkLoading.value = true
  networkError.value = ''
  try {
    const result = await listNetworksPage({ limit: 1 })
    networkTotal.value = result.total ?? result.count ?? 0
    emit('network-count', networkTotal.value)
  } catch (e) {
    networkTotal.value = null
    networkError.value = describeDockerError(e)
  } finally {
    networkLoading.value = false
  }
}

onMounted(loadNetworks)
</script>

<template>
  <div class="overview">
    <DockerStatusBar :status="status" />

    <section class="resource-section" aria-labelledby="docker-resource-title">
      <header class="section-head">
        <div>
          <h2 id="docker-resource-title">资源概览</h2>
          <p class="hint">点击资源卡进入对应列表；数量来自本机 Docker daemon。</p>
        </div>
        <StatusTag
          :tone="status.containers_running ? 'success' : 'neutral'"
          :text="`${status.containers_running} / ${status.containers_total} 运行中`"
          dot
        />
      </header>
      <div class="kpis">
        <button
          v-for="item in kpis"
          :key="item.key"
          type="button"
          class="kpi"
          :aria-label="`查看${item.label}`"
          @click="emit('navigate', item.target)"
        >
          <span class="kpi-top">
            <span class="kpi-label">{{ item.label }}</span>
            <span class="kpi-arrow" aria-hidden="true">→</span>
          </span>
          <strong class="kpi-value">{{ item.value }}</strong>
          <span class="kpi-hint">{{ item.hint }}</span>
        </button>
      </div>
    </section>

    <UiAlert v-if="networkError" type="warning" title="网络计数读取失败">
      {{ networkError }} 容器、镜像与 Compose 数字仍来自 Docker 状态接口。
      <template #action>
        <UiButton size="small" :loading="networkLoading" @click="loadNetworks">重试</UiButton>
      </template>
    </UiAlert>

    <DockerRecentContainers
      :key="`${status.containers_running}-${status.containers_total}`"
      @navigate="emit('navigate', $event)"
    />
  </div>
</template>

<style scoped>
.overview {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-12);
  overflow: hidden;
}

.resource-section {
  display: flex;
  flex: 0 0 auto;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-12);
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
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
  grid-template-columns: repeat(auto-fit, minmax(156px, 1fr));
  gap: var(--sp-8);
}

.kpi {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-1);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-1);
  color: var(--color-text-1);
  cursor: pointer;
  font: inherit;
  text-align: left;
}

.kpi:hover,
.kpi:focus-visible {
  border-color: rgba(var(--primary-6), 0.4);
  background: var(--color-fill-1);
}

.kpi-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.kpi-label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.kpi-arrow {
  color: rgb(var(--primary-6));
  font-size: var(--fs-hint);
}

.kpi-value {
  font-size: var(--fs-hero);
  font-variant-numeric: tabular-nums;
  line-height: 1.1;
}

.kpi-hint {
  overflow: hidden;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .resource-section {
    padding: var(--sp-12);
  }

  .kpis {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
