<script setup lang="ts">
// 网站: the list is the entry point; a site's detail is a separate page state
// so editing, versions and the trash share one owner instead of four modals.

import { computed, onMounted, ref } from 'vue'
import { ListPage, UiButton, UiInput, UiModal, UiTag, toast } from '../../components/ui'
import {
  listSites,
  probeSite,
  SiteError,
  type NginxState,
  type Site,
} from '../../api/site'
import CreateWizard from './components/CreateWizard.vue'
import TrashList from './components/TrashList.vue'
import SiteDetail from './detail.vue'

const sites = ref<Site[]>([])
const nginx = ref<NginxState>({ ok: false })
const confDir = ref('')
const webRoot = ref('/www')
const error = ref('')
const loading = ref(true)
const busy = ref('')

const selected = ref<Site | null>(null)
const wizardOpen = ref(false)
const editingSite = ref<Site | null>(null)
const trashOpen = ref(false)

// The columns answer the four questions the list is opened for: which site, what
// serves it, is it reachable, and is the certificate in place. Everything else
// belongs to the site's own page.
const columns = [
  { title: '站点', dataIndex: 'name', slotName: 'name' },
  { title: '运行时', dataIndex: 'runtime', slotName: 'runtime' },
  { title: '根目录', dataIndex: 'root', slotName: 'root' },
  { title: 'TLS', dataIndex: 'tls', slotName: 'tls' },
  { title: 'nginx', dataIndex: 'nginx_state', slotName: 'nginx' },
  { title: '探针', dataIndex: 'probe', slotName: 'probe' },
  { title: '操作', dataIndex: 'id', slotName: 'actions' },
]

const search = ref('')
const filtered = computed(() => {
  const needle = search.value.trim().toLowerCase()
  if (!needle) return sites.value
  return sites.value.filter((s) =>
    [s.id, s.name, s.root, ...(s.domains ?? [])].some((v) => (v ?? '').toLowerCase().includes(needle)),
  )
})

const runtimeLabel: Record<string, string> = {
  static: '静态',
  php: 'PHP-FPM',
  proxy: '反向代理',
}

const nginxText: Record<string, string> = {
  managed: '已加载',
  unmanaged: '被其他配置占用',
  missing: '未加载',
}

const nginxBanner = computed(() => {
  if (nginx.value.ok) return ''
  const code = nginx.value.code ?? 'unknown'
  return `读不到 nginx（${code}）：${nginx.value.msg ?? ''}`
})

async function refresh() {
  try {
    const res = await listSites()
    sites.value = res.sites
    nginx.value = res.nginx
    confDir.value = res.conf_dir
    webRoot.value = res.web_root || '/www'
    if (selected.value) {
      const found = res.sites.find((site) => site.id === selected.value?.id)
      if (found) selected.value = found
    }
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
    if (selected.value?.id === site.id) {
      selected.value = { ...selected.value, probe: result }
    }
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
    :data="filtered"
    :loading="loading"
    :error="error"
    row-key="id"
  >
    <template #toolbar>
      <UiButton type="primary" @click="startCreate">新建站点</UiButton>
      <UiButton @click="trashOpen = true">回收站</UiButton>
      <UiInput v-model="search" placeholder="搜索域名、名称或根目录" allow-clear class="search" />
      <UiButton :loading="loading" @click="refresh">刷新</UiButton>
      <span v-if="nginxBanner" class="banner">{{ nginxBanner }}</span>
      <span v-else class="banner ok">nginx 就绪：{{ nginx.bin }} · 站点目录 {{ confDir }}</span>
    </template>

    <template #name="{ record }">
      <div class="site">
        <strong>{{ record.name || record.id }}</strong>
        <code class="domains">{{ record.domains.join(' ') }}</code>
      </div>
    </template>

    <template #runtime="{ record }">
      <UiTag size="small">{{ runtimeLabel[record.runtime] ?? record.runtime }}</UiTag>
      <span v-if="record.php_version" class="hint">PHP {{ record.php_version }}</span>
    </template>

    <template #root="{ record }">
      <code>{{ record.root }}</code>
    </template>

    <template #tls="{ record }">
      <UiTag v-if="record.tls" size="small" color="green">
        证书{{ record.force_https ? ' · 强制 HTTPS' : '' }}
      </UiTag>
      <UiTag v-else size="small" color="gray">无</UiTag>
    </template>

    <template #nginx="{ record }">
      <UiTag
        size="small"
        :color="record.nginx_state === 'managed' ? 'green' : record.nginx_state === 'unmanaged' ? 'orange' : 'gray'"
      >
        {{ nginxText[record.nginx_state ?? ''] ?? '未知' }}
      </UiTag>
      <span v-if="record.conflict" class="hint">{{ record.conflict }}</span>
    </template>

    <template #probe="{ record }">
      <UiTag v-if="record.probe" size="small" :color="record.probe.ok ? 'green' : 'red'">
        {{ record.probe.error ?? `HTTP ${record.probe.status}` }}
      </UiTag>
      <span v-else class="hint">未探测</span>
    </template>

    <template #actions="{ record }">
      <UiButton size="small" type="primary" @click="selected = record">详情</UiButton>
      <UiButton size="small" @click="startEdit(record)">编辑</UiButton>
      <UiButton size="small" :loading="busy === record.id" @click="probe(record)">探测</UiButton>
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

  <UiModal
    :visible="trashOpen"
    title="回收站"
    :width="900"
    :footer="false"
    @cancel="trashOpen = false"
  >
    <TrashList
      v-if="trashOpen"
      @restored="onTrashRestored"
      @purged="refresh"
    />
  </UiModal>
</template>

<style scoped>
.site {
  display: flex;
  flex-direction: column;
}

.domains {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.search {
  width: 220px;
}

.banner {
  margin-left: var(--sp-8);
  font-size: var(--fs-hint);
  color: rgb(var(--warning-6));
}

.banner.ok {
  color: var(--color-text-3);
}
</style>
