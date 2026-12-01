<script setup lang="ts">
// 网站: the list is the entry point; a site's detail is a separate page state
// so editing, versions and the trash share one owner instead of four modals.

import { computed, onMounted, ref, watch } from 'vue'
import {
  EmptyState,
  ListPage,
  RowActions,
  StatusTag,
  UiButton,
  UiInput,
  UiPopconfirm,
  UiSelect,
  toast,
  type RowActionItem,
} from '../../components/ui'
import {
  listSites,
  probeSite,
  SiteError,
  type NginxState,
  type Site,
  type SiteExtra,
} from '../../api/site'
import CreateWizard from './components/CreateWizard.vue'
import NginxStatusStrip from './components/NginxStatusStrip.vue'
import SiteStatsStrip from './components/SiteStatsStrip.vue'
import SiteTrashDialog from './components/SiteTrashDialog.vue'
import { useSiteBatch } from './components/useBatch'
import { nginxStateLabel, runtimeLabel, siteBackupCell, siteCertCell } from './format'
import SiteDetail from './detail.vue'

const sites = ref<Site[]>([])
const nginx = ref<NginxState>({ ok: false })
const confDir = ref('')
const webRoot = ref('/www')
const error = ref('')
const loading = ref(true)
const busy = ref('')
const extras = ref<Record<string, SiteExtra>>({})

const selected = ref<Site | null>(null)
const wizardOpen = ref(false)
const editingSite = ref<Site | null>(null)
const trashOpen = ref(false)

const columns = [
  { title: '站点', dataIndex: 'name', slotName: 'name', width: 230 },
  { title: '状态', dataIndex: 'runtime', slotName: 'state', width: 160 },
  { title: '根目录', dataIndex: 'root', slotName: 'root', width: 200 },
  { title: '证书', dataIndex: 'cert_not_after', slotName: 'cert', width: 96 },
  { title: '备份', dataIndex: 'backup_count', slotName: 'backup', width: 80 },
  { title: '探针', dataIndex: 'probe', slotName: 'probe', width: 130 },
  { title: '操作', dataIndex: 'id', slotName: 'actions', width: 100, fixed: 'right' as const },
]

const search = ref('')
const runtimeFilter = ref('all')
const page = ref(1)
const pageSize = ref(20)
const runtimeOptions = [
  { label: '全部', value: 'all' },
  { label: '静态', value: 'static' },
  { label: 'PHP', value: 'php' },
  { label: '反向代理', value: 'proxy' },
]

const filtered = computed(() => {
  const needle = search.value.trim().toLowerCase()
  return sites.value.filter((site) => {
    if (runtimeFilter.value !== 'all' && site.runtime !== runtimeFilter.value) return false
    if (!needle) return true
    return [site.id, site.name, site.root, ...(site.domains ?? [])].some((value) =>
      (value ?? '').toLowerCase().includes(needle),
    )
  })
})

const paged = computed(() =>
  filtered.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value),
)

const { selectedKeys, selectedSummary, busy: batchBusy, prune, batchProbe, batchArchive } =
  useSiteBatch(sites, search, refresh)

watch([search, runtimeFilter], () => {
  page.value = 1
  selectedKeys.value = []
})

function resetFilters() {
  search.value = ''
  runtimeFilter.value = 'all'
  page.value = 1
}

function rowActions(site: Site): RowActionItem[] {
  return [
    { key: 'detail', label: '详情' },
    { key: 'edit', label: '编辑' },
    {
      key: 'probe',
      label: busy.value === site.id ? '探测中…' : '探测',
      disabled: !!busy.value,
    },
  ]
}

function onRowAction(key: string, site: Site) {
  if (key === 'detail') selected.value = site
  else if (key === 'edit') startEdit(site)
  else if (key === 'probe') void probe(site)
}

