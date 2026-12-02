<script setup lang="ts">
// The list shell stays deliberately flat: page header, one runtime-category
// strip, one toolbar and one table. Runtime counts answer "what is on this
// host" before the operator scans rows; everything else lives in a row action.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  EmptyState,
  ListPage,
  RowActions,
  StatusTag,
  UiButton,
  UiInput,
  UiPageTabs,
  UiPopconfirm,
  UiTag,
  type RowActionItem,
} from '../../../components/ui'
import type { NginxState, Site, SiteExtra } from '../../../api/site'
import SiteName from './SiteName.vue'
import {
  nginxStateLabel,
  nginxStateShortLabel,
  runtimeLabel,
  siteBackupCell,
  siteCertCell,
} from '../format'

type SiteRow = Site & { category?: string }

const props = withDefaults(
  defineProps<{
    sites: Site[]
    rows: SiteRow[]
    extras?: Record<string, SiteExtra>
    loading: boolean
    error: string
    total: number
    page: number
    pageSize: number
    selectedKeys: (string | number)[]
    runtime: string
    search: string
    runtimeCounts: Record<string, number>
    nginx: NginxState
    busy: string
  }>(),
  {
    extras: () => ({}),
    selectedKeys: () => [],
  },
)

const emit = defineEmits<{
  (e: 'update:runtime', key: string): void
  (e: 'update:search', value: string): void
  (e: 'update:selectedKeys', keys: (string | number)[]): void
  (e: 'page-change', page: number): void
  (e: 'page-size-change', size: number): void
  (e: 'refresh'): void
  (e: 'create'): void
  (e: 'trash'): void
  (e: 'settings', site: Site): void
  (e: 'probe', site: Site): void
  (e: 'clear-filters'): void
  (e: 'batch-probe'): void
  (e: 'batch-archive'): void
}>()

const desktopColumns = [
  { title: '站点', dataIndex: 'name', slotName: 'name', width: 230 },
  { title: '状态', dataIndex: 'runtime', slotName: 'state', width: 160 },
  { title: '根目录', dataIndex: 'root', slotName: 'root', width: 200 },
  { title: '证书', dataIndex: 'cert_not_after', slotName: 'cert', width: 96 },
  { title: '备份', dataIndex: 'backup_count', slotName: 'backup', width: 80 },
  { title: '操作', dataIndex: 'id', slotName: 'actions', width: 150, fixed: 'right' as const },
]

// On a phone the row keeps the two answers an operator acts on: what the
// site is and whether nginx has it. The state tag moves into the name cell
// instead of taking a 90px column of its own — at 390px a third column
// squeezes the domain until it has to wrap inside a label.
const mobileColumns = [
  { title: '站点', dataIndex: 'name', slotName: 'name', width: 200 },
  { title: '操作', dataIndex: 'id', slotName: 'actions', width: 96 },
]

const compact = ref(false)
let media: MediaQueryList | null = null

const columns = computed(() => (compact.value ? mobileColumns : desktopColumns))
const scrollX = computed(() =>
  columns.value.reduce((total, column) => total + column.width, 0),
)

const nginxStatus = computed(() => {
  if (props.loading) {
    return { text: 'nginx 检测中', tone: 'neutral' as const, title: '正在读取 nginx 状态' }
  }
  if (props.nginx.ok) {
    return {
      text: 'nginx 就绪',
      tone: 'success' as const,
      title: props.nginx.bin ? `${props.nginx.bin} 已加载站点配置` : 'nginx 已加载站点配置',
    }
  }
  if (props.error && !props.nginx.code && !props.nginx.msg) {
    return {
      text: 'nginx 状态未知',
      tone: 'neutral' as const,
      title: '站点列表读取失败，暂时无法确认 nginx 状态',
    }
  }
  const detail = [props.nginx.code, props.nginx.msg].filter(Boolean).join(' · ')
  return {
    text: 'nginx 异常',
    tone: 'danger' as const,
    title: detail || '无法读取 nginx 状态',
  }
})

const runtimeItems = computed(() => [
  { key: 'all', title: '全部', badge: props.runtimeCounts.all ?? props.sites.length },
  { key: 'static', title: '静态', badge: props.runtimeCounts.static ?? 0 },
  { key: 'php', title: 'PHP', badge: props.runtimeCounts.php ?? 0 },
  { key: 'proxy', title: '反向代理', badge: props.runtimeCounts.proxy ?? 0 },
])

const selectedSummary = computed(() => {
  const keys = props.selectedKeys.map(String)
  if (keys.length <= 3) return keys.join('、')
  return `${keys.slice(0, 3).join('、')} 等 ${keys.length} 个`
})

// Arco's table cell breaks words anywhere (word-break: break-all); SiteName
// keeps the dots as the only break opportunities on a narrow row.
function rowActions(site: Site): RowActionItem[] {
  return [
    { key: 'settings', label: '设置' },
    {
      key: 'probe',
      label: props.busy === site.id ? '探测中…' : '探测',
      disabled: !!props.busy,
    },
  ]
}

function onRowAction(key: string, site: Site) {
  if (key === 'settings') emit('settings', site)
  else if (key === 'probe') emit('probe', site)
}

