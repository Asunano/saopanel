<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  listNetworksPage,
  type DockerNetwork,
} from '../../../api/docker'
import {
  EmptyState,
  TableFooter,
  Toolbar,
  UiAlert,
  UiButton,
  UiInput,
  UiTable,
  UiTag,
} from '../../../components/ui'
import { shortID } from '../format'
import DockerWorkSurface from './DockerWorkSurface.vue'
import { usePagedList } from '../usePagedList'

const {
  items: networks,
  total,
  hasMore,
  search,
  loading,
  loadingMore,
  error,
  reload,
  loadMore,
} = usePagedList<DockerNetwork>(async (options) => {
  const result = await listNetworksPage(options)
  return {
    rows: result.networks ?? [],
    total: result.total ?? result.count,
    hasMore: !!result.has_more,
  }
})

const desktopColumns = [
  { title: '网络', slotName: 'name', width: 260 },
  { title: '驱动 / Scope', slotName: 'driver', width: 170 },
  { title: '属性', slotName: 'flags', width: 180 },
  { title: '连接容器', slotName: 'containers', width: 360 },
]
const mobileColumns = [
  { title: '网络', slotName: 'name', width: 142 },
  { title: '驱动', slotName: 'driver', width: 94 },
  { title: '容器', slotName: 'containers', width: 70 },
]

const compact = ref(false)
let media: MediaQueryList | null = null
const columns = computed(() => (compact.value ? mobileColumns : desktopColumns))
const scrollX = computed(() => (compact.value ? 306 : 970))

function syncNarrow(event?: MediaQueryListEvent) {
  compact.value = event ? event.matches : Boolean(media?.matches)
}

onMounted(() => {
  media = window.matchMedia('(max-width: 720px)')
  syncNarrow()
  media.addEventListener('change', syncNarrow)
})
onBeforeUnmount(() => media?.removeEventListener('change', syncNarrow))

function clearSearch() {
  search.value = ''
  void reload()
}

</script>

<template>
  <DockerWorkSurface>
    <Toolbar aria-label="网络工具栏">
      <template #start>
        <UiTag size="small">{{ networks.length }} / {{ total }} 个网络</UiTag>
      </template>
      <template #end>
        <UiInput
          v-model="search"
          allow-clear
          placeholder="搜索网络、驱动或容器"
          class="search"
        />
        <UiButton :loading="loading" @click="reload">刷新</UiButton>
      </template>
    </Toolbar>

    <UiAlert type="info" title="只读网络视图">
      展示 Docker 网络以及连接到它的容器；不提供创建、删除或网络编排，v1 只读。
    </UiAlert>

    <UiAlert v-if="error" type="error" title="读取网络列表失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="reload">重试</UiButton>
      </template>
    </UiAlert>

    <div class="table-scroll">
      <UiTable
        :columns="columns"
        :data="networks"
        :loading="loading"
        :pagination="false"
        :bordered="false"
        :scroll="{ x: '100%', minWidth: scrollX }"
        row-key="id"
        stripe
      >
      <template #empty>
        <EmptyState
          :kind="search.trim() ? 'filtered' : 'empty'"
          :title="search.trim() ? '没有匹配的网络' : '还没有 Docker 网络'"
          :reason="search.trim() ? '当前搜索下没有网络。' : '本机 Docker daemon 还没有网络。'"
          :next="search.trim() ? '清除搜索后重新加载。' : '创建容器或网络后刷新列表。'"
          :cta="search.trim() ? '清除搜索' : '刷新'"
          @action="search.trim() ? clearSearch() : reload()"
        />
      </template>
      <template #name="{ record }">
        <div class="name">
          <strong class="mono">{{ record.name }}</strong>
          <span class="hint mono">{{ shortID(record.id) }}</span>
        </div>
      </template>
      <template #driver="{ record }">
        {{ compact ? record.driver : `${record.driver} / ${record.scope || 'local'}` }}
      </template>
      <template #flags="{ record }">
        <div class="tags">
          <UiTag :color="record.internal ? 'orange' : 'gray'" size="small">
            {{ record.internal ? 'internal' : '外部可达' }}
          </UiTag>
          <UiTag :color="record.attachable ? 'green' : 'gray'" size="small">
            {{ record.attachable ? 'attachable' : '不可附加' }}
          </UiTag>
        </div>
      </template>
      <template #containers="{ record }">
        <span v-if="compact" class="hint">{{ (record.containers || []).length }} 个</span>
        <div v-else-if="(record.containers || []).length" class="tags">
          <UiTag size="small" color="gray">
            {{ record.containers.length }} 个容器
          </UiTag>
          <UiTag v-for="container in record.containers" :key="container" size="small">
            {{ container }}
          </UiTag>
        </div>
        <span v-else class="hint">没有容器连接</span>
      </template>
      </UiTable>
    </div>

    <TableFooter :total="total" :shown="networks.length" displayed-only>
      <template #summary>
        <span class="hint">共 {{ total }} 个网络 · 已加载 {{ networks.length }}</span>
        <UiButton v-if="hasMore" size="small" :loading="loadingMore" @click="loadMore">
          加载更多
        </UiButton>
      </template>
    </TableFooter>
  </DockerWorkSurface>
</template>

<style scoped>
.name,
.tags {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4) var(--sp-8);
}

.search {
  width: var(--size-300);
}

.table-scroll {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
}

.name {
  flex-direction: column;
}

.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .search {
    width: 100%;
  }
}
</style>
