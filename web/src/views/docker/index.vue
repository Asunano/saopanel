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
import { localizeApiMessage } from '../../errors'
import DockerAccessSettings from './components/DockerAccessSettings.vue'
import DockerComposeTab from './components/DockerComposeTab.vue'
import DockerHostPanel from './components/DockerHostPanel.vue'
import DockerContainersTab from './components/DockerContainersTab.vue'
import DockerImagesTab from './components/DockerImagesTab.vue'
import DockerNetworksTab from './components/DockerNetworksTab.vue'
import DockerVolumesTab from './components/DockerVolumesTab.vue'
import DockerOverviewTab from './components/DockerOverviewTab.vue'

const TABS = [
  { key: 'overview', title: '总览' },
  { key: 'containers', title: '容器' },
  { key: 'images', title: '镜像' },
  { key: 'networks', title: '网络' },
  { key: 'volumes', title: '存储卷' },
  { key: 'compose', title: 'Compose' },
]
const VALID_TABS = new Set(TABS.map((item) => item.key))

const route = useRoute()
const router = useRouter()
const isAdmin = computed(() => session.user?.role === 'admin')

function reasonMessage(code: string | undefined, message: string | undefined): string {
  if (!message) return 'agent 没有返回可用的 Docker 状态'
  return localizeApiMessage(code || '', message)
}

const REASON_LABEL: Record<string, string> = {
  node_offline: '节点离线',
  docker_disabled: '未启用',
  docker_unavailable: 'daemon 不可用',
  permission_denied: '权限不足',
  timeout: '请求超时',
}

function reasonTag(code: string | undefined, fallback: string): string {
  const key = code || fallback
  return REASON_LABEL[key] ?? key
}
const status = ref<DockerStatus | null>(null)
const loading = ref(false)
const refreshing = ref(false)
const error = ref('')
const networkCount = ref<number | null>(null)
const accessVisible = ref(false)

const tab = computed({
  get: () => {
    const key = String(route.query.tab ?? '')
    return VALID_TABS.has(key) ? key : 'overview'
  },
  set: (key: string) => {
    void router.replace({ query: { ...route.query, tab: key } })
  },
})

const canManage = computed(
  () => isAdmin.value && !!status.value?.enabled && !!status.value?.available,
)

const tabItems = computed(() =>
  TABS.map((item) => {
    let badge: number | undefined
    if (item.key === 'containers') badge = status.value?.containers_total
    else if (item.key === 'images') badge = status.value?.images
    else if (item.key === 'networks') badge = networkCount.value ?? undefined
    else if (item.key === 'compose') badge = status.value?.compose_projects
    return { ...item, badge, tone: 'neutral' as const }
  }),
)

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
  <PageShell :fill="canManage">
    <PageHeader
      title="容器"
      description="管理本机 Docker 容器、镜像、网络和 Compose 项目；写操作、日志与资源读取受白名单和二次确认保护。"
      compact
      description-collapsible
    >
      <template #extra>
        <UiButton v-if="isAdmin" @click="accessVisible = true">访问设置</UiButton>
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
        <UiCard v-if="!status.enabled" :bordered="false" title="Docker 管理默认关闭">
          <UiAlert type="warning" title="需要显式开启">
            模块始终注册，方便说明原因，但关闭时不会发布任何 Docker AI 工具，也不会响应管理请求。
            Docker socket 等价于 root，请只在可信宿主机上开启。
            <div class="tags">
              <UiTag size="small" color="orange">
                {{ reasonTag(status.reason_code, 'docker_disabled') }}
              </UiTag>
            </div>
            <p v-if="status.reason" class="hint">{{ reasonMessage(status.reason_code, status.reason) }}</p>
          </UiAlert>
          <DockerHostPanel @changed="loadStatus" />

          <div class="setup">
            <p class="step-title">1. 打开「访问设置」开启（推荐）</p>
            <p class="hint">
              开启、白名单与“允许所有容器”都在弹窗里保存，无需手改配置；保存后重启面板。
            </p>
            <div class="setup-actions">
              <UiButton type="primary" @click="accessVisible = true">打开访问设置</UiButton>
            </div>
            <p class="step-title">2. 或者直接修改 panel.yaml</p>
            <pre class="code"><code>docker:
  enabled: true
  socket: /var/run/docker.sock
  allowed_containers: ["web-*", "db"]
  allow_all_containers: false</code></pre>
            <p class="step-title">3. 可用环境变量覆盖</p>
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
          <p>{{ reasonMessage(status.reason_code, status.reason) }}</p>
          <div class="tags">
            <UiTag size="small" color="red">{{ reasonTag(status.reason_code, 'docker_unavailable') }}</UiTag>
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

        <DockerHostPanel v-if="!status.available" @changed="loadStatus" />

        <div v-else class="docker-fill">
          <UiPageTabs
            v-model:active-key="tab"
            :items="tabItems"
            fill
            aria-label="Docker 分类"
          >
          <template #tab-overview>
            <DockerOverviewTab
              :status="status"
              @navigate="tab = $event"
              @network-count="networkCount = $event"
            />
          </template>
          <template #tab-containers>
            <DockerContainersTab @changed="refreshCounts" />
          </template>
          <template #tab-images>
            <DockerImagesTab @changed="refreshCounts" />
          </template>
          <template #tab-networks>
            <DockerNetworksTab />
          </template>
          <template #tab-volumes>
            <DockerVolumesTab />
          </template>
          <template #tab-compose>
            <DockerComposeTab @changed="refreshCounts" />
          </template>
          </UiPageTabs>
        </div>
      </template>
    </template>
  </PageShell>

  <DockerAccessSettings v-model:visible="accessVisible" @saved="loadStatus" />
</template>

<style scoped>
.docker-fill {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-height: 0;
}

.setup {
  margin-top: var(--sp-16);
}

.setup-actions {
  margin: var(--sp-12) 0 var(--sp-16);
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
  border-radius: var(--border-radius-large);
  background: var(--color-fill-1);
  font-family: var(--font-mono);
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
