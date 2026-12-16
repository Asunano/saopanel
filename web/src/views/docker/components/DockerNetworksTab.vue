<script setup lang="ts">
import { computed, h, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  createNetwork,
  describeDockerError,
  listDockerNetworks,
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
import {
  formatCreated,
  labelsText,
  networkGateway,
  networkSubnet,
  networkSubnetTitle,
  shortID,
} from '../format'
import DockerConfirmModal from './DockerConfirmModal.vue'
import DockerNote from './DockerNote.vue'
import DockerWorkSurface from './DockerWorkSurface.vue'
import { usePagedList } from '../usePagedList'

const props = defineProps<{ refreshToken?: number }>()
const emit = defineEmits<{ (e: 'changed', total: number): void }>()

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
  const result = await listDockerNetworks(options)
  return {
    rows: result.networks ?? [],
    total: result.total ?? result.count,
    hasMore: !!result.has_more,
  }
})

const desktopColumns = [
  { title: '网络', slotName: 'name', width: 220 },
  { title: '设备', slotName: 'driver', width: 150 },
  { title: 'IPv4 网络号', slotName: 'subnet', width: 150 },
  { title: 'IPv4 网关', slotName: 'gateway', width: 140 },
  { title: '连接容器', slotName: 'containers', width: 190 },
  { title: '操作', slotName: 'actions', width: 96, fixed: 'right' as const },
]
const mobileColumns = [
  { title: '网络', slotName: 'name', width: 150 },
  { title: '驱动', slotName: 'driver', width: 90 },
  { title: '操作', slotName: 'actions', width: 76, fixed: 'right' as const },
]

const compact = ref(false)
let media: MediaQueryList | null = null
const columns = computed(() => (compact.value ? mobileColumns : desktopColumns))
// 6 columns + the 44px expand column; 标签 / 创建时间 moved into the row detail.
const scrollX = computed(() => (compact.value ? 360 : 990))

// Arco renders the expanded <tr>; the trigger is ours so it can carry aria-expanded.
const expandedKeys = ref<string[]>([])
function toggleDetail(key: string) {
  const open = expandedKeys.value.includes(key)
  expandedKeys.value = open ? expandedKeys.value.filter((item) => item !== key) : [...expandedKeys.value, key]
}
const detailTrigger = (record: DockerNetwork) =>
  h(UiButton, { size: 'mini', type: 'text', 'aria-expanded': expandedKeys.value.includes(record.id), 'aria-label': `${record.name} 详情`, onClick: () => toggleDetail(record.id) }, () => (expandedKeys.value.includes(record.id) ? '▾' : '▸'))
const tableComponents = { operations: () => [{ name: 'expand', width: 44, fixed: true, render: detailTrigger }] }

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
    emit('changed', total.value)
  } catch (e) {
    // The create dialog stays open with its own alert; one surface is enough.
    createError.value = describeDockerError(e)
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
    emit('changed', total.value)
  } catch (e) {
    // The typed gate stays open and shows removeError.
    removeError.value = describeDockerError(e)
  } finally {
    removeBusy.value = false
  }
}

async function afterPrune() {
  await reload()
  emit('changed', total.value)
}

// The prune entry moved to the tab-strip menu; the shell bumps the token after
// a cleanup, which is the reload and badge refresh the toolbar used to do.
watch(
  () => props.refreshToken,
  () => {
    void afterPrune()
  },
)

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

    <DockerNote title="网络的作用域">
      <p>
        可以创建和删除 bridge 网络；预置的 bridge / host / none 由 Docker 自己维护，
        Docker 会拒绝删除。删除一个仍有容器连接的网络会失败，请先断开容器。
      </p>
    </DockerNote>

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
        :scroll="{ x: '100%', minWidth: scrollX }"
        :components="tableComponents"
        v-model:expanded-keys="expandedKeys"
        row-key="id"
        stripe
        size="small"
      >
      <template #empty>
        <EmptyState
          :kind="search.trim() ? 'filtered' : 'empty'"
          :title="search.trim() ? '没有匹配的网络' : '还没有 Docker 网络'"
          :reason="search.trim() ? '当前搜索下没有网络。' : '本机 Docker daemon 还没有网络。'"
          :next="search.trim() ? '清除搜索后重新加载。' : '可以先创建一个 bridge 网络。'"
          :cta="search.trim() ? '清除搜索' : '创建网络'"
          @action="search.trim() ? clearSearch() : openCreate()"
        />
      </template>
      <template #name="{ record }">
        <div class="name">
          <strong class="mono">{{ record.name }}</strong>
          <span class="hint mono">{{ shortID(record.id) }}</span>
        </div>
      </template>
      <template #driver="{ record }">
        <div class="stack">
          <span>{{ record.driver }} / {{ record.scope || 'local' }}</span>
          <span class="tags">
            <UiTag v-if="record.internal" size="small" color="orange">internal</UiTag>
            <UiTag v-if="record.attachable" size="small" color="green">attachable</UiTag>
          </span>
        </div>
      </template>
      <template #subnet="{ record }">
        <span class="mono" :title="networkSubnetTitle(record)">{{ networkSubnet(record) }}</span>
      </template>
      <template #gateway="{ record }">
        <span class="mono">{{ networkGateway(record) }}</span>
      </template>
      <template #containers="{ record }">
        <div v-if="(record.containers || []).length" class="tags">
          <UiTag v-for="container in record.containers" :key="container" size="small">
            {{ container }}
          </UiTag>
          <span class="hint">共 {{ record.containers.length }} 个</span>
        </div>
        <span v-else class="hint">没有容器连接</span>
      </template>
      <template #actions="{ record }">
        <UiButton size="mini" status="danger" @click="openRemove(record)">删除</UiButton>
      </template>
      <template #expand-row="{ record }">
        <dl class="detail">
          <dt>标签</dt><dd>{{ labelsText(record.labels) }}</dd>
          <dt>创建时间</dt><dd>{{ formatCreated(record.created) }}</dd>
          <dt>网络 ID</dt><dd class="mono">{{ record.id }}</dd>
        </dl>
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
    :on-before-cancel="() => !createBusy"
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

.stack {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.detail { display: flex; flex-wrap: wrap; gap: var(--sp-4) var(--sp-16); margin: 0; }

.detail dt { color: var(--color-text-3); font-size: var(--fs-hint); }

.detail dd { margin: 0; overflow-wrap: anywhere; }

@media (max-width: 720px) {
  .search {
    width: 100%;
  }
}
</style>
