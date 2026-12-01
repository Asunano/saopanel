<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  describeDockerError,
  getDockerStatus,
  type DockerStatus,
} from '../../api/docker'
import {
  PageHeader,
  PageShell,
  UiAlert,
  UiButton,
  UiCard,
  UiPageTabs,
  UiSkeleton,
  UiTag,
} from '../../components/ui'
import { session } from '../../state'
import DockerComposeTab from './components/DockerComposeTab.vue'
import DockerContainersTab from './components/DockerContainersTab.vue'
import DockerImagesTab from './components/DockerImagesTab.vue'
import DockerNetworksTab from './components/DockerNetworksTab.vue'
import DockerStatusBar from './components/DockerStatusBar.vue'

const TABS = [
  { key: 'containers', title: '容器' },
  { key: 'images', title: '镜像' },
  { key: 'networks', title: '网络' },
  { key: 'compose', title: 'Compose' },
]
const VALID_TABS = new Set(TABS.map((item) => item.key))

const route = useRoute()
const router = useRouter()
const isAdmin = computed(() => session.user?.role === 'admin')
const status = ref<DockerStatus | null>(null)
const loading = ref(false)
const refreshing = ref(false)
const error = ref('')

const tab = computed({
  get: () => {
    const key = String(route.query.tab ?? '')
    return VALID_TABS.has(key) ? key : 'containers'
  },
  set: (key: string) => {
    void router.replace({ query: { ...route.query, tab: key } })
  },
})

function scrollToTop() {
  document.getElementById('main-content')?.scrollTo({ top: 0, behavior: 'auto' })
}

async function loadStatus() {
  if (!isAdmin.value || loading.value || refreshing.value) return
  if (status.value) refreshing.value = true
  else loading.value = true
  try {
    status.value = await getDockerStatus()
    error.value = ''
  } catch (e) {
    error.value = describeDockerError(e)
  } finally {
    loading.value = false
    refreshing.value = false
  }
}

async function refreshCounts() {
  if (!status.value?.available) return
  try {
    status.value = await getDockerStatus()
  } catch {
    // The tab already refreshed its own data; stale counters are less useful
    // than replacing a good page with a background error.
  }
}

watch(
  isAdmin,
  (admin) => {
    if (!admin) {
      status.value = null
      loading.value = false
      return
    }
    if (!status.value && !loading.value) void loadStatus()
  },
  { immediate: true },
)

watch(tab, () => {
  void nextTick(scrollToTop)
})
</script>

<template>
  <PageShell>
    <PageHeader
      title="容器"
      description="管理本机 Docker 容器、镜像、网络和 Compose 项目；v1 仅本机/同机 agent。默认关闭，写操作与日志/资源受白名单约束。"
      compact
      description-collapsible
    >
      <template #extra>
        <UiButton v-if="isAdmin" :loading="refreshing" @click="loadStatus">
          刷新状态
        </UiButton>
      </template>
    </PageHeader>

    <UiAlert v-if="!isAdmin" type="warning" title="仅管理员可用">
      Docker 管理会接触宿主机 Docker daemon，只对管理员开放。当前账号不会发起任何
      Docker 请求。
    </UiAlert>

    <template v-else>
      <UiAlert v-if="error" type="error" title="Docker 状态读取失败">
        {{ error }}
        <template #action>
          <UiButton size="small" @click="loadStatus">重试</UiButton>
        </template>
      </UiAlert>

      <UiSkeleton v-if="loading && !status" :animation="true" />

      <template v-else-if="status">
        <DockerStatusBar :status="status" />

        <UiCard v-if="!status.enabled" :bordered="false" title="Docker 管理默认关闭">
          <UiAlert type="warning" title="需要显式开启">
            模块始终注册，方便说明原因，但关闭时不会发布任何 Docker AI 工具，也不会响应管理请求。
            Docker socket 等价于 root，请只在可信宿主机上开启。
            <div class="tags">
              <UiTag size="small" color="orange">
                {{ status.reason_code || 'docker_disabled' }}
              </UiTag>
            </div>
            <p v-if="status.reason" class="hint">{{ status.reason }}</p>
          </UiAlert>
          <div class="setup">
            <p class="step-title">1. 修改 panel.yaml</p>
            <pre class="code"><code>docker:
  enabled: true
  socket: /var/run/docker.sock
  allowed_containers: ["web-*", "db"]
  allow_all_containers: false</code></pre>
            <p class="step-title">2. 可用环境变量覆盖</p>
            <div class="tags">
              <UiTag size="small">SAOPANEL_DOCKER_ENABLED</UiTag>
              <UiTag size="small">SAOPANEL_DOCKER_SOCKET</UiTag>
              <UiTag size="small">SAOPANEL_DOCKER_ALLOW_ALL</UiTag>
            </div>
            <p class="hint">
              非默认 socket 时，panel.yaml 与 etc/agent/agent.yaml 都要设置，或在两侧设置
              SAOPANEL_DOCKER_SOCKET。enabled 与白名单只在 panel 侧生效；修改后需要重启面板。
            </p>
          </div>
        </UiCard>

        <UiAlert
          v-else-if="!status.available"
          type="error"
          title="Docker daemon 不可用"
        >
          <p>{{ status.reason || 'agent 没有返回可用的 Docker 状态' }}</p>
          <div class="tags">
            <UiTag size="small" color="red">{{ status.reason_code || 'docker_unavailable' }}</UiTag>
            <UiTag v-if="status.socket" size="small" color="gray">{{ status.socket }}</UiTag>
          </div>
          <p class="hint">
            在宿主机确认 Docker 服务正在运行且 socket 路径正确；如果使用非默认 socket，
            面板和 agent 两侧都必须配置。
          </p>
          <template #action>
            <UiButton size="small" :loading="refreshing" @click="loadStatus">重试</UiButton>
          </template>
        </UiAlert>

        <UiPageTabs
          v-else
          v-model:active-key="tab"
          :items="TABS"
          aria-label="Docker 分类"
        >
          <template #tab-containers>
            <DockerContainersTab @changed="refreshCounts" />
          </template>
          <template #tab-images>
            <DockerImagesTab @changed="refreshCounts" />
          </template>
          <template #tab-networks>
            <DockerNetworksTab />
          </template>
          <template #tab-compose>
            <DockerComposeTab @changed="refreshCounts" />
          </template>
        </UiPageTabs>
      </template>
    </template>
  </PageShell>
</template>

<style scoped>
.setup {
  margin-top: var(--sp-16);
}

.step-title {
  margin: 0 0 var(--sp-8);
  color: var(--color-text-2);
  font-size: var(--fs-body);
  font-weight: 600;
}

.code {
  margin: 0 0 var(--sp-16);
  padding: var(--sp-12);
  overflow-x: auto;
  border: 1px solid var(--color-border-2);
  border-radius: var(--sp-8);
  background: var(--color-fill-1);
  font-family: var(--font-family-code);
  font-size: var(--fs-hint);
  line-height: 1.6;
}

.tags {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
  margin-bottom: var(--sp-12);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
