<script setup lang="ts">
import {
  listNetworksPage,
  type DockerNetwork,
} from '../../../api/docker'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiEmpty,
  UiInput,
  UiTable,
  UiTag,
} from '../../../components/ui'
import { shortID } from '../format'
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

const columns = [
  { title: '网络', slotName: 'name', width: 260 },
  { title: '驱动 / Scope', slotName: 'driver', width: 170 },
  { title: '属性', slotName: 'flags', width: 180 },
  { title: '连接容器', slotName: 'containers', width: 360 },
]

</script>

<template>
  <UiCard :bordered="false">
    <div class="toolbar">
      <UiInput
        v-model="search"
        allow-clear
        placeholder="搜索网络、驱动或容器（服务端）"
        class="search"
      />
      <UiButton :loading="loading" @click="reload">刷新</UiButton>
    </div>

    <UiAlert type="info" title="只读网络视图">
      展示 Docker 网络以及连接到它的容器；不提供创建、删除或网络编排，v1 只读。
    </UiAlert>

    <UiAlert v-if="error" type="error" title="读取网络列表失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="reload">重试</UiButton>
      </template>
    </UiAlert>

    <UiTable
      :columns="columns"
      :data="networks"
      :loading="loading"
      :pagination="false"
      :bordered="false"
      :scroll="{ x: 970 }"
      row-key="id"
      stripe
    >
      <template #empty>
        <UiEmpty description="没有符合条件的 Docker 网络" />
      </template>
      <template #name="{ record }">
        <div class="name">
          <strong class="mono">{{ record.name }}</strong>
          <span class="hint mono">{{ shortID(record.id) }}</span>
        </div>
      </template>
      <template #driver="{ record }">
        {{ record.driver }} / {{ record.scope || 'local' }}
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
        <div v-if="(record.containers || []).length" class="tags">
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

    <div class="footer">
      <span class="hint">已加载 {{ networks.length }} / {{ total }} 个网络</span>
      <UiButton v-if="hasMore" :loading="loadingMore" @click="loadMore">加载更多</UiButton>
    </div>
  </UiCard>
</template>

<style scoped>
.toolbar,
.name,
.tags {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4) var(--sp-8);
}

.toolbar {
  align-items: center;
  justify-content: space-between;
  margin-bottom: var(--sp-12);
}

.search {
  width: 300px;
}

.name {
  flex-direction: column;
}

.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-family-code);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
}

@media (max-width: 720px) {
  .search {
    width: 100%;
  }
}
</style>
