<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { ApiError, api, request, type ModuleInfo } from '../../api'
import type { AppView } from '../../api/appstore'
import type { DatabaseServerList } from '../../api/database'
import type { SecurityBaseline } from '../../api/security'
import type { SiteList } from '../../api/site'
import { session } from '../../state'
import { EmptyState, UiButton, UiCard, UiIcon, UiSkeleton } from '../../components/ui'

const props = withDefaults(defineProps<{ refreshKey?: number }>(), { refreshKey: 0 })

type AssetKey = 'site' | 'database' | 'appstore' | 'security'
type Tone = 'normal' | 'warning' | 'danger'

interface AssetCard {
  key: AssetKey
  module: string
  label: string
  icon: string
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

const definitions: Record<AssetKey, { module: string; label: string; icon: string }> = {
  site: { module: '网站', label: '站点', icon: 'globe' },
  database: { module: '数据库', label: '数据库', icon: 'database' },
  appstore: { module: '应用商店', label: '应用', icon: 'apps' },
  security: { module: '安全', label: '风险', icon: 'shield' },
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
      return { value: String(sites.length), hint: sites.length ? '已登记站点' : '还没有站点' }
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
      return { value: `${running} / ${apps.length}`, hint: '运行中 / 应用总数' }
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

  const requests = next
    .filter((card) => {
      const module = modules.find((entry) => entry.name === card.key)
      if (moduleError) card.hint = '模块列表读取失败，无法确认状态'
      else if (!module) card.hint = '模块未在 /api/modules 中注册'
      else if (!module.enabled) card.hint = '模块已在 panel.yaml 中禁用'
      else return true
      return false
    })
    .map((card) => ({ key: card.key, result: loadAsset(card.key) }))

  const results = await Promise.allSettled(requests.map((entry) => entry.result))
  if (current !== sequence) return
  results.forEach((result, index) => {
    const card = next.find((entry) => entry.key === requests[index].key)
    if (!card) return
    if (result.status === 'fulfilled') {
      card.value = result.value.value
      card.hint = result.value.hint
      card.tone = result.value.tone ?? 'normal'
    } else {
      card.value = '不可用'
      card.hint = failureHint(result.reason)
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
  <UiCard class="asset-strip-card" :bordered="false">
    <div class="assets-head">
      <div>
        <h2 class="assets-title">资产概览</h2>
        <span class="hint">站点、数据库、应用与安全风险的当前状态。</span>
      </div>
      <span class="hint">
        {{ loading ? '刷新中…' : refreshedAt ? `更新于 ${refreshedAt}` : '' }}
      </span>
    </div>

    <div v-if="error" class="asset-error">
      <span class="hint">{{ error }}</span>
      <UiButton size="small" @click="load">重试</UiButton>
    </div>

    <UiSkeleton v-if="loading && !cards.length" :animation="true" />
    <EmptyState
      v-else-if="!cards.length"
      :kind="error ? 'error' : 'empty'"
      :title="error ? '资产状态不可用' : '没有可展示的资产'"
      :reason="error || '模块列表为空或当前账号没有可读模块。'"
      :next="error ? '检查模块接口后重试。' : '检查 panel.yaml 的模块开关后刷新。'"
      cta="刷新资产"
      @action="load"
    />
    <div v-else class="asset-strip">
      <component
        :is="card.path ? RouterLink : 'div'"
        v-for="card in cards"
        :key="card.key"
        class="asset-item"
        :class="`is-${card.tone}`"
        :to="card.path || undefined"
        :aria-label="card.path ? `打开${card.module}` : undefined"
      >
        <span v-if="card.path" class="asset-open" aria-hidden="true">↗</span>
        <span class="asset-label">
          <UiIcon :name="card.icon" :size="14" />
          {{ card.label }}
        </span>
        <strong class="asset-value">{{ card.value }}</strong>
        <span class="asset-hint">{{ card.hint }}</span>
      </component>
    </div>
  </UiCard>
</template>

<style scoped>
.asset-strip-card {
  min-width: 0;
}

.assets-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--sp-8);
  margin-bottom: var(--sp-12);
}

.assets-title {
  display: inline;
  margin: 0 var(--sp-8) 0 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.asset-error {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin-bottom: var(--sp-8);
}

.asset-strip {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(190px, 100%), 1fr));
  overflow: hidden;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
}

.asset-item {
  position: relative;
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-12) var(--sp-16);
  border-right: 1px solid var(--color-border-2);
  color: inherit;
  text-decoration: none;
}

.asset-open {
  position: absolute;
  top: var(--sp-8);
  right: var(--sp-12);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.asset-item:last-child {
  border-right: 0;
}

a.asset-item:hover {
  background: var(--color-fill-1);
}

.asset-label {
  display: inline-flex;
  align-items: center;
  gap: var(--sp-4);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.asset-value {
  overflow: hidden;
  font-size: var(--fs-hero);
  font-weight: 600;
  line-height: 1.2;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.asset-hint {
  overflow: hidden;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.asset-item.is-warning .asset-value {
  color: rgb(var(--warning-6));
}

.asset-item.is-danger .asset-value {
  color: rgb(var(--danger-6));
}

@media (max-width: 720px) {
  .asset-strip {
    grid-template-columns: minmax(0, 1fr);
  }

  .asset-item {
    border-right: 0;
    border-bottom: 1px solid var(--color-border-2);
  }

  .asset-item:last-child {
    border-bottom: 0;
  }
}
</style>
