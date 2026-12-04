<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  createNetwork,
  describeDockerError,
  listNetworksPage,
  removeNetwork,
  type DockerNetwork,
} from '../../../api/docker'
import {
  EmptyState,
  TableFooter,
  Toolbar,
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  UiTable,
  UiTag,
  toast,
} from '../../../components/ui'
import { shortID } from '../format'
import DockerConfirmModal from './DockerConfirmModal.vue'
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
  { title: '操作', slotName: 'actions', width: 96, fixed: 'right' as const },
]
const mobileColumns = [
  { title: '网络', slotName: 'name', width: 142 },
  { title: '驱动', slotName: 'driver', width: 94 },
  { title: '容器', slotName: 'containers', width: 70 },
  { title: '操作', slotName: 'actions', width: 76, fixed: 'right' as const },
]

const compact = ref(false)
let media: MediaQueryList | null = null
const columns = computed(() => (compact.value ? mobileColumns : desktopColumns))
const scrollX = computed(() => (compact.value ? 382 : 1066))

const createVisible = ref(false)
const createName = ref('')
const createBusy = ref(false)
const createError = ref('')

const removeVisible = ref(false)
const removeTarget = ref<DockerNetwork | null>(null)
const removeBusy = ref(false)
const removeError = ref('')

function openCreate() {
  createName.value = ''
  createError.value = ''
  createVisible.value = true
}

async function submitCreate() {
  const name = createName.value.trim()
  if (!name || createBusy.value) return
  createBusy.value = true
  createError.value = ''
  try {
    const network = await createNetwork(name, 'bridge')
    toast.success(`已创建网络 ${network.name}`)
    createVisible.value = false
    await reload()
  } catch (e) {
    createError.value = describeDockerError(e)
    toast.error(`创建网络失败：${createError.value}`)
  } finally {
    createBusy.value = false
  }
}

function openRemove(network: DockerNetwork) {
  removeTarget.value = network
  removeError.value = ''
  removeVisible.value = true
}

async function submitRemove(_force: boolean, typedValue: string) {
  const target = removeTarget.value
  if (!target || removeBusy.value) return
  removeBusy.value = true
  removeError.value = ''
  try {
    await removeNetwork(target.id, typedValue)
    toast.success(`已删除网络 ${target.name}`)
    removeVisible.value = false
    removeTarget.value = null
    await reload()
  } catch (e) {
    removeError.value = describeDockerError(e)
    toast.error(`删除网络失败：${removeError.value}`)
  } finally {
    removeBusy.value = false
  }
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
        <UiButton type="primary" @click="openCreate">创建网络</UiButton>
        <UiButton :loading="loading" @click="reload">刷新</UiButton>
      </template>
    </Toolbar>

    <UiAlert type="info" title="网络的作用域">
      可以创建和删除 bridge 网络；预置的 bridge / host / none 由 Docker 自己维护，
      Docker 会拒绝删除。删除一个仍有容器连接的网络会失败，请先断开容器。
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
      <template #actions="{ record }">
        <UiButton size="mini" status="danger" @click="openRemove(record)">删除</UiButton>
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

  <UiModal
    v-model:visible="createVisible"
    title="创建网络"
    :width="520"
    :mask-closable="false"
    @cancel="!createBusy && (createVisible = false)"
  >
    <UiAlert v-if="createError" type="error" title="创建失败">{{ createError }}</UiAlert>
    <label class="field">
      <span>网络名称</span>
      <UiInput
        v-model="createName"
        placeholder="例如 app-net"
        autocomplete="off"
        :disabled="createBusy"
        @keyup.enter="submitCreate"
      />
    </label>
    <p class="hint">驱动固定为 bridge；名称只能包含字母、数字、下划线、点与连字符。</p>
    <template #footer>
      <div class="actions">
        <UiButton :disabled="createBusy" @click="createVisible = false">取消</UiButton>
        <UiButton
          type="primary"
          :loading="createBusy"
          :disabled="!createName.trim()"
          @click="submitCreate"
        >
          创建
        </UiButton>
      </div>
    </template>
  </UiModal>

  <DockerConfirmModal
    v-model:visible="removeVisible"
    title="删除网络"
    :expected="removeTarget?.name ?? ''"
    :description="`删除网络 ${removeTarget?.name ?? ''} 不会删除容器，但会让它失去这个网络的连接。请输入完整网络名确认。`"
    confirm-label="删除网络"
    :busy="removeBusy"
    :error="removeError"
    @confirm="submitRemove"
  />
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

.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.field span {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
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
