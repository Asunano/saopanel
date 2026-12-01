<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { ApiError, api, request, type ModuleInfo } from '../../api'
import type { AppView } from '../../api/appstore'
import type { DatabaseServerList } from '../../api/database'
import type { SecurityBaseline } from '../../api/security'
import type { SiteList } from '../../api/site'
import { session } from '../../state'
import { UiButton, UiCard, UiIcon, UiSkeleton, UiTag } from '../../components/ui'

// Asset summaries are deliberately outside the 10s host refresh. They are read
// once on mount and when the operator presses Refresh; every request fails on
// its own so one disabled module cannot make the dashboard look broken.

const props = withDefaults(defineProps<{ refreshKey?: number }>(), { refreshKey: 0 })

type AssetKey = 'site' | 'database' | 'appstore' | 'security'
type Tone = 'normal' | 'warning' | 'danger'

interface AssetDefinition {
  module: string
  label: string
  icon: string
}

interface AssetCard extends AssetDefinition {
  key: AssetKey
  value: string
  hint: string
  path: string
  tone: Tone
}

interface AssetResult {
  value: string
  hint: string
  tone?: Tone
}

interface AssetRequest {
  key: AssetKey
  result: Promise<AssetResult>
}

const definitions: Record<AssetKey, AssetDefinition> = {
  site: { module: '网站', label: '网站数', icon: 'globe' },
  database: { module: '数据库', label: '数据库服务器', icon: 'database' },
  appstore: { module: '应用商店', label: '应用状态', icon: 'apps' },
  security: { module: '安全', label: '安全发现', icon: 'shield' },
}

const cards = ref<AssetCard[]>([])
const loading = ref(true)
const error = ref('')
const refreshedAt = ref('')
let sequence = 0

function baseCard(key: AssetKey, module?: ModuleInfo): AssetCard {
  const def = definitions[key]
  return {
    key,
    ...def,
    module: module?.title || def.module,
    value: module ? (module.enabled ? '读取中' : '未启用') : '不可用',
    hint: module
      ? (module.enabled ? '正在读取…' : '模块已在 panel.yaml 中禁用')
      : '模块列表不可用',
    path: module?.enabled ? module.path : '',
    tone: 'normal',
  }
}

function failureHint(reason: unknown): string {
  if (reason instanceof ApiError) {
    if (reason.status === 404) return '接口不存在，模块可能未启用'
    if (reason.status === 503) return '模块暂不可用'
    if (reason.status === 403) return '当前账号无权读取'
  }
  return '读取失败，稍后重试'
}

function loadAsset(key: AssetKey): Promise<AssetResult> {
  if (key === 'site') {
    return request<SiteList>('/api/site/sites').then((res) => {
      const sites = res.sites ?? []
      return {
        value: String(sites.length),
        hint: sites.length ? '已登记站点' : '还没有站点',
      }
    })
  }
  if (key === 'database') {
    return request<DatabaseServerList>('/api/database/servers').then((res) => {
      const servers = res.servers ?? []
      const running = servers.filter((server) => server.state === 'running').length
      return {
        value: String(servers.length),
        hint: servers.length ? `运行中 ${running} 个` : '还没有数据库服务器',
      }
    })
  }
  if (key === 'appstore') {
    return request<{ apps: AppView[] }>('/api/appstore/apps').then((res) => {
      const apps = res.apps ?? []
      const running = apps.filter((app) => app.state === 'running').length
      return {
        value: `${running} / ${apps.length}`,
        hint: '运行中 / 应用总数',
      }
    })
  }
  return request<SecurityBaseline>('/api/security/baseline').then((res) => {
    const findings = res.findings ?? []
    const high = findings.filter((finding) => finding.severity === 'high').length
    const medium = findings.filter((finding) => finding.severity === 'medium').length
    return {
      value: `${high} / ${medium}`,
      hint: `高危 / 中危 · 共 ${findings.length} 项`,
      tone: high > 0 ? 'danger' : medium > 0 ? 'warning' : 'normal',
    }
  })
}

