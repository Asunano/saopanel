<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  describeDockerError,
  listImagesPage,
  pruneImages,
  removeImage,
  type DockerImage,
  type DockerPullProgress,
} from '../../../api/docker'
import {
  EmptyState,
  RowActions,
  TableFooter,
  Toolbar,
  UiAlert,
  UiButton,
  UiInput,
  UiTable,
  UiTag,
  toast,
} from '../../../components/ui'
import { formatBytes, formatUnix, imageReference, shortID } from '../format'
import DockerConfirmModal from './DockerConfirmModal.vue'
import DockerWorkSurface from './DockerWorkSurface.vue'
import ImagePullModal from './ImagePullModal.vue'
import { useImagePull } from '../useImagePull'
import { usePagedList } from '../usePagedList'

const emit = defineEmits<{ (e: 'changed'): void }>()

const {
  items: images,
  total,
  hasMore,
  search,
  loading,
  loadingMore,
  error,
  reload,
  loadMore,
} = usePagedList<DockerImage>(async (options) => {
  const result = await listImagesPage(options)
  return {
    rows: result.images ?? [],
    total: result.total ?? result.count,
    hasMore: !!result.has_more,
  }
})

const pullVisible = ref(false)

const {
  progress: pullProgress,
  busy: pullBusy,
  error: pullError,
  start: startPull,
  cancel: cancelPull,
  resume: resumePull,
  reset: resetPull,
} = useImagePull(onPullFinished)

const removeVisible = ref(false)
const removeTarget = ref<DockerImage | null>(null)
const removeBusy = ref(false)
const removeError = ref('')

const pruneVisible = ref(false)
const pruneBusy = ref(false)
const pruneError = ref('')

const desktopColumns = [
  { title: '镜像 / 标签', slotName: 'reference', width: 340 },
  { title: 'ID', slotName: 'id', width: 140 },
  { title: '大小', slotName: 'size', width: 120 },
  { title: '创建时间', slotName: 'created', width: 190 },
  { title: '容器', slotName: 'containers', width: 100 },
  { title: '操作', slotName: 'actions', width: 100, fixed: 'right' as const },
]
const mobileColumns = [
  { title: '镜像 / 标签', slotName: 'reference', width: 152 },
  { title: '大小', slotName: 'size', width: 90 },
  { title: '操作', slotName: 'actions', width: 74, fixed: 'right' as const },
]

const compact = ref(false)
let media: MediaQueryList | null = null
const columns = computed(() => (compact.value ? mobileColumns : desktopColumns))
const scrollX = computed(() => (compact.value ? 316 : 990))

function syncNarrow(event?: MediaQueryListEvent) {
  compact.value = event ? event.matches : Boolean(media?.matches)
}

onMounted(() => {
  media = window.matchMedia('(max-width: 720px)')
  syncNarrow()
  media.addEventListener('change', syncNarrow)
})
onBeforeUnmount(() => media?.removeEventListener('change', syncNarrow))

const removeReference = computed(() =>
  removeTarget.value ? imageReference(removeTarget.value) : '',
)
const rowActions = [{ key: 'remove', label: '删除', danger: true }]

function openRemove(image: DockerImage) {
  removeTarget.value = image
  removeError.value = ''
  removeVisible.value = true
}

function onRowAction(key: string, image: DockerImage) {
  if (key === 'remove') openRemove(image)
}

function clearSearch() {
  search.value = ''
  void reload()
}

function onPullFinished(status: DockerPullProgress) {
  if (status.done) {
    toast.success(
      status.result?.status
        ? `已拉取 ${status.reference}：${status.result.status}`
        : `已拉取 ${status.reference}`,
    )
    pullVisible.value = false
    resetPull()
    void reload()
    emit('changed')
    return
  }
  if (status.failed) {
    toast.error(`拉取镜像失败：${status.error || '未知原因'}`)
  }
}

function openPull() {
  pullError.value = ''
  pullVisible.value = true
  void resumePull()
}

async function submitPull(reference: string) {
  if (pullBusy.value) return
  try {
    await startPull(reference)
  } catch (e) {
    toast.error(`拉取镜像失败：${describeDockerError(e)}`)
  }
}

async function submitRemove(force: boolean, typedValue: string) {
  const target = removeTarget.value
  if (!target || removeBusy.value) return
  removeBusy.value = true
  removeError.value = ''
  try {
    await removeImage(removeReference.value, typedValue, force)
    toast.success(`已删除镜像 ${removeReference.value}`)
    removeVisible.value = false
    removeTarget.value = null
    await reload()
    emit('changed')
  } catch (e) {
    removeError.value = describeDockerError(e)
    toast.error(`删除镜像失败：${removeError.value}`)
  } finally {
    removeBusy.value = false
  }
}

