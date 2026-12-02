<script setup lang="ts">
// The retained read-only registry. It is deliberately its own view, because a
// source has no server management credentials and a different set of actions.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  EmptyState,
  RowActions,
  StatusTag,
  TableFooter,
  Toolbar,
  UiAlert,
  UiButton,
  UiInput,
  UiPopconfirm,
  UiTable,
  reportError,
  toast,
  type RowActionItem,
} from '../../../components/ui'
import {
  listDatabases,
  unregisterDatabase,
  type DatabaseSource,
} from '../../../api/database'
import RegisterDialog from './RegisterDialog.vue'
import TrashDialog from './TrashDialog.vue'

const emit = defineEmits<{
  (e: 'open', source: DatabaseSource): void
  (e: 'count', count: number): void
}>()

const sources = ref<DatabaseSource[]>([])
const sqliteEnabled = ref(false)
const allowDirs = ref<string[]>([])
const loading = ref(true)
const error = ref('')
const registerOpen = ref(false)
const trashOpen = ref(false)
const search = ref('')
const engineFilter = ref('all')
const page = ref(1)
const pageSize = ref(20)
const selectedKeys = ref<(string | number)[]>([])

const engineLabel: Record<string, string> = {
  mysql: 'MySQL',
  postgres: 'PostgreSQL',
  sqlite: 'SQLite',
}

const engineChips = computed(() => {
  const count = (engine: string) =>
    engine === 'all' ? sources.value.length : sources.value.filter((s) => s.engine === engine).length
  return [
    { key: 'all', label: '全部', count: count('all') },
    { key: 'mysql', label: 'MySQL / MariaDB', count: count('mysql') },
    { key: 'postgres', label: 'PostgreSQL', count: count('postgres') },
    { key: 'sqlite', label: 'SQLite', count: count('sqlite') },
  ]
})

const filtered = computed(() => {
  const needle = search.value.trim().toLowerCase()
  return sources.value.filter((source) => {
    if (engineFilter.value !== 'all' && source.engine !== engineFilter.value) return false
    if (!needle) return true
    return [source.id, source.display_name, source.engine].some((value) =>
      (value ?? '').toLowerCase().includes(needle),
    )
  })
})

const paged = computed(() =>
  filtered.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value),
)

const desktopColumns = [
  { title: '数据库', dataIndex: 'display_name', slotName: 'name', width: 240 },
  { title: '引擎', dataIndex: 'engine', slotName: 'engine', width: 120 },
  { title: '查询', dataIndex: 'query_enabled', slotName: 'query', width: 100 },
  { title: '权限', dataIndex: 'read_only', slotName: 'readonly', width: 100 },
  { title: '最近状态', dataIndex: 'last_error_code', slotName: 'probe', width: 180 },
  { title: '操作', dataIndex: 'id', slotName: 'actions', width: 108, fixed: 'right' as const },
]
const mobileColumns = [
  { title: '数据库', dataIndex: 'display_name', slotName: 'name', width: 210 },
  { title: '操作', dataIndex: 'id', slotName: 'actions', width: 100, fixed: 'right' as const },
]

const compact = ref(false)
let media: MediaQueryList | null = null
const columns = computed(() => (compact.value ? mobileColumns : desktopColumns))
const scrollX = computed(() => (compact.value ? 310 : 980))

watch([search, engineFilter], () => {
  selectedKeys.value = []
  page.value = 1
})

watch(
  sources,
  () => emit('count', sources.value.length),
  { immediate: true },
)

function clearFilters() {
  search.value = ''
  engineFilter.value = 'all'
  page.value = 1
}

function sourceActions(): RowActionItem[] {
  return [
    { key: 'manage', label: '管理' },
    { key: 'trash', label: '移入回收站', danger: true, dividerBefore: true },
  ]
}

function onSourceAction(key: string, source: DatabaseSource) {
  if (key === 'manage') emit('open', source)
  else if (key === 'trash') void unregister(source.id)
}

async function refresh() {
  loading.value = true
  try {
    const res = await listDatabases()
    sources.value = res.sources
    selectedKeys.value = selectedKeys.value.filter((key) =>
      res.sources.some((source) => source.id === key),
    )
    sqliteEnabled.value = res.sqlite_enabled
    allowDirs.value = res.allow_dirs ?? []
    error.value = ''
    if ((page.value - 1) * pageSize.value >= filtered.value.length) page.value = 1
  } catch (e) {
    error.value = '读取数据库列表失败，稍后重试'
    reportError(e)
  } finally {
    loading.value = false
  }
}

async function unregister(id: string) {
  try {
    await unregisterDatabase(id)
    toast.success(`已移入回收站 ${id}，30 天内可恢复`)
    await refresh()
  } catch (e) {
    reportError(e)
  }
}

async function batchUnregister() {
  const keys = selectedKeys.value
  if (!keys.length) return
  let done = 0
  for (const key of keys) {
    try {
      await unregisterDatabase(String(key))
      done += 1
    } catch (e) {
      reportError(e, `移入回收站失败 ${key}`)
    }
  }
  if (done) toast.success(`已移入回收站 ${done} 个数据库，30 天内可恢复`)
  selectedKeys.value = []
  await refresh()
}

function apply(source: DatabaseSource) {
  const index = sources.value.findIndex((item) => item.id === source.id)
  if (index >= 0) sources.value[index] = source
}

function onCreated(source: DatabaseSource) {
  void refresh()
  emit('open', source)
}

const syncNarrow = (event: MediaQueryListEvent) => (compact.value = event.matches)
onMounted(() => {
  void refresh()
  media = window.matchMedia('(max-width: 720px)')
  compact.value = media.matches
  media.addEventListener('change', syncNarrow)
})
onBeforeUnmount(() => media?.removeEventListener('change', syncNarrow))

