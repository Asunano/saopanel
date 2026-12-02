<script setup lang="ts">
// The section body rendered inside SiteSettingsModal. Navigation, URL state and
// the destructive actions live in the modal shell; this file only maps the
// active section to the existing site components.
import { computed } from 'vue'
import { UiButton, UiDescriptions, UiTag } from '../../components/ui'
import type { Site } from '../../api/site'
import { formatDate, runtimeText } from './format'
import CertTab from './components/CertTab.vue'
import ConfigTab from './components/ConfigTab.vue'
import BackupTab from './components/BackupTab.vue'
import LogsTab from './components/LogsTab.vue'
import RuntimeTab from './components/RuntimeTab.vue'
import SiteDatabasesTab from './components/SiteDatabasesTab.vue'
import TrashList from './components/TrashList.vue'
import VersionList from './components/VersionList.vue'

const props = defineProps<{
  site: Site
  activeKey: string
  webRoot: string
  confDir: string
}>()

const emit = defineEmits<{
  (e: 'updated', site: Site): void
  (e: 'refresh'): void
  (e: 'trash-restored', site: Site): void
}>()

const nginxText: Record<string, string> = {
  managed: '已加载',
  unmanaged: '被其他配置占用',
  missing: '未加载',
}

const facts = computed(() => [
  { label: '标识', value: props.site.id },
  { label: '根目录', value: props.site.root },
  { label: '运行时', value: runtimeText[props.site.runtime] },
  { label: '当前版本', value: `v${props.site.version}` },
  { label: '模板', value: `${props.site.template}@${props.site.template_version}` },
  { label: 'nginx', value: nginxText[props.site.nginx_state ?? ''] ?? '未知' },
  { label: '最后更新', value: formatDate(props.site.updated_at) },
])

const overview = computed(() => [
  { label: '域名', value: props.site.domains.join(' ') || '—' },
  {
    label: '配置路径',
    value: props.site.config_path ?? `${props.confDir}/${props.site.id}.conf`,
  },
  {
    label: 'nginx 状态',
    value: nginxText[props.site.nginx_state ?? ''] ?? props.site.nginx_state ?? '—',
  },
  { label: '冲突', value: props.site.conflict || '—' },
  {
    label: '探针',
    value: props.site.probe
      ? (props.site.probe.error ?? `HTTP ${props.site.probe.status}`)
      : '未探测',
  },
])

function onRestored(site: Site) {
  emit('updated', site)
}

function onTrashRestored(site: Site) {
  emit('updated', site)
  emit('trash-restored', site)
}
</script>

<template>
  <div class="settings-section">
    <template v-if="activeKey === 'overview'">
      <UiDescriptions :data="facts" :column="{ xs: 1, sm: 1, md: 2, xl: 3 }" />
      <UiDescriptions :data="overview" :column="1" />
      <UiTag v-if="site.conflict" size="small" color="orange">{{ site.conflict }}</UiTag>
      <div class="row">
        <UiButton size="small" @click="emit('refresh')">刷新站点状态</UiButton>
        <span class="hint">
          探针通过 loopback + Host 检查当前 nginx 是否真的在服务这个域名。
        </span>
      </div>
    </template>

    <ConfigTab
      v-else-if="activeKey === 'config'"
      :site="site"
      @restored="onRestored"
    />
    <RuntimeTab v-else-if="activeKey === 'runtime'" :site="site" />
    <SiteDatabasesTab v-else-if="activeKey === 'databases'" :site="site" />
    <LogsTab v-else-if="activeKey === 'logs'" :site="site" />
    <CertTab
      v-else-if="activeKey === 'cert'"
      :site="site"
      @changed="emit('refresh')"
    />
    <BackupTab
      v-else-if="activeKey === 'backup'"
      :site="site"
      @restored="onRestored"
      @cloned="emit('refresh')"
    />
    <VersionList
      v-else-if="activeKey === 'versions'"
      :site="site"
      @restored="onRestored"
    />
    <TrashList
      v-else-if="activeKey === 'trash'"
      :site-id="site.id"
      @restored="onTrashRestored"
      @purged="emit('refresh')"
    />
  </div>
</template>

<style scoped>
.settings-section {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
  min-width: 0;
}

.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
