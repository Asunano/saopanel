<script setup lang="ts">
// Two object models, two views: managed servers (master/detail) and external
// read-only sources. A source's detail stays a full page so its sections have
// room; the registry panel keeps its own filters and selection.
import { onMounted, ref } from 'vue'
import { PageHeader, PageShell, UiButton, UiPageTabs } from '../../components/ui'
import { listApps } from '../../api/appstore'
import type { DatabaseSource } from '../../api/database'
import DatabaseServers from './components/DatabaseServers.vue'
import SourceDetail from './components/SourceDetail.vue'
import SourceRegistryPanel from './components/SourceRegistryPanel.vue'

const view = ref('servers')
const selected = ref<DatabaseSource | null>(null)
const sourceCount = ref(0)
const phpMyAdminInstalled = ref(false)
const registry = ref<InstanceType<typeof SourceRegistryPanel> | null>(null)

const tabs = [
  { key: 'servers', title: '服务器数据库' },
  { key: 'sources', title: '外部只读源' },
]

async function loadPhpMyAdminStatus() {
  try {
    const apps = await listApps()
    phpMyAdminInstalled.value = apps.some(
      (app) =>
        app.capabilities.includes('phpmyadmin') &&
        (app.state === 'running' || app.state === 'stopped'),
    )
  } catch {
    phpMyAdminInstalled.value = false
  }
}

function openPhpMyAdmin() {
  window.open('/phpmyadmin/', '_blank', 'noopener,noreferrer')
}

function onUpdated(source: DatabaseSource) {
  registry.value?.apply(source)
  selected.value = source
}

function onUnregistered() {
  selected.value = null
  void registry.value?.reload()
}

onMounted(loadPhpMyAdminStatus)
</script>

<template>
  <SourceDetail
    v-if="selected"
    :source="selected"
    @back="selected = null"
    @updated="onUpdated"
    @unregistered="onUnregistered"
  />

  <PageShell v-else fill class="database-page">
    <PageHeader
      title="数据库"
      description="管理 MariaDB / PostgreSQL 实例的数据库、账号、备份与连接信息；外部只读源单独归档。"
      compact
      description-collapsible
    >
      <template #extra>
        <div class="chips">
          <template v-if="phpMyAdminInstalled">
            <UiButton @click="openPhpMyAdmin">打开 phpMyAdmin</UiButton>
          </template>
          <template v-else>
            <span class="hint">未检测到 phpMyAdmin</span>
            <UiButton size="small" type="text" @click="loadPhpMyAdminStatus">重新检测</UiButton>
          </template>
        </div>
      </template>
    </PageHeader>

    <UiPageTabs
      v-model:active-key="view"
      :items="tabs.map((tab) => (tab.key === 'sources' ? { ...tab, badge: sourceCount } : tab))"
      aria-label="数据库视图"
    >
      <template #tab-servers>
        <DatabaseServers />
      </template>
      <template #tab-sources>
        <SourceRegistryPanel
          ref="registry"
          @open="selected = $event"
          @count="sourceCount = $event"
        />
      </template>
    </UiPageTabs>
  </PageShell>
</template>

<style scoped>
.database-page {
  height: 100%;
  min-height: 0;
  overflow: hidden;
}

.database-page :deep(.ui-page-tabs) {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  flex-direction: column;
}

.database-page :deep(.ui-page-tabs-panel) {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  flex-direction: column;
}

.database-page :deep(.ui-tab-panel) {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  flex-direction: column;
}

.chips {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .database-page :deep(.ui-page-tabs-head) {
    margin-bottom: 0;
  }
}
</style>