async function load() {
  const current = ++sequence
  loading.value = true
  error.value = ''

  let modules: ModuleInfo[] = []
  let moduleError = false
  try {
    modules = (await api.modules()).modules ?? []
  } catch {
    moduleError = true
    error.value = '模块列表不可用，资产状态无法确认。'
  }
  if (current !== sequence) return

  const keys: AssetKey[] = ['site', 'database', 'appstore', 'security']
  const next = keys
    .filter((key) => key !== 'security' || session.user?.role === 'admin')
    .map((key) => baseCard(key, modules.find((module) => module.name === key)))

  const requests: AssetRequest[] = []
  for (const card of next) {
    const module = modules.find((entry) => entry.name === card.key)
    if (moduleError) {
      card.hint = '模块列表读取失败，无法确认状态'
    } else if (!module) {
      card.hint = '模块未在 /api/modules 中注册'
    } else if (!module.enabled) {
      card.hint = '模块已在 panel.yaml 中禁用'
    } else {
      requests.push({ key: card.key, result: loadAsset(card.key) })
    }
  }

  const results = await Promise.allSettled(requests.map((entry) => entry.result))
  if (current !== sequence) return

  results.forEach((result, index) => {
    const key = requests[index].key
    const card = next.find((entry) => entry.key === key)
    if (!card) return
    if (result.status === 'fulfilled') {
      card.value = result.value.value
      card.hint = result.value.hint
      card.tone = result.value.tone ?? 'normal'
    } else {
      card.value = '不可用'
      card.hint = failureHint(result.reason)
      card.tone = 'normal'
    }
  })

  cards.value = next
  refreshedAt.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  loading.value = false
}

onMounted(load)
watch(() => props.refreshKey, load)
</script>

<template>
  <section class="assets">
    <div class="assets-head">
      <div>
        <h2 class="assets-title">资产概览</h2>
        <p class="hint">模块状态来自 /api/modules；仅在打开页面或手动刷新时读取。</p>
      </div>
      <span class="hint">
        {{ loading ? '刷新中…' : refreshedAt ? `更新于 ${refreshedAt}` : '' }}
      </span>
    </div>

    <div v-if="error" class="asset-error">
      <p class="hint">{{ error }}</p>
      <UiButton size="small" @click="load">重试</UiButton>
    </div>
    <UiSkeleton v-if="loading && !cards.length" :animation="true" />

    <div v-else class="stat-grid">
      <component
        :is="card.path ? RouterLink : 'div'"
        v-for="card in cards"
        :key="card.key"
        class="asset-card-link"
        :to="card.path || undefined"
        :aria-label="card.path ? `打开${card.module}` : undefined"
      >
        <UiCard class="asset-card" :bordered="false" :hoverable="!!card.path">
          <div class="asset-head">
            <UiTag size="small">{{ card.module }}</UiTag>
            <span v-if="card.path" class="open-link">打开</span>
          </div>
          <div class="stat-label">
            <UiIcon :name="card.icon" :size="16" />
            <span>{{ card.label }}</span>
          </div>
          <div class="stat-value" :class="card.tone">{{ card.value }}</div>
          <div class="hint">{{ card.hint }}</div>
        </UiCard>
      </component>
    </div>
  </section>
</template>

<style scoped>
.assets {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
  margin-top: var(--sp-24);
}

.assets-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  justify-content: space-between;
  gap: var(--sp-8);
}

.asset-error {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.asset-error .hint {
  margin: 0;
}

.assets-title {
  margin: 0 0 var(--sp-4);
  font-size: var(--fs-section);
  font-weight: 600;
}

.asset-card-link {
  display: block;
  min-width: 0;
  color: inherit;
  text-decoration: none;
}

.asset-card {
  height: 100%;
}

.asset-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
  margin-bottom: var(--sp-8);
}

.open-link {
  color: rgb(var(--primary-6));
  font-size: var(--fs-hint);
  white-space: nowrap;
}

.asset-card-link:hover .open-link {
  text-decoration: underline;
}

.stat-value.warning {
  color: rgb(var(--warning-6));
}

.stat-value.danger {
  color: rgb(var(--danger-6));
}
</style>
