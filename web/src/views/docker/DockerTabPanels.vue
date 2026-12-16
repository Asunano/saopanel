<script setup lang="ts">
// P10 T12: the nine in-page Docker tabs. The shell keeps the status read and
// the access dialog; this component owns only the strip, the nine panels and
// the events a panel sends back to the shell.
import { computed } from 'vue'
import type { DockerMirrorConfig, DockerStatus } from '../../api/docker'
import { UiButton, UiPageTabs } from '../../components/ui'
import { DOCKER_TABS, DOCKER_TAB_KEYS } from './tabs'
import DockerComposeTab from './components/DockerComposeTab.vue'
import DockerContainersTab from './components/DockerContainersTab.vue'
import DockerImagesTab from './components/DockerImagesTab.vue'
import DockerNetworksTab from './components/DockerNetworksTab.vue'
import DockerOnlineImagesTab from './components/DockerOnlineImagesTab.vue'
import DockerOverviewTab from './components/DockerOverviewTab.vue'
import DockerPruneMenu from './components/DockerPruneMenu.vue'
import DockerRegistriesTab from './components/DockerRegistriesTab.vue'
import DockerSettingsTab from './components/DockerSettingsTab.vue'
import DockerVolumesTab from './components/DockerVolumesTab.vue'

const props = defineProps<{
  status: DockerStatus
  networkCount?: number | null
  activeTab: string
  refreshToken?: number
}>()
const emit = defineEmits<{
  (e: 'update:activeTab', key: string): void
  (e: 'changed'): void
  (e: 'network-count', total: number): void
  (e: 'mirrors-saved', config: DockerMirrorConfig): void
  (e: 'pruned'): void
  (e: 'open-access'): void
}>()

const tab = computed({
  get: () => (DOCKER_TAB_KEYS.has(props.activeTab) ? props.activeTab : 'overview'),
  set: (key: string) => emit('update:activeTab', key),
})

const tabItems = computed(() =>
  DOCKER_TABS.map((item) => {
    let badge: number | undefined
    if (item.key === 'containers') badge = props.status.containers_total
    else if (item.key === 'images') badge = props.status.images
    else if (item.key === 'networks') badge = props.networkCount ?? undefined
    else if (item.key === 'compose') badge = props.status.compose_projects
    return { ...item, badge, tone: 'neutral' as const }
  }),
)
</script>

<template>
  <div class="docker-fill">
    <UiPageTabs
      v-model:active-key="tab"
      :items="tabItems"
      fill
      aria-label="Docker 分类"
    >
      <template #extra>
        <DockerPruneMenu @pruned="emit('pruned')" />
        <UiButton @click="emit('open-access')">访问设置</UiButton>
      </template>
      <template #tab-overview>
        <DockerOverviewTab
          :status="status"
          :network-count="networkCount"
          :refresh-token="refreshToken"
          @navigate="tab = $event"
          @network-count="emit('network-count', $event)"
        />
      </template>
      <template #tab-containers>
        <DockerContainersTab
          :running-total="status.containers_running"
          :refresh-token="refreshToken"
          @changed="emit('changed')"
        />
      </template>
      <template #tab-online-images>
        <DockerOnlineImagesTab @changed="emit('changed')" />
      </template>
      <template #tab-images>
        <DockerImagesTab :refresh-token="refreshToken" @changed="emit('changed')" />
      </template>
      <template #tab-networks>
        <DockerNetworksTab
          :refresh-token="refreshToken"
          @changed="emit('network-count', $event)"
        />
      </template>
      <template #tab-volumes>
        <DockerVolumesTab :refresh-token="refreshToken" />
      </template>
      <template #tab-compose>
        <DockerComposeTab @changed="emit('changed')" />
      </template>
      <template #tab-registries>
        <DockerRegistriesTab @changed="emit('changed')" />
      </template>
      <template #tab-settings>
        <DockerSettingsTab
          @changed="emit('changed')"
          @mirrors-saved="emit('mirrors-saved', $event)"
        />
      </template>
    </UiPageTabs>
  </div>
</template>

<style scoped>
.docker-fill {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-height: 0;
}
</style>
