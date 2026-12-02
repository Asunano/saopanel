<script setup lang="ts">
// Sites are a list and a detail, not two pages: the selected id lives in the
// URL so refresh, browser back and a shared link all reopen the same site and
// section. The list itself only renders what the current filter produced.
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { toast } from '../../components/ui'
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
import SiteListPanel from './components/SiteListPanel.vue'
import SiteStatsStrip from './components/SiteStatsStrip.vue'
import SiteTrashDialog from './components/SiteTrashDialog.vue'
import { useSiteBatch } from './components/useBatch'
import SiteDetail from './detail.vue'

const route = useRoute()
const router = useRouter()

const sites = ref<Site[]>([])
const nginx = ref<NginxState>({ ok: false })
const confDir = ref('')
const webRoot = ref('/www')
const error = ref('')
const loading = ref(true)
const busy = ref('')
const extras = ref<Record<string, SiteExtra>>({})

const wizardOpen = ref(false)
const editingSite = ref<Site | null>(null)
const trashOpen = ref(false)

const search = ref('')
const runtimeFilter = ref('all')
const page = ref(1)
const pageSize = ref(20)

const selectedId = computed(() => String(route.query.id ?? ''))
const selected = computed(
  () => sites.value.find((site) => site.id === selectedId.value) ?? null,
)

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

const runtimeCounts = computed(() => ({
  all: sites.value.length,
  static: sites.value.filter((site) => site.runtime === 'static').length,
  php: sites.value.filter((site) => site.runtime === 'php').length,
  proxy: sites.value.filter((site) => site.runtime === 'proxy').length,
}))

const { selectedKeys, busy: batchBusy, prune, batchProbe, batchArchive } = useSiteBatch(
  sites,
  search,
  refresh,
)

watch([search, runtimeFilter], () => {
  page.value = 1
  selectedKeys.value = []
})

watch([loading, selectedId], () => {
  if (loading.value || !selectedId.value) return
  if (!sites.value.some((site) => site.id === selectedId.value)) {
    void router.replace({ path: route.path, query: listQuery() })
  }
})

function listQuery() {
  const query = { ...route.query }
  delete query.id
  delete query.tab
  return query
}

function openDetail(site: Site) {
  void router.push({
    path: route.path,
    query: { ...route.query, id: site.id, tab: 'overview' },
  })
}

function closeDetail() {
  void router.push({ path: route.path, query: listQuery() })
}

function resetFilters() {
  search.value = ''
  runtimeFilter.value = 'all'
  page.value = 1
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
  openDetail(sites.value.find((row) => row.id === site.id) ?? site)
}

async function onSaved(site: Site) {
  await refresh()
  if (selected.value?.id === site.id) {
    const index = sites.value.findIndex((row) => row.id === site.id)
    if (index >= 0) sites.value[index] = site
  }
}

async function onBack() {
  closeDetail()
  await refresh()
}

function onUpdated(site: Site) {
  const index = sites.value.findIndex((row) => row.id === site.id)
  if (index >= 0) sites.value[index] = site
}

async function onDeleted() {
  closeDetail()
  await refresh()
}

async function onTrashRestored(site: Site) {
  await refresh()
  const index = sites.value.findIndex((row) => row.id === site.id)
  if (index >= 0) sites.value[index] = site
}

async function probe(site: Site) {
  busy.value = site.id
  try {
    const result = await probeSite(site.id)
    const index = sites.value.findIndex((row) => row.id === site.id)
    if (index >= 0) sites.value[index] = { ...sites.value[index], probe: result }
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

  <SiteListPanel
    v-else
    :sites="sites"
    :rows="paged"
    :extras="extras"
    :loading="loading"
    :error="error"
    :total="filtered.length"
    :page="page"
    :page-size="pageSize"
    :selected-keys="selectedKeys"
    :runtime="runtimeFilter"
    :search="search"
    :runtime-counts="runtimeCounts"
    :busy="busy || (batchBusy ? 'batch' : '')"
    @update:runtime="runtimeFilter = $event"
    @update:search="search = $event"
    @update:selected-keys="selectedKeys = $event"
    @page-change="page = $event"
    @page-size-change="(size) => ((pageSize = size), (page = 1))"
    @refresh="refresh"
    @create="startCreate"
    @trash="trashOpen = true"
    @detail="openDetail"
    @edit="startEdit"
    @probe="probe"
    @clear-filters="resetFilters"
    @batch-probe="batchProbe"
    @batch-archive="batchArchive"
  >
    <template #before>
      <div class="site-top">
        <SiteStatsStrip v-if="sites.length" :sites="sites" :extras="extras" />
        <div class="banner">
          <NginxStatusStrip :nginx="nginx" :conf-dir="confDir" :web-root="webRoot" />
        </div>
      </div>
    </template>
  </SiteListPanel>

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
.site-top {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-12);
}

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
  .banner {
    flex: 1 1 100%;
  }
}
</style>
