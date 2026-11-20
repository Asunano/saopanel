<script setup lang="ts">
// 网站: one row per site, a form for creating or editing one, and what nginx
// actually says about it.
//
// The page exists to make one distinction visible: "saved in the panel" is not
// "served by nginx". The nginx column reads the dump, so an unmanaged or
// missing site says so instead of looking fine until someone visits it.

import { computed, onMounted, ref } from 'vue'
import { ListPage, UiButton, UiInput, UiModal, UiTag, UiTextarea, toast } from '../../components/ui'
import {
  SiteError,
  deleteSite,
  listSites,
  previewSite,
  probeSite,
  saveSite,
  type NginxState,
  type Site,
} from '../../api/site'

const sites = ref<Site[]>([])
const nginx = ref<NginxState>({ ok: false })
const confDir = ref('')
const webRoot = ref('/www')
const error = ref('')
const loading = ref(true)
const busy = ref('')

const editing = ref(false)
const form = ref<Partial<Site>>({ runtime: 'static', listen: 80 })
const domainsText = ref('')
const formError = ref('')
const preview = ref('')

const columns = [
  { title: '站点', dataIndex: 'name', slotName: 'name' },
  { title: '根目录', dataIndex: 'root', slotName: 'root' },
  { title: '端口', dataIndex: 'listen', slotName: 'listen' },
  { title: 'nginx', dataIndex: 'nginx_state', slotName: 'nginx' },
  { title: '探针', dataIndex: 'probe', slotName: 'probe' },
  { title: '操作', dataIndex: 'id', slotName: 'actions' },
]

const isEdit = computed(() => !!form.value.created_at)

const nginxText: Record<string, string> = {
  managed: '已加载',
  unmanaged: '被其他配置占用',
  missing: '未加载',
}

// A banner, not a table cell: when there is no nginx the whole column is
// meaningless, and the operator needs to know why before reading it.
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
    error.value = ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : '读取失败'
  } finally {
    loading.value = false
  }
}

function startCreate() {
  form.value = { runtime: 'static', listen: 80 }
  domainsText.value = ''
  formError.value = ''
  preview.value = ''
  editing.value = true
}

function startEdit(site: Site) {
  form.value = { ...site }
  domainsText.value = site.domains.join('\n')
  formError.value = ''
  preview.value = ''
  editing.value = true
}

// payload turns the textarea into the array the API wants: one domain per line,
// commas tolerated because people paste "a.com, www.a.com".
function payload(): Partial<Site> {
  const domains = domainsText.value
    .split(/[\s,]+/)
    .map((d) => d.trim())
    .filter(Boolean)
  return { ...form.value, domains }
}

async function submit(): Promise<boolean> {
  formError.value = ''
  try {
    const res = await saveSite(payload())
    for (const w of res.warnings ?? []) toast.warning(w)
    toast.success('已保存')
    editing.value = false
    await refresh()
    return true
  } catch (e) {
    // Keep the modal open: a code like nginx_test_failed carries the reason,
    // and closing the form on failure throws it away.
    formError.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
    return false
  }
}

async function showPreview() {
  formError.value = ''
  try {
    preview.value = await previewSite(payload())
  } catch (e) {
    formError.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  }
}

async function probe(site: Site) {
  busy.value = site.id
  try {
    const p = await probeSite(site.id)
    site.probe = p
    if (p.ok) toast.success(`${site.id}: HTTP ${p.status}（${p.took_ms}ms）`)
    else toast.warning(`${site.id}: ${p.error ?? `HTTP ${p.status}`}`)
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

async function remove(site: Site) {
  busy.value = site.id
  try {
    await deleteSite(site.id)
    await refresh()
    toast.success('已删除配置与记录；网站目录保留')
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

onMounted(refresh)
</script>

<template>
  <ListPage
    title="网站"
    description="站点模型渲染为 site-conf 里的一个文件；校验与 reload 由节点 agent 执行，失败自动回滚。"
    :columns="columns"
    :data="sites"
    :loading="loading"
    :error="error"
    row-key="id"
  >
    <template #toolbar>
      <UiButton type="primary" @click="startCreate">新建站点</UiButton>
      <span v-if="nginxBanner" class="banner">{{ nginxBanner }}</span>
      <span v-else class="banner ok">nginx 就绪：{{ nginx.bin }} · 站点目录 {{ confDir }}</span>
    </template>

    <template #name="{ record }">
      <div class="site">
        <strong>{{ record.name || record.id }}</strong>
        <code class="domains">{{ record.domains.join(' ') }}</code>
      </div>
    </template>

    <template #root="{ record }">
      <code>{{ record.root }}</code>
    </template>

    <template #listen="{ record }">
      <span>{{ record.listen }}</span>
    </template>

    <template #nginx="{ record }">
      <UiTag size="small" :color="record.nginx_state === 'managed' ? 'green' : record.nginx_state === 'unmanaged' ? 'orange' : 'gray'">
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
      <UiButton size="small" :loading="busy === record.id" @click="probe(record)">探测</UiButton>
      <UiButton size="small" @click="startEdit(record)">编辑</UiButton>
      <UiButton size="small" status="danger" :loading="busy === record.id" @click="remove(record)">删除</UiButton>
    </template>
  </ListPage>

  <UiModal v-model:visible="editing" title="站点" :width="600" @before-ok="submit">
    <div class="form">
      <label>
        标识
        <UiInput v-model="form.id" :disabled="isEdit" placeholder="blog" />
        <span class="hint">1-32 位小写字母、数字或连字符；它就是配置文件名</span>
      </label>
      <label>名称<UiInput v-model="form.name" placeholder="博客" /></label>
      <label>
        域名
        <UiTextarea v-model="domainsText" :auto-size="{ minRows: 2, maxRows: 6 }" placeholder="example.com&#10;www.example.com" />
        <span class="hint">每行一个，最多 16 个；第一个是探针使用的 Host</span>
      </label>
      <label>
        根目录
        <UiInput v-model="form.root" :placeholder="`留空则为 ${webRoot}/${form.id || 'blog'}`" />
        <span class="hint">只能建在 web root 之下；目录已存在时不会改动里面的文件</span>
      </label>
      <div class="row">
        <UiButton size="small" @click="showPreview">预览配置</UiButton>
        <span class="hint">S1 只渲染静态站点、只监听 80</span>
      </div>
      <pre v-if="preview" class="preview">{{ preview }}</pre>
      <p v-if="formError" class="error">{{ formError }}</p>
    </div>
  </UiModal>
</template>

<style scoped>
.site {
  display: flex;
  flex-direction: column;
}
.domains {
  color: var(--color-text-3);
  font-size: 12px;
}
.hint {
  color: var(--color-text-3);
  font-size: 12px;
}
.banner {
  margin: 0 0 4px;
  font-size: 12px;
  color: rgb(var(--warning-6));
}
.banner.ok {
  color: var(--color-text-3);
}
.form {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.form .row {
  display: flex;
  flex-direction: row;
  align-items: center;
  gap: 8px;
}
.form label,
.form .field {
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: 12px;
}
.preview {
  max-height: 240px;
  overflow: auto;
  padding: 8px;
  border-radius: 6px;
  background: var(--color-fill-2);
  font-size: 12px;
  white-space: pre-wrap;
}
.error {
  color: rgb(var(--danger-6));
}
</style>
