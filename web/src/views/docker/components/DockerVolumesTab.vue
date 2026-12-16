<script setup lang="ts">
// Named volumes. Deleting one destroys the data that lives in it, so removal
// takes the same typed confirmation as a container and the page says so twice:
// in the description and in the force switch.
import { onBeforeUnmount, onMounted, ref, computed, h, watch } from 'vue'
import {
  createVolume,
  describeDockerError,
  listDockerVolumes,
  removeVolume,
  type DockerVolume,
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
  isAnonymousVolume,
  labelsText,
  volumeUsedByNames,
} from '../format'
import DockerConfirmModal from './DockerConfirmModal.vue'
import DockerNote from './DockerNote.vue'
import DockerWorkSurface from './DockerWorkSurface.vue'
import { usePagedList } from '../usePagedList'

const props = defineProps<{ refreshToken?: number }>()

const {
  items: volumes,
  total,
  hasMore,
  search,
  loading,
  loadingMore,
  error,
  reload,
  loadMore,
} = usePagedList<DockerVolume>(async (options) => {
  const result = await listDockerVolumes(options)
  return {
    rows: result.volumes ?? [],
    total: result.total ?? result.count,
    hasMore: !!result.has_more,
  }
})

const desktopColumns = [
  { title: '存储卷', slotName: 'name', width: 210 },
  { title: '挂载点', slotName: 'mountpoint', width: 240 },
  { title: '所属容器', slotName: 'usedby', width: 180 },
  { title: '驱动', slotName: 'driver', width: 100 },
  { title: '操作', slotName: 'actions', width: 96, fixed: 'right' as const },
]
const mobileColumns = [
  { title: '存储卷', slotName: 'name', width: 160 },
  { title: '所属容器', slotName: 'usedby', width: 100 },
  { title: '操作', slotName: 'actions', width: 76, fixed: 'right' as const },
]
const compact = ref(false)
let media: MediaQueryList | null = null
const columns = computed(() => (compact.value ? mobileColumns : desktopColumns))
// 5 columns + the 44px expand column; 创建时间 and 标签 now live in the row detail.
const scrollX = computed(() => (compact.value ? 380 : 870))

// Arco renders the expanded <tr>; the trigger is ours so it can carry aria-expanded.
const expandedKeys = ref<string[]>([])
function toggleDetail(key: string) {
  const open = expandedKeys.value.includes(key)
  expandedKeys.value = open ? expandedKeys.value.filter((item) => item !== key) : [...expandedKeys.value, key]
}
const detailTrigger = (record: DockerVolume) =>
  h(UiButton, { size: 'mini', type: 'text', 'aria-expanded': expandedKeys.value.includes(record.name), 'aria-label': `${record.name} 详情`, onClick: () => toggleDetail(record.name) }, () => (expandedKeys.value.includes(record.name) ? '▾' : '▸'))
const tableComponents = { operations: () => [{ name: 'expand', width: 44, fixed: true, render: detailTrigger }] }

function syncNarrow(event?: MediaQueryListEvent) {
  compact.value = event ? event.matches : Boolean(media?.matches)
}

onMounted(() => {
  media = window.matchMedia('(max-width: 720px)')
  syncNarrow()
  media.addEventListener('change', syncNarrow)
})
onBeforeUnmount(() => media?.removeEventListener('change', syncNarrow))

const createVisible = ref(false)
const createName = ref('')
const createBusy = ref(false)
const createError = ref('')

const removeDescription = computed(() => {
  const volume = removeTarget.value
  if (!volume) return ''
  const used = volumeUsedByNames(volume)
  const usage = used.length
    ? `正在被 ${used.length} 个容器使用（${used.join('、')}）；Docker 会拒绝删除仍在使用中的卷。`
    : '当前没有容器使用这个卷。'
  return `删除存储卷 ${volume.name} 会同时删除里面的数据，且不可恢复。${usage} 请输入完整卷名确认。`
})

const removeVisible = ref(false)
const removeTarget = ref<DockerVolume | null>(null)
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
    const volume = await createVolume(name)
    toast.success(`已创建存储卷 ${volume.name}`)
    createVisible.value = false
    await reload()
  } catch (e) {
    // The create dialog stays open with its own alert; one surface is enough.
    createError.value = describeDockerError(e)
  } finally {
    createBusy.value = false
  }
}

function openRemove(volume: DockerVolume) {
  removeTarget.value = volume
  removeError.value = ''
  removeVisible.value = true
}

async function submitRemove(force: boolean, typedValue: string) {
  const target = removeTarget.value
  if (!target || removeBusy.value) return
  removeBusy.value = true
  removeError.value = ''
  try {
    await removeVolume(target.name, typedValue, force)
    toast.success(`已删除存储卷 ${target.name}`)
    removeVisible.value = false
    removeTarget.value = null
    await reload()
  } catch (e) {
    // The typed gate stays open and shows removeError.
    removeError.value = describeDockerError(e)
  } finally {
    removeBusy.value = false
  }
}

function resetSearch() {
  if (!search.value) {
    void reload()
    return
  }
  search.value = ''
  void reload()
}

// The prune entry moved to the tab-strip menu; the shell bumps the token after
// a cleanup, which is the reload the toolbar used to do.
watch(
  () => props.refreshToken,
  () => {
    void reload()
  },
)
</script>

