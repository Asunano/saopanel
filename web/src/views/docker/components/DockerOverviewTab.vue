<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  describeDockerError,
  listNetworksPage,
  type DockerStatus,
} from '../../../api/docker'
import { StatusTag, UiAlert, UiButton, UiProgress } from '../../../components/ui'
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
    hint: `${props.status.containers_running} 个运行中`,
  },
  {
    key: 'images',
    label: '镜像',
    value: props.status.images,
    hint: '宿主机本地镜像',
  },
  {
    key: 'networks',
    label: '网络',
    value: networkTotal.value ?? '—',
    hint: networkError.value ? '网络计数读取失败' : 'Docker 网络',
  },
  {
    key: 'compose',
    label: 'Compose',
    value: props.status.compose_projects,
    hint: '已识别的项目',
  },
])

const engineFacts = computed(() => [
  { label: '引擎版本', value: props.status.version ? `v${props.status.version}` : '—' },
  { label: 'API', value: props.status.api_version || '—' },
  { label: 'Socket', value: props.status.socket || '—', mono: true },
  { label: '节点', value: props.status.node_id || '本机', mono: !!props.status.node_id },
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

    <div class="kpis" aria-label="Docker 资源概览">
      <button
        v-for="item in kpis"
        :key="item.key"
        type="button"
        class="kpi"
        @click="emit('navigate', item.key)"
      >
        <span class="kpi-label">{{ item.label }}</span>
        <strong class="kpi-value">{{ item.value }}</strong>
        <span class="kpi-hint">{{ item.hint }}</span>
        <span class="kpi-go" aria-hidden="true">查看{{ item.label }} →</span>
      </button>
    </div>

    <UiAlert v-if="networkError" type="warning" title="网络计数读取失败">
      {{ networkError }} 容器、镜像与 Compose 数字仍来自 Docker 状态接口。
      <template #action>
        <UiButton size="small" :loading="networkLoading" @click="loadNetworks">重试</UiButton>
      </template>
    </UiAlert>

    <div class="panels">
      <section class="panel" aria-label="容器运行分布">
        <header class="panel-head">
          <h2>容器运行分布</h2>
          <StatusTag
            :tone="status.containers_running ? 'success' : 'neutral'"
            :text="`${status.containers_running} 个运行中`"
            dot
          />
        </header>
        <div class="numbers">
          <div class="number">
            <strong>{{ status.containers_running }}</strong>
            <span>运行中</span>
          </div>
          <div class="number">
            <strong>{{ stopped }}</strong>
            <span>已停止 / 其他</span>
          </div>
        </div>
        <UiProgress :percent="runningRatio" :show-text="false" size="small" />
        <p class="hint">
          运行中 {{ Math.round(runningRatio * 100) }}% · 共
          {{ status.containers_total }} 个容器
        </p>
      </section>

      <section class="panel" aria-label="Docker 引擎信息">
        <header class="panel-head">
          <h2>引擎与访问</h2>
          <StatusTag tone="info" text="本机 daemon" />
        </header>
        <dl class="facts">
          <div v-for="fact in engineFacts" :key="fact.label" class="fact">
            <dt>{{ fact.label }}</dt>
            <dd class="mono" :class="{ 'is-mono': fact.mono }" :title="fact.value">
              {{ fact.value }}
            </dd>
          </div>
        </dl>
        <p class="hint">
          容器写操作、日志与资源读取受 docker.allowed_containers 白名单约束；镜像操作作用于
          宿主机 Docker daemon。
        </p>
      </section>
    </div>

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
  flex-direction: column;
  gap: var(--sp-16);
  min-height: 0;
  overflow: auto;
}

.kpis {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: var(--sp-12);
}

.kpi {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
  color: var(--color-text-1);
  cursor: pointer;
  font: inherit;
  text-align: left;
  transition:
    border-color 0.16s ease,
    background-color 0.16s ease;
}

.kpi:hover,
.kpi:focus-visible {
  border-color: rgba(var(--primary-6), 0.4);
  background: var(--color-fill-1);
}

.kpi-label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.kpi-value {
  font-size: var(--fs-metric);
  font-variant-numeric: tabular-nums;
  line-height: 1.1;
}

.kpi-hint {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.kpi-go {
  margin-top: var(--sp-4);
  color: rgb(var(--primary-6));
  font-size: var(--fs-hint);
  font-weight: 500;
}

.panels {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(280px, 1fr));
  gap: var(--sp-12);
}

.panel {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
}

.panel-head,
.numbers,
.fact {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.panel-head {
  justify-content: space-between;
}

.panel-head h2 {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.numbers {
  gap: var(--sp-24);
}

.number {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.number strong {
  font-size: var(--fs-hero);
  font-variant-numeric: tabular-nums;
  line-height: 1.1;
}

.number span,
.fact dt {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.facts {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin: 0;
}

.fact {
  align-items: baseline;
  justify-content: space-between;
}

.fact dd {
  min-width: 0;
  margin: 0;
  overflow: hidden;
  color: var(--color-text-1);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.fact dd.is-mono {
  font-family: var(--font-family-code);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

</style>