defineExpose({ reload: refresh, apply })
</script>

<template>
  <section class="registry-surface">
    <div class="engine-chips" role="group" aria-label="按引擎筛选">
      <UiButton
        v-for="chip in engineChips"
        :key="chip.key"
        size="small"
        :type="engineFilter === chip.key ? 'primary' : 'secondary'"
        @click="engineFilter = chip.key"
      >
        {{ chip.label }} ({{ chip.count }})
      </UiButton>
    </div>

    <Toolbar aria-label="外部只读源工具栏">
      <template #start>
        <UiButton type="primary" @click="registerOpen = true">注册只读数据库</UiButton>
        <UiButton @click="trashOpen = true">回收站</UiButton>
      </template>
      <template #context>
        <template v-if="selectedKeys.length">
          <span class="hint">已选 {{ selectedKeys.length }} 个来源</span>
          <UiPopconfirm
            content="批量移入回收站只影响面板记录，30 天内可恢复；目标数据库不受影响。"
            @ok="batchUnregister"
          >
            <UiButton status="danger">移入回收站</UiButton>
          </UiPopconfirm>
        </template>
      </template>
      <template #end>
        <UiInput v-model="search" placeholder="搜索名称或 ID" allow-clear class="search" />
        <UiButton :loading="loading" @click="refresh">刷新</UiButton>
      </template>
    </Toolbar>

    <UiAlert v-if="!sqliteEnabled" type="info">
      SQLite 注册未启用；MySQL / PostgreSQL 不受影响。
    </UiAlert>
    <UiAlert v-else-if="allowDirs.length" type="info">
      SQLite 允许目录：{{ allowDirs.join('、') }}
    </UiAlert>
    <UiAlert v-if="error" type="error" title="读取只读源失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="refresh">重试</UiButton>
      </template>
    </UiAlert>

    <div class="table-scroll">
      <UiTable
        :columns="columns"
        :data="paged"
        :loading="loading"
        :pagination="false"
        :bordered="false"
        :scroll="{ x: '100%', minWidth: scrollX }"
        row-key="id"
        stripe
        :row-selection="{ type: 'checkbox', showCheckedAll: true, selectedKeys }"
        @update:selected-keys="(keys: (string | number)[]) => (selectedKeys = keys)"
      >
        <template #name="{ record }">
          <div class="name">
            <strong>{{ record.display_name || record.id }}</strong>
            <span class="hint mono">{{ record.id }}</span>
            <StatusTag
              v-if="compact"
              tone="info"
              :text="engineLabel[record.engine] ?? record.engine"
            />
          </div>
        </template>
        <template #engine="{ record }">
          <StatusTag tone="info" :text="engineLabel[record.engine] ?? record.engine" />
        </template>
        <template #query="{ record }">
          <StatusTag
            :tone="record.query_enabled ? 'success' : 'neutral'"
            :text="record.query_enabled ? '已开启' : '已关闭'"
          />
        </template>
        <template #readonly="{ record }">
          <StatusTag
            :tone="record.read_only ? 'success' : 'warning'"
            :text="record.read_only ? '只读' : '可写'"
          />
        </template>
        <template #probe="{ record }">
          <StatusTag v-if="record.last_error_code" tone="danger" :text="record.last_error_code" />
          <span v-else class="hint">{{ record.last_ok_at || '尚未探测' }}</span>
        </template>
        <template #actions="{ record }">
          <RowActions
            :actions="sourceActions()"
            :max-visible="1"
            @action="onSourceAction($event, record)"
          />
        </template>
        <template #empty>
          <EmptyState
            :kind="sources.length ? 'filtered' : 'empty'"
            :title="sources.length ? '没有匹配的只读源' : '还没有外部只读源'"
            :reason="sources.length ? '当前引擎筛选或搜索下没有只读源。' : '面板安装的服务器在上方管理；外部库没有管理凭据时才在这里登记。'"
            :next="sources.length ? '调整筛选条件或清除搜索后再试。' : '注册只读账号后，可以查看 Schema、预览数据并做只读查询。'"
            :cta="sources.length ? '清除筛选' : '注册只读数据库'"
            @action="sources.length ? clearFilters() : (registerOpen = true)"
          />
        </template>
      </UiTable>
    </div>

    <TableFooter
      :total="filtered.length"
      :shown="paged.length"
      :page="page"
      :page-size="pageSize"
      :selection-count="selectedKeys.length"
      @page-change="(next) => (page = next)"
      @page-size-change="(size) => ((pageSize = size), (page = 1))"
    />
  </section>

  <RegisterDialog
    v-model:visible="registerOpen"
    :sqlite-enabled="sqliteEnabled"
    :allow-dirs="allowDirs"
    @created="onCreated"
  />

  <TrashDialog v-if="trashOpen" v-model:visible="trashOpen" @changed="refresh" />
</template>

<style scoped>
.registry-surface {
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  padding: var(--sp-16);
  overflow: hidden;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
}

.engine-chips {
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  gap: var(--sp-4);
  margin-bottom: var(--sp-12);
}

.search {
  width: var(--size-220);
}

.name {
  display: flex;
  min-width: 0;
  align-items: flex-start;
  flex-direction: column;
  gap: var(--sp-4);
}

.table-scroll {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
  overscroll-behavior-x: contain;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}

@media (max-width: 720px) {
  .registry-surface {
    padding: var(--sp-12);
  }

  .search {
    flex: 1 1 100%;
    width: 100%;
  }
}
</style>