async function submitPrune(_force: boolean, confirm: string) {
  if (pruneBusy.value) return
  pruneBusy.value = true
  pruneError.value = ''
  try {
    const result = await pruneImages(confirm)
    const deleted = result.deleted ?? []
    if (deleted.length) {
      toast.success(
        `已清理 ${deleted.length} 个悬空镜像，释放 ${formatBytes(result.space_reclaimed)}`,
      )
    } else {
      toast.info('没有可清理的悬空镜像')
    }
    pruneVisible.value = false
    await reload()
    emit('changed')
  } catch (e) {
    pruneError.value = describeDockerError(e)
    toast.error(`清理镜像失败：${pruneError.value}`)
  } finally {
    pruneBusy.value = false
  }
}

</script>

<template>
  <DockerWorkSurface>
    <Toolbar aria-label="镜像工具栏">
      <template #start>
        <UiButton type="primary" @click="openPull">拉取镜像</UiButton>
        <UiButton @click="pruneError = ''; pruneVisible = true">清理悬空</UiButton>
      </template>
      <template #end>
        <UiInput
          v-model="search"
          allow-clear
          placeholder="搜索仓库、标签或镜像 ID"
          class="search"
        />
        <UiButton :loading="loading" @click="reload">刷新</UiButton>
      </template>
    </Toolbar>

    <UiAlert type="info" title="宿主机级镜像管理">
      拉取、删除和清理都作用于本机 Docker daemon；不会按容器白名单过滤。
      删除镜像前需要输入 tag 或 ID，清理悬空镜像需要输入 PRUNE。
    </UiAlert>

    <UiAlert v-if="error" type="error" title="读取镜像列表失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="reload">重试</UiButton>
      </template>
    </UiAlert>

    <div class="table-scroll">
      <UiTable
        :columns="columns"
        :data="images"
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
          :title="search.trim() ? '没有匹配的镜像' : '还没有镜像'"
          :reason="search.trim() ? '当前搜索下没有镜像。' : '本机 Docker daemon 还没有镜像。'"
          :next="search.trim() ? '清除搜索后重新加载。' : '拉取一个镜像后即可创建容器。'"
          :cta="search.trim() ? '清除搜索' : '拉取第一个镜像'"
          @action="search.trim() ? clearSearch() : openPull()"
        />
      </template>

      <template #reference="{ record }">
        <div class="references">
          <UiTag
            v-for="tag in record.repo_tags || []"
            :key="tag"
            size="small"
            color="arcoblue"
          >
            {{ tag }}
          </UiTag>
          <UiTag v-if="!(record.repo_tags || []).length" size="small" color="gray">
            &lt;none&gt;
          </UiTag>
        </div>
      </template>

      <template #id="{ record }">
        <span class="mono" :title="record.id">{{ shortID(record.id) }}</span>
      </template>
      <template #size="{ record }">
        <span class="size">{{ formatBytes(record.size) }}</span>
      </template>
      <template #created="{ record }">{{ formatUnix(record.created) }}</template>
      <template #containers="{ record }">
        <UiTag :color="record.containers ? 'orange' : 'gray'" size="small">
          {{ record.containers }}
        </UiTag>
      </template>
      <template #actions="{ record }">
        <RowActions :actions="rowActions" :max-visible="1" @action="onRowAction($event, record)" />
      </template>
      </UiTable>
    </div>

    <TableFooter :total="total" :shown="images.length" displayed-only>
      <template #summary>
        <span class="hint">共 {{ total }} 个镜像 · 已加载 {{ images.length }}</span>
        <UiButton v-if="hasMore" size="small" :loading="loadingMore" @click="loadMore">
          加载更多
        </UiButton>
      </template>
    </TableFooter>
  </DockerWorkSurface>

  <ImagePullModal
    v-model:visible="pullVisible"
    :busy="pullBusy"
    :error="pullError"
    :progress="pullProgress"
    @submit="submitPull"
    @cancel-pull="cancelPull"
  />

  <DockerConfirmModal
    v-model:visible="removeVisible"
    title="删除镜像"
    :expected="removeReference"
    :description="`删除镜像 ${removeReference} 的 tag/ID。若仍有容器使用这个镜像，Docker 可能拒绝删除。`"
    confirm-label="删除镜像"
    allow-force
    force-label="强制删除镜像（force）"
    :busy="removeBusy"
    :error="removeError"
    @confirm="submitRemove"
  />

  <DockerConfirmModal
    v-model:visible="pruneVisible"
    title="清理悬空镜像"
    expected="PRUNE"
    description="只删除没有 tag、也没有容器引用的悬空镜像层；不会删除有 tag 的镜像。"
    confirm-label="清理悬空镜像"
    :busy="pruneBusy"
    :error="pruneError"
    @confirm="submitPrune"
  />
</template>

<style scoped>
.references {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.search {
  width: var(--size-300);
}

.references {
  gap: var(--sp-4);
}

.table-scroll {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
}

.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.size {
  white-space: nowrap;
}

@media (max-width: 720px) {
  .search {
    width: 100%;
  }
}
</style>
