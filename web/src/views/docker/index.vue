<script setup lang="ts">
// The Docker page shell: it reads one status snapshot, owns the access dialog
// and the URL-backed tab key, and delegates the three gates and the nine
// panels to DockerPageGate / DockerTabPanels.
import { computed, nextTick, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  describeDockerError,
  getDockerStatus,
  type DockerMirrorConfig,
  type DockerStatus,
} from '../../api/docker'
import { PageShell } from '../../components/ui'
import { session } from '../../state'
import { DOCKER_TAB_KEYS } from './tabs'
import DockerAccessSettings from './components/DockerAccessSettings.vue'
import DockerHostPanel from './components/DockerHostPanel.vue'
import DockerSettingsTab from './components/DockerSettingsTab.vue'
import DockerPageGate from './DockerPageGate.vue'
import DockerTabPanels from './DockerTabPanels.vue'

const route = useRoute()
const router = useRouter()
const isAdmin = computed(() => session.user?.role === 'admin')

const status = ref<DockerStatus | null>(null)
const loading = ref(false)
const refreshing = ref(false)
const error = ref('')
const networkCount = ref<number | null>(null)
const accessVisible = ref(false)
// Bumped after a bulk cleanup so every list tab reloads; the tab strip is the
// only place the prune menu lives, so the token is the way back into a panel.
const refreshToken = ref(0)
// The settings save is the latest mirror choice. Keeping it here (instead of
// only in the settings card) lets the host install card use it without waiting
// for its own host snapshot to refresh.
const savedMirror = ref<DockerMirrorConfig | undefined>(undefined)
const hostPanel = ref<InstanceType<typeof DockerHostPanel> | null>(null)

const tab = computed({
  get: () => {
    const key = String(route.query.tab ?? '')
    return DOCKER_TAB_KEYS.has(key) ? key : 'overview'
  },
  set: (key: string) => {
    void router.replace({ query: { ...route.query, tab: key } })
  },
})

const canManage = computed(
  () => isAdmin.value && !!status.value?.enabled && !!status.value?.available,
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

function onMirrorsSaved(config: DockerMirrorConfig) {
  savedMirror.value = config
  // Refresh the host card so its facts and install mirror are no longer the
  // pre-save snapshot. The override above already covers the install body if
  // this read fails.
  void hostPanel.value?.refresh()
}

function onNetworksChanged(total: number) {
  networkCount.value = total
  void refreshCounts()
}

// The prune menu lives in the tab strip, so the list it cleaned is whatever tab
// is open: reload the status snapshot and tell every panel to reload itself.
function onPruned() {
  refreshToken.value += 1
  void loadStatus()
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
  <div class="page-fragment">
  <PageShell :fill="canManage">
    <DockerPageGate
      :status="status"
      :error="error"
      :loading="loading"
      :refreshing="refreshing"
      :is-admin="isAdmin"
      @retry="loadStatus"
      @open-access="accessVisible = true"
    >
      <DockerHostPanel ref="hostPanel" :mirror-override="savedMirror" @changed="loadStatus" />
      <DockerSettingsTab @changed="loadStatus" @mirrors-saved="onMirrorsSaved" />
    </DockerPageGate>

    <DockerTabPanels
      v-if="status?.enabled && status.available"
      v-model:active-tab="tab"
      :status="status"
      :network-count="networkCount"
      :refresh-token="refreshToken"
      @changed="refreshCounts"
      @network-count="onNetworksChanged"
      @mirrors-saved="onMirrorsSaved"
      @pruned="onPruned"
      @open-access="accessVisible = true"
    />
  </PageShell>

  <DockerAccessSettings v-model:visible="accessVisible" @saved="loadStatus" />
</div>
</template>
