<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  PageHeader,
  PageShell,
  UiAlert,
  UiButton,
  UiDescriptions,
  UiInput,
  UiModal,
  UiPageTabs,
  UiTag,
  toast,
} from '../../components/ui'
import { deleteSite, listSites, probeSite, SiteError, type Site } from '../../api/site'
import { formatDate, runtimeText } from './format'
import CertTab from './components/CertTab.vue'
import ConfigTab from './components/ConfigTab.vue'
import BackupTab from './components/BackupTab.vue'
import LogsTab from './components/LogsTab.vue'
import RuntimeTab from './components/RuntimeTab.vue'
import SiteDatabasesTab from './components/SiteDatabasesTab.vue'
import TrashList from './components/TrashList.vue'
import VersionList from './components/VersionList.vue'
import ServiceDialog from '../service/ServiceDialog.vue'

const props = defineProps<{ site: Site; webRoot: string; confDir: string }>()
const emit = defineEmits<{
  (e: 'back'): void
  (e: 'edit', site: Site): void
  (e: 'updated', site: Site): void
  (e: 'deleted'): void
  (e: 'trash-restored', site: Site): void
}>()

const route = useRoute()
const router = useRouter()
const current = ref<Site>({ ...props.site, domains: [...props.site.domains] })
const busy = ref('')
const error = ref('')
const deleteOpen = ref(false)
const deleteConfirm = ref('')
const deleteError = ref('')
const serviceOpen = ref(false)

// The apps a site runs on: nginx serves every site, and a PHP site adds the
// shared php-fpm pool. The dialog shows 未安装 for whichever is missing.
const serviceApps = computed(() => (current.value.runtime === 'php' ? ['nginx', 'php-fpm'] : ['nginx']))

const tabs = [
  { key: 'overview', title: '概览' },
  { key: 'config', title: '配置' },
  { key: 'runtime', title: '运行时' },
  { key: 'databases', title: '数据库' },
  { key: 'logs', title: '日志' },
  { key: 'cert', title: '证书' },
  { key: 'backup', title: '备份' },
  { key: 'versions', title: '版本' },
  { key: 'trash', title: '回收站' },
]
const tabKeys = new Set(tabs.map((tab) => tab.key))

// The section is URL state so refresh and browser back keep the operator on
// the same tab instead of dropping them at 概览.
const activeKey = computed(() => {
  const value = String(route.query.tab ?? 'overview')
  return tabKeys.has(value) ? value : 'overview'
})

function setTab(key: string) {
  void router.push({
    path: route.path,
    query: { ...route.query, id: current.value.id, tab: key },
  })
}

const nginxText: Record<string, string> = {
  managed: '已加载',
  unmanaged: '被其他配置占用',
  missing: '未加载',
}

watch(
  () => props.site,
  (site) => {
    current.value = { ...site, domains: [...site.domains] }
  },
)

const facts = computed(() => [
  { label: '标识', value: current.value.id },
  { label: '根目录', value: current.value.root },
  { label: '运行时', value: runtimeText[current.value.runtime] },
  { label: '当前版本', value: `v${current.value.version}` },
  { label: '模板', value: `${current.value.template}@${current.value.template_version}` },
  { label: 'nginx', value: nginxText[current.value.nginx_state ?? ''] ?? '未知' },
  { label: '最后更新', value: formatDate(current.value.updated_at) },
])

const overview = computed(() => [
  { label: '域名', value: current.value.domains.join(' ') || '—' },
  { label: '配置路径', value: current.value.config_path ?? `${props.confDir}/${current.value.id}.conf` },
  { label: 'nginx 状态', value: nginxText[current.value.nginx_state ?? ''] ?? current.value.nginx_state ?? '—' },
  { label: '冲突', value: current.value.conflict || '—' },
  { label: '探针', value: current.value.probe ? (current.value.probe.error ?? `HTTP ${current.value.probe.status}`) : '未探测' },
])

