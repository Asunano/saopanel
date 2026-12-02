<script setup lang="ts">
// The list shell. Runtime categories sit above the toolbar so the operator
// picks a scope before scrolling; the action row stays a three-part toolbar
// (create, bulk context, search/refresh) at every width.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  EmptyState,
  ListPage,
  RowActions,
  StatusTag,
  Toolbar,
  UiButton,
  UiInput,
  UiPopconfirm,
  type RowActionItem,
} from '../../../components/ui'
import type { Site, SiteExtra } from '../../../api/site'
import { nginxStateLabel, runtimeLabel, siteBackupCell, siteCertCell } from '../format'
import SiteRuntimeTabs from './SiteRuntimeTabs.vue'

const props = withDefaults(
  defineProps<{
    sites: Site[]
    rows: Site[]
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
  (e: 'detail', site: Site): void
  (e: 'edit', site: Site): void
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
  { title: '探针', dataIndex: 'probe', slotName: 'probe', width: 130 },
  { title: '操作', dataIndex: 'id', slotName: 'actions', width: 150, fixed: 'right' as const },
]

// On a phone the row keeps the two answers an operator acts on: what the
// site is and whether nginx has it. Everything else remains in 详情.
const mobileColumns = [
  { title: '站点', dataIndex: 'name', slotName: 'name', width: 130 },
  { title: '状态', dataIndex: 'runtime', slotName: 'state', width: 80 },
  { title: '操作', dataIndex: 'id', slotName: 'actions', width: 96, fixed: 'right' as const },
]

const compact = ref(false)
let media: MediaQueryList | null = null

const columns = computed(() => (compact.value ? mobileColumns : desktopColumns))
const scrollX = computed(() => (compact.value ? 306 : 1050))

const runtimeItems = computed(() => [
  { key: 'all', title: '全部', count: props.runtimeCounts.all ?? props.sites.length },
  { key: 'static', title: '静态', count: props.runtimeCounts.static ?? 0 },
  { key: 'php', title: 'PHP', count: props.runtimeCounts.php ?? 0 },
  { key: 'proxy', title: '反向代理', count: props.runtimeCounts.proxy ?? 0 },
])

const selectedSummary = computed(() => {
  const keys = props.selectedKeys.map(String)
  if (keys.length <= 3) return keys.join('、')
  return `${keys.slice(0, 3).join('、')} 等 ${keys.length} 个`
})

function rowActions(site: Site): RowActionItem[] {
  return [
    { key: 'detail', label: '详情' },
    { key: 'edit', label: '编辑' },
    {
      key: 'probe',
      label: props.busy === site.id ? '探测中…' : '探测',
      disabled: !!props.busy,
    },
  ]
}

function onRowAction(key: string, site: Site) {
  if (key === 'detail') emit('detail', site)
  else if (key === 'edit') emit('edit', site)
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
    description="管理站点、证书与备份；保存时校验配置并 reload nginx，失败自动回滚。"
    :columns="columns"
    :data="rows"
    :loading="loading"
    :error="error"
    :total="total"
    :page="page"
    :page-size="pageSize"
    row-key="id"
    :selectable="!compact"
    description-collapsible
    :scroll-x="scrollX"
    :selected-keys="selectedKeys"
    @update:selected-keys="emit('update:selectedKeys', $event)"
    @page-change="emit('page-change', $event)"
    @page-size-change="emit('page-size-change', $event)"
  >
    <template #before>
      <slot name="before" />
    </template>

    <template #toolbar>
      <div class="site-toolbar">
        <SiteRuntimeTabs
          :items="runtimeItems"
          :model-value="runtime"
          @update:model-value="emit('update:runtime', $event)"
        />
        <Toolbar aria-label="站点工具栏">
          <template #start>
            <UiButton type="primary" @click="emit('create')">新建站点</UiButton>
            <UiButton @click="emit('trash')">回收站</UiButton>
          </template>
          <template #context>
            <template v-if="selectedKeys.length">
              <span class="hint">已选 {{ selectedKeys.length }} 个站点</span>
              <UiPopconfirm
                :content="`逐个探测 ${selectedSummary}：每个站点问一次 nginx 的回环响应，失败的单独报出来，不中断后面的站点。`"
                @ok="emit('batch-probe')"
              >
                <UiButton>批量探测</UiButton>
              </UiPopconfirm>
              <UiPopconfirm
                :content="`把 ${selectedSummary} 的配置和数据库绑定移入回收站，30 天内可恢复；数据库、服务器和网站目录保留，不会被删除。`"
                @ok="emit('batch-archive')"
              >
                <UiButton status="danger">移入回收站</UiButton>
              </UiPopconfirm>
            </template>
          </template>
          <template #end>
            <UiInput
              :model-value="search"
              placeholder="搜索域名、名称或根目录"
              allow-clear
              class="search"
              @update:model-value="emit('update:search', $event)"
            />
            <UiButton :loading="loading" @click="emit('refresh')">刷新</UiButton>
          </template>
        </Toolbar>
      </div>
    </template>

    <template #name="{ record }">
      <div class="site">
        <strong>{{ record.name || record.id }}</strong>
        <code class="domains">{{ record.domains.join(' ') }}</code>
      </div>
    </template>

    <template #state="{ record }">
      <div v-if="compact" class="tags">
        <StatusTag
          :tone="record.nginx_state === 'managed' ? 'success' : record.nginx_state === 'unmanaged' ? 'warning' : 'neutral'"
          :text="nginxStateLabel(record.nginx_state)"
        />
      </div>
      <div v-else class="tags">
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
        :reason="sites.length ? '当前搜索或运行环境筛选下没有站点。' : '创建第一个站点后，这里会显示配置、证书与探针状态。'"
        :next="sites.length ? '调整筛选条件或清除搜索后再试。' : '域名、根目录和模板都可以在创建向导里确认。'"
        :cta="sites.length ? '清除筛选' : '新建站点'"
        @action="sites.length ? emit('clear-filters') : emit('create')"
      />
    </template>
  </ListPage>
</template>

<style scoped>
.site-toolbar {
  display: flex;
  width: 100%;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.site {
  display: flex;
  min-width: 0;
  flex-direction: column;
}

.domains,
.path {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.path {
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  vertical-align: bottom;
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
  width: 220px;
}

@media (max-width: 720px) {
  .search {
    flex: 1 1 100%;
    width: 100%;
  }

}
</style>