<template>
  <DockerWorkSurface>
    <Toolbar aria-label="存储卷工具栏">
      <template #start>
        <UiTag size="small">{{ volumes.length }} / {{ total }} 个存储卷</UiTag>
      </template>
      <template #end>
        <UiInput v-model="search" allow-clear placeholder="搜索存储卷名" class="search" />
        <UiButton type="primary" @click="openCreate">创建存储卷</UiButton>
        <UiButton :loading="loading" @click="reload">刷新</UiButton>
      </template>
    </Toolbar>

    <DockerNote title="命名卷是数据的位置">
      <p>
        应用与容器把数据写在命名卷里；删除存储卷会连同其中的数据一起删除，且不可恢复。
        正在被容器使用的卷需要显式打开“强制删除”。
      </p>
    </DockerNote>

    <UiAlert v-if="error" type="error" title="读取存储卷失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="reload">重试</UiButton>
      </template>
    </UiAlert>

    <div class="table-scroll">
      <UiTable
        :columns="columns"
        :data="volumes"
        :loading="loading"
        :pagination="false"
        :scroll="{ x: '100%', minWidth: scrollX }"
        :components="tableComponents"
        v-model:expanded-keys="expandedKeys"
        row-key="name"
        stripe
        size="small"
      >
        <template #empty>
          <EmptyState
            :kind="search.trim() ? 'filtered' : 'empty'"
            :title="search.trim() ? '没有匹配的存储卷' : '还没有存储卷'"
            :reason="
              search.trim() ? '当前搜索下没有存储卷。' : '本机 Docker daemon 还没有命名卷。'
            "
            :next="search.trim() ? '清除搜索后重新加载。' : '创建存储卷后刷新列表。'"
            :cta="search.trim() ? '清除搜索' : '创建存储卷'"
            @action="search.trim() ? resetSearch() : openCreate()"
          />
        </template>
        <template #name="{ record }">
          <div class="name">
            <strong class="mono">{{ record.name }}</strong>
            <span class="tags">
              <UiTag v-if="record.scope" size="small" color="gray">{{ record.scope }}</UiTag>
              <UiTag v-if="isAnonymousVolume(record)" size="small" color="orange">匿名</UiTag>
            </span>
          </div>
        </template>
        <template #usedby="{ record }">
          <div v-if="volumeUsedByNames(record).length" class="tags" :title="volumeUsedByNames(record).join(', ')">
            <UiTag v-for="name in volumeUsedByNames(record).slice(0, 3)" :key="name" size="small">
              {{ name }}
            </UiTag>
            <span v-if="volumeUsedByNames(record).length > 3" class="hint">+{{ volumeUsedByNames(record).length - 3 }}</span>
          </div>
          <span v-else class="hint">—</span>
        </template>
        <template #driver="{ record }">
          <span class="mono">{{ record.driver }}</span>
        </template>
        <template #mountpoint="{ record }">
          <span class="mono hint">{{ record.mountpoint || '—' }}</span>
        </template>
        <template #actions="{ record }">
          <UiButton size="mini" status="danger" @click="openRemove(record)">删除</UiButton>
        </template>
        <template #expand-row="{ record }">
          <dl class="detail">
            <dt>创建时间</dt><dd>{{ formatCreated(record.created_at) }}</dd>
            <dt>标签</dt><dd>{{ labelsText(record.labels) }}</dd>
            <dt>挂载点</dt><dd class="mono">{{ record.mountpoint || '—' }}</dd>
          </dl>
        </template>
      </UiTable>
    </div>

    <TableFooter :total="total" :shown="volumes.length" displayed-only>
      <template #summary>
        <span class="hint">共 {{ total }} 个存储卷 · 已加载 {{ volumes.length }}</span>
        <UiButton v-if="hasMore" size="small" :loading="loadingMore" @click="loadMore">
          加载更多
        </UiButton>
      </template>
    </TableFooter>
  </DockerWorkSurface>

  <UiModal
    v-model:visible="createVisible"
    title="创建存储卷"
    :width="520"
    :mask-closable="false"
    :on-before-cancel="() => !createBusy"
    @cancel="!createBusy && (createVisible = false)"
  >
    <UiAlert v-if="createError" type="error" title="创建失败">{{ createError }}</UiAlert>
    <label class="field">
      <span>存储卷名称</span>
      <UiInput
        v-model="createName"
        placeholder="例如 app-data"
        autocomplete="off"
        :disabled="createBusy"
        @keyup.enter="submitCreate"
      />
    </label>
    <p class="hint">驱动固定为 local；名称只能包含字母、数字、下划线、点与连字符。</p>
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
    title="删除存储卷"
    :expected="removeTarget?.name ?? ''"
    :description="removeDescription"
    confirm-label="删除存储卷"
    allow-force
    force-label="强制删除仍被容器使用的卷（force）"
    :busy="removeBusy"
    :error="removeError"
    @confirm="submitRemove"
  />
</template>

<style scoped>
.name {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.search {
  width: var(--size-240);
}

.table-scroll {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
}

.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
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

.hint {
  margin: var(--sp-8) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.tags {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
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