async function refresh() {
  try {
    const res = await listSites()
    sites.value = res.sites
    nginx.value = res.nginx
    confDir.value = res.conf_dir
    webRoot.value = res.web_root || '/www'
    extras.value = res.extras ?? {}
    prune()
    if (selected.value) {
      const found = res.sites.find((site) => site.id === selected.value?.id)
      if (found) selected.value = found
    }
    if ((page.value - 1) * pageSize.value >= filtered.value.length) page.value = 1
    error.value = ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : '读取失败'
  } finally {
    loading.value = false
  }
}

function startCreate() {
  editingSite.value = null
  wizardOpen.value = true
}

function startEdit(site: Site) {
  editingSite.value = { ...site, domains: [...site.domains] }
  wizardOpen.value = true
}

async function onCreated(site: Site) {
  await refresh()
  selected.value = sites.value.find((row) => row.id === site.id) ?? site
}

async function onSaved(site: Site) {
  await refresh()
  if (selected.value?.id === site.id) {
    selected.value = sites.value.find((row) => row.id === site.id) ?? site
  }
}

async function onBack() {
  selected.value = null
  await refresh()
}

function onUpdated(site: Site) {
  selected.value = site
  const index = sites.value.findIndex((row) => row.id === site.id)
  if (index >= 0) sites.value[index] = site
}

async function onDeleted() {
  selected.value = null
  await refresh()
}

async function onTrashRestored(site: Site) {
  await refresh()
  if (selected.value?.id === site.id) {
    selected.value = sites.value.find((row) => row.id === site.id) ?? site
  }
}