async function probe() {
  busy.value = 'probe'
  error.value = ''
  try {
    current.value.probe = await probeSite(current.value.id)
    emit('updated', current.value)
    const p = current.value.probe
    if (p?.ok) toast.success(`HTTP ${p.status}（${p.took_ms}ms）`)
    else toast.warning(p?.error ?? `HTTP ${p?.status ?? '?'}`)
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

async function refresh() {
  try {
    const res = await listSites()
    const found = res.sites.find((site) => site.id === current.value.id)
    if (found) {
      current.value = { ...found, domains: [...found.domains] }
      emit('updated', current.value)
    }
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  }
}

function onRestored(site: Site) {
  current.value = { ...site, domains: [...site.domains] }
  emit('updated', current.value)
}

function onTrashRestored(site: Site) {
  emit('trash-restored', site)
  if (site.id === current.value.id) onRestored(site)
}

async function remove() {
  deleteError.value = ''
  if (deleteConfirm.value.trim() !== current.value.id) {
    deleteError.value = 'confirm_required: 输入的站点 ID 不匹配'
    return
  }
  busy.value = 'delete'
  try {
    await deleteSite(current.value.id, deleteConfirm.value.trim())
    toast.success('配置进入回收站，网站目录保留')
    deleteOpen.value = false
    emit('deleted')
  } catch (e) {
    deleteError.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <PageShell fill class="site-detail-page">
    <PageHeader
      :title="current.name || current.id"
      :description="`${runtimeText[current.runtime]} · ${current.domains.join(' ')}`"
      compact
      description-collapsible
    >
      <template #extra>
        <UiButton @click="emit('back')">返回</UiButton>
        <UiButton @click="serviceOpen = true">服务</UiButton>
        <UiButton :loading="busy === 'probe'" @click="probe">探测</UiButton>
        <UiButton @click="emit('edit', current)">编辑</UiButton>
        <UiButton status="danger" @click="deleteOpen = true; deleteConfirm = ''; deleteError = ''">删除</UiButton>
      </template>
    </PageHeader>

    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>

    <UiPageTabs
      :active-key="activeKey"
      :items="tabs"
      aria-label="站点分区"
      @update:active-key="setTab"
    >
      <template #tab-overview>
        <div class="overview">
          <UiDescriptions :data="facts" :column="{ xs: 1, sm: 1, md: 2, xl: 3 }" />
          <UiDescriptions :data="overview" :column="1" />
          <UiTag v-if="current.conflict" size="small" color="orange">{{ current.conflict }}</UiTag>
          <div class="row">
            <UiButton size="small" @click="refresh">刷新站点状态</UiButton>
            <span class="hint">探针通过 loopback + Host 检查当前 nginx 是否真的在服务这个域名。</span>
          </div>
        </div>
      </template>

      <template #tab-config>
        <ConfigTab :site="current" @restored="onRestored" />
      </template>
      <template #tab-runtime>
        <RuntimeTab :site="current" />
      </template>
      <template #tab-databases>
        <SiteDatabasesTab :site="current" />
      </template>
      <template #tab-logs>
        <LogsTab :site="current" />
      </template>
      <template #tab-cert>
        <CertTab :site="current" @changed="refresh" />
      </template>
      <template #tab-backup>
        <BackupTab :site="current" @restored="onRestored" @cloned="refresh" />
      </template>
      <template #tab-versions>
        <VersionList :site="current" @restored="onRestored" />
      </template>
      <template #tab-trash>
        <TrashList :site-id="current.id" @restored="onTrashRestored" @purged="refresh" />
      </template>
    </UiPageTabs>
  </PageShell>

  <ServiceDialog
    :visible="serviceOpen"
    :apps="serviceApps"
    title="站点服务"
    @close="serviceOpen = false"
  />

  <UiModal :visible="deleteOpen" title="删除站点" :width="520" @cancel="deleteOpen = false">
    <div class="delete">
      <UiAlert type="warning">
        删除后配置和数据库绑定关系进入回收站 30 天，恢复站点时会一并恢复绑定；数据库、数据库服务器、
        <code>{{ current.root }}</code> 及 <code>{{ webRoot }}</code> 里的网站内容全部保留，面板不会删除。
      </UiAlert>
      <p>请输入站点 ID <code>{{ current.id }}</code> 确认：</p>
      <UiInput v-model="deleteConfirm" :placeholder="current.id" />
      <p v-if="deleteError" class="error">{{ deleteError }}</p>
      <div class="row actions">
        <UiButton @click="deleteOpen = false">取消</UiButton>
        <UiButton status="danger" :loading="busy === 'delete'" @click="remove">确认删除</UiButton>
      </div>
    </div>
  </UiModal>
</template>

<style scoped>
.site-detail-page {
  height: 100%;
  min-height: 0;
  overflow: hidden;
}

/* Only the section body scrolls; the header and the category strip stay put. */
.site-detail-page :deep(.ui-page-tabs) {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  flex-direction: column;
}

.site-detail-page :deep(.ui-page-tabs-panel) {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
}

.site-detail-page :deep(.ui-tab-panel) {
  width: 100%;
}

.overview,
.delete {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
}

.hint,
.error {
  margin: 0;
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
}

.error {
  color: rgb(var(--danger-6));
}
</style>