function syncNarrow(event?: MediaQueryListEvent) {
  compact.value = event ? event.matches : Boolean(media?.matches)
}

onMounted(() => {
  media = window.matchMedia('(max-width: 720px)')
  syncNarrow()
  media.addEventListener('change', syncNarrow)
})

onBeforeUnmount(() => media?.removeEventListener('change', syncNarrow))
</script>

<template>
  <ListPage
    title="网站"
    description="管理站点、证书与备份"
    :columns="columns"
    :data="rows"
    :loading="loading"
    :error="error"
    :total="total"
    :page="page"
    :page-size="pageSize"
    row-key="id"
    :selectable="!compact"
    :scroll-x="scrollX"
    :selected-keys="selectedKeys"
    @update:selected-keys="emit('update:selectedKeys', $event)"
    @page-change="emit('page-change', $event)"
    @page-size-change="emit('page-size-change', $event)"
  >
    <template #extra>
      <span class="nginx-status" :title="nginxStatus.title">
        <StatusTag :tone="nginxStatus.tone" :text="nginxStatus.text" dot />
      </span>
    </template>

    <template #before>
      <div class="site-runtime">
        <UiPageTabs
          :items="runtimeItems"
          :active-key="runtime"
          :panels="false"
          aria-label="站点运行时分类"
          @update:active-key="emit('update:runtime', $event)"
        />
      </div>
    </template>

    <template #toolbar-start>
      <UiButton type="primary" @click="emit('create')">新建站点</UiButton>
      <UiButton @click="emit('trash')">回收站</UiButton>
    </template>

    <template #toolbar-context>
      <template v-if="selectedKeys.length">
        <span class="hint">已选 {{ selectedKeys.length }} 个站点</span>
        <UiPopconfirm
          :content="`逐个探测 ${selectedSummary}，结果会写回对应站点。`"
          @ok="emit('batch-probe')"
        >
          <UiButton>批量探测</UiButton>
        </UiPopconfirm>
        <UiPopconfirm
          :content="`把 ${selectedSummary} 的配置和数据库绑定移入回收站，30 天内可恢复；网站目录和数据库保留。`"
          @ok="emit('batch-archive')"
        >
          <UiButton status="danger">移入回收站</UiButton>
        </UiPopconfirm>
      </template>
    </template>

    <template #toolbar-end>
      <UiInput
        :model-value="search"
        placeholder="搜索域名、名称或根目录"
        allow-clear
        class="search"
        @update:model-value="emit('update:search', $event)"
      />
      <UiButton :loading="loading" @click="emit('refresh')">刷新</UiButton>
    </template>

    <template #name="{ record }">
      <div class="site">
        <div class="site-title">
          <SiteName :name="record.name || record.id" />
          <UiTag v-if="record.category" size="small" color="gray">{{ record.category }}</UiTag>
          <StatusTag
            v-if="compact"
            :tone="record.nginx_state === 'managed' ? 'success' : record.nginx_state === 'unmanaged' ? 'warning' : 'neutral'"
            :text="nginxStateShortLabel(record.nginx_state)"
          />
        </div>
        <code
          v-if="record.domains.length && !compact"
          class="domains"
          :title="record.domains.join(' ')"
        >
          {{ record.domains.join(' ') }}
        </code>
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
      <code v-if="record.root" class="path" :title="record.root">{{ record.root }}</code>
      <span v-else class="path is-empty" title="反向代理站点没有根目录">—</span>
    </template>

    <template #backup="{ record }">
      <StatusTag :tone="siteBackupCell(extras[record.id]).tone" :text="siteBackupCell(extras[record.id]).text" />
    </template>

    <template #cert="{ record }">
      <StatusTag :tone="siteCertCell(extras[record.id]).tone" :text="siteCertCell(extras[record.id]).text" />
    </template>

    <template #actions="{ record }">
      <RowActions
        :actions="rowActions(record)"
        :max-visible="compact ? 1 : 2"
        @action="onRowAction($event, record)"
      />
    </template>

    <template #empty>
      <EmptyState
        :kind="sites.length ? 'filtered' : 'empty'"
        :title="sites.length ? '没有匹配的站点' : '还没有站点'"
        :reason="sites.length ? '当前搜索或运行环境筛选下没有站点。' : '创建第一个站点后，这里会显示配置、证书与备份状态。'"
        :next="sites.length ? '调整筛选条件或清除搜索后再试。' : '域名、根目录和模板都可以在创建向导里确认。'"
        :cta="sites.length ? '清除筛选' : '新建站点'"
        @action="sites.length ? emit('clear-filters') : emit('create')"
      />
    </template>
  </ListPage>
</template>

<style scoped>
.nginx-status,
.site-runtime {
  min-width: 0;
}

.site {
  display: flex;
  min-width: 0;
  flex-direction: column;
}

.site-title {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4);
}

.domains,
.path {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.domains {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.path {
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  vertical-align: bottom;
}

.path.is-empty {
  font-family: inherit;
  color: var(--color-text-3);
}

.tags {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4);
}

.runtime {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.search {
  width: var(--size-220);
}

@media (max-width: 720px) {
  .search {
    flex: 1 1 var(--size-160);
    width: auto;
  }
}
</style>