async function probe(site: Site) {
  busy.value = site.id
  try {
    const result = await probeSite(site.id)
    site.probe = result
    if (selected.value?.id === site.id) selected.value = { ...selected.value, probe: result }
    if (result.ok) toast.success(`${site.id}: HTTP ${result.status}（${result.took_ms}ms）`)
    else toast.warning(`${site.id}: ${result.error ?? `HTTP ${result.status}`}`)
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

onMounted(refresh)
</script>

<template>
  <SiteDetail
    v-if="selected"
    :site="selected"
    :web-root="webRoot"
    :conf-dir="confDir"
    @back="onBack"
    @edit="startEdit"
    @updated="onUpdated"
    @deleted="onDeleted"
    @trash-restored="onTrashRestored"
  />

  <ListPage
    v-else
    title="网站"
    description="站点模型渲染为 site-conf 里的一个文件；校验与 reload 由节点 agent 执行，失败自动回滚。"
    :columns="columns"
    :data="paged"
    :loading="loading"
    :error="error"
    :total="filtered.length"
    :page="page"
    :page-size="pageSize"
    row-key="id"
    selectable
    description-collapsible
    :scroll-x="1050"
    v-model:selected-keys="selectedKeys"
    @page-change="(next) => (page = next)"
    @page-size-change="(size) => ((pageSize = size), (page = 1))"
  >
    <template #before>
      <div class="site-top">
        <SiteStatsStrip v-if="sites.length" :sites="sites" :extras="extras" />
        <div class="banner">
          <NginxStatusStrip :nginx="nginx" :conf-dir="confDir" :web-root="webRoot" />
        </div>
      </div>
    </template>

    <template #toolbar-start>
      <UiButton type="primary" @click="startCreate">新建站点</UiButton>
      <UiButton @click="trashOpen = true">回收站</UiButton>
    </template>

    <template #toolbar-context>
      <template v-if="selectedKeys.length">
        <span class="hint">已选 {{ selectedKeys.length }} 个站点</span>
        <UiPopconfirm
          :content="`逐个探测 ${selectedSummary}：每个站点问一次 nginx 的回环响应，失败的单独报出来，不中断后面的站点。`"
          @ok="batchProbe"
        >
          <UiButton :loading="batchBusy">批量探测</UiButton>
        </UiPopconfirm>
        <UiPopconfirm
          :content="`把 ${selectedSummary} 的配置和数据库绑定移入回收站，30 天内可恢复；数据库、服务器和网站目录保留，不会被删除。`"
          @ok="batchArchive"
        >
          <UiButton status="danger" :loading="batchBusy">移入回收站</UiButton>
        </UiPopconfirm>
      </template>
    </template>

    <template #toolbar-end>
      <div class="filter-field">
        <UiSelect v-model="runtimeFilter" :options="runtimeOptions" />
      </div>
      <UiInput v-model="search" placeholder="搜索域名、名称或根目录" allow-clear class="search" />
      <UiButton :loading="loading" @click="refresh">刷新</UiButton>
    </template>

    <template #name="{ record }">
      <div class="site">
        <strong>{{ record.name || record.id }}</strong>
        <code class="domains">{{ record.domains.join(' ') }}</code>
      </div>
    </template>

    <template #state="{ record }">
      <div class="tags">
        <span class="runtime">{{ runtimeLabel(record.runtime) }}</span>
        <StatusTag
          :tone="record.nginx_state === 'managed' ? 'success' : record.nginx_state === 'unmanaged' ? 'warning' : 'neutral'"
          :text="nginxStateLabel(record.nginx_state)"
        />
        <StatusTag v-if="record.tls" tone="info" text="HTTPS" />
      </div>
    </template>

    <template #root="{ record }">
      <code class="path" :title="record.root">{{ record.root }}</code>
    </template>

    <template #backup="{ record }">
      <StatusTag :tone="siteBackupCell(extras[record.id]).tone" :text="siteBackupCell(extras[record.id]).text" />
    </template>

    <template #cert="{ record }">
      <StatusTag :tone="siteCertCell(extras[record.id]).tone" :text="siteCertCell(extras[record.id]).text" />
    </template>

    <template #probe="{ record }">
      <StatusTag
        v-if="record.probe"
        :tone="record.probe.ok ? 'success' : 'danger'"
        :text="record.probe.error ?? `HTTP ${record.probe.status}`"
      />
      <span v-else class="hint">未探测</span>
    </template>

    <template #actions="{ record }">
      <RowActions :actions="rowActions(record)" :max-visible="1" @action="onRowAction($event, record)" />
    </template>

    <template #empty>
      <EmptyState
        :kind="sites.length ? 'filtered' : 'empty'"
        :title="sites.length ? '没有匹配的站点' : '还没有站点'"
        :reason="sites.length ? '当前搜索或运行环境筛选下没有站点。' : '创建第一个站点后，这里会显示配置、证书与探针状态。'"
        :next="sites.length ? '调整筛选条件或清除搜索后再试。' : '域名、根目录和模板都可以在创建向导里确认。'"
        :cta="sites.length ? '清除筛选' : '新建站点'"
        @action="sites.length ? resetFilters() : startCreate()"
      />
    </template>
  </ListPage>

  <CreateWizard
    v-model:visible="wizardOpen"
    :site="editingSite"
    :sites="sites"
    :web-root="webRoot"
    :conf-dir="confDir"
    @created="onCreated"
    @saved="onSaved"
  />

  <SiteTrashDialog
    v-model:visible="trashOpen"
    @restored="onTrashRestored"
    @purged="refresh"
  />
</template>

<style scoped>
.site { display: flex; flex-direction: column; min-width: 0; }
.domains, .path { color: var(--color-text-3); font-size: var(--fs-hint); }
.path { display: inline-block; max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; vertical-align: bottom; }
.tags { display: flex; flex-wrap: wrap; align-items: center; gap: var(--sp-4); }
.runtime { color: var(--color-text-2); font-size: var(--fs-hint); }
.hint { color: var(--color-text-3); font-size: var(--fs-hint); }
.search { width: 220px; }
.filter-field { flex: 0 0 150px; width: 150px; max-width: 100%; }
.site-top { display: flex; flex-direction: column; gap: var(--sp-12); min-width: 0; }
.banner {
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-2);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  overflow-wrap: anywhere;
}

@media (max-width: 720px) {
  .banner { flex: 1 1 100%; margin-left: 0; }
  .search, .filter-field { flex: 1 1 100%; width: 100%; }
}
</style>
