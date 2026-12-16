<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  listDockerImages,
  type DockerImage,
  type DockerPullProgress,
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
  toast,
} from '../../../components/ui'
import { formatBytes, formatUnix, imageReference, shortID } from '../format'
import DockerNote from './DockerNote.vue'
import DockerWorkSurface from './DockerWorkSurface.vue'
import ImageBuildEntry from './ImageBuildEntry.vue'
import ImageLoadEntry from './ImageLoadEntry.vue'
import DockerCreateEntry from './DockerCreateEntry.vue'
import ImageRowMenu from './ImageRowMenu.vue'
import ImagePullModal from './ImagePullModal.vue'
import { useImagePull } from '../useImagePull'
import { usePagedList } from '../usePagedList'

const props = defineProps<{ refreshToken?: number }>()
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
  const result = await listDockerImages(options)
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

const desktopColumns = [
  { title: '镜像 / 标签', slotName: 'reference', width: 340 },
  { title: 'ID', slotName: 'id', width: 140 },
  { title: '大小', slotName: 'size', width: 120 },
  { title: '创建时间', slotName: 'created', width: 190 },
  { title: '容器', slotName: 'containers', width: 100 },
  // The row holds two controls side by side (menu trigger + 创建容器): two mini
  // buttons are 48 + 72 plus the gap, and the cell's own padding is 32, so 168
  // is the first width that keeps them on one line instead of stacking.
  { title: '操作', slotName: 'actions', width: 168, fixed: 'right' as const },
]
const mobileColumns = [
  { title: '镜像 / 标签', slotName: 'reference', width: 152 },
  { title: '大小', slotName: 'size', width: 90 },
  { title: '操作', slotName: 'actions', width: 74, fixed: 'right' as const },
]

const compact = ref(false)
let media: MediaQueryList | null = null
const columns = computed(() => (compact.value ? mobileColumns : desktopColumns))
// The declared minimum must equal the column widths, or the table stops
// scrolling before the widest row is fully visible.
const scrollX = computed(() => (compact.value ? 316 : 1058))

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
  // A failed or canceled pull stays in the dialog, which already shows
  // pullError inline; a second toast would repeat the same sentence.
}

async function afterPrune() {
  await reload()
  emit('changed')
}

// Both prune entries moved to the tab-strip menu; the shell bumps the token
// after one of them ran, which is the reload the toolbar used to do.
watch(
  () => props.refreshToken,
  () => {
    void afterPrune()
  },
)

async function openPull() {
  pullError.value = ''
  pullVisible.value = true
  // A finished failure/canceled progress stays on the agent only until the
  // operator retries. Reset before showing the form unless a pull is actually
  // running, so closing and reopening is never a dead end.
  const attached = await resumePull()
  if (!attached) resetPull()
}

async function submitPull(reference: string) {
  if (pullBusy.value) return
  try {
    await startPull(reference)
  } catch {
    // useImagePull already put the reason in pullError, which the dialog shows.
  }
}

</script>

<template>
  <DockerWorkSurface>
    <Toolbar aria-label="镜像工具栏">
      <template #start>
        <ImageBuildEntry @built="() => { void reload(); emit('changed') }" />
        <ImageLoadEntry @loaded="() => { void reload(); emit('changed') }" />
        <UiButton type="primary" @click="openPull">拉取镜像</UiButton>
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

    <DockerNote title="宿主机级镜像管理">
      <p>拉取、删除和清理都作用于本机 Docker daemon；不会按容器白名单过滤。</p>
      <p>删除镜像前需要输入 tag 或 ID，清理悬空镜像需要输入 PRUNE。</p>
    </DockerNote>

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
        :scroll="{ x: '100%', minWidth: scrollX }"
        row-key="id"
        stripe
        size="small"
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
        <div
          v-if="(record.used_by || []).length"
          class="tags"
          :title="(record.used_by || []).join(', ')"
        >
          <UiTag
            v-for="name in (record.used_by || []).slice(0, 3)"
            :key="name"
            size="small"
            color="arcoblue"
          >
            {{ name.length > 18 ? `${name.slice(0, 18)}…` : name }}
          </UiTag>
          <span v-if="(record.used_by || []).length > 3" class="hint">
            +{{ (record.used_by || []).length - 3 }}
          </span>
        </div>
        <UiTag v-else-if="record.containers" :color="'orange'" size="small">
          {{ record.containers }}
        </UiTag>
        <span v-else class="hint">—</span>
      </template>
      <template #actions="{ record }">
        <div class="row-actions">
          <ImageRowMenu
            :image="record"
            @changed="() => { void reload(); emit('changed') }"
          />
          <DockerCreateEntry
            :initial-image="imageReference(record)"
            trigger-label="创建容器"
            trigger-size="mini"
          />
        </div>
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
    @retry="resetPull"
  />
</template>

<style scoped>
.references {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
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

.row-actions {
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: var(--sp-8);
}

.tags {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4);
}

@media (max-width: 720px) {
  .search {
    width: 100%;
  }
  /* The narrow layout gives the action column 74px, which cannot hold the two
     controls on one line; wrap them there instead of spilling sideways. */
  .row-actions {
    flex-wrap: wrap;
  }
}
</style>
