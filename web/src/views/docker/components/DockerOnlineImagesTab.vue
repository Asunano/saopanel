<script setup lang="ts">
// P10 T5: the curated online image catalogue. It is a local, offline list that
// prefills two existing paths (pull and create). No Hub search, no popularity
// numbers: the panel has no telemetry and must not invent one.
import { computed, onBeforeUnmount, ref } from 'vue'
import type { DockerPullProgress } from '../../../api/docker'
import {
  EmptyState,
  TableFooter,
  Toolbar,
  UiButton,
  UiInput,
  UiModal,
  UiSelect,
  UiTable,
  UiTag,
  toast,
} from '../../../components/ui'
import { useImagePull } from '../useImagePull'
import { DOCKER_CATALOG, searchCatalog, type DockerCatalogEntry } from '../catalog'
import DockerCreateEntry from './DockerCreateEntry.vue'
import DockerNote from './DockerNote.vue'
import DockerWorkSurface from './DockerWorkSurface.vue'
import ImagePullModal from './ImagePullModal.vue'

const query = ref('')
const source = ref<'all' | '官方' | '第三方'>('all')
const page = ref(1)
const pageSize = ref(20)

const pullVisible = ref(false)
const pullTarget = ref('')
const details = ref<DockerCatalogEntry | null>(null)
const detailsVisible = ref(false)
const emit = defineEmits<{ (e: 'changed'): void }>()

const {
  progress: pullProgress,
  busy: pullBusy,
  error: pullError,
  reset: resetPull,
  resume: resumePull,
  start: startPull,
  cancel: cancelPull,
} = useImagePull(onPullFinished)

const filtered = computed(() => {
  const rows = searchCatalog(query.value)
  if (source.value === 'all') return rows
  return rows.filter((row) => row.source === source.value)
})

const total = computed(() => filtered.value.length)
const pageRows = computed(() =>
  filtered.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value),
)

const sourceOptions = [
  { label: '全部来源', value: 'all' },
  { label: '官方', value: '官方' },
  { label: '第三方', value: '第三方' },
]

const columns = [
  { title: '镜像名', slotName: 'name', width: 260 },
  { title: '来源', slotName: 'source', width: 100 },
  { title: '说明', slotName: 'description' },
  { title: '操作', slotName: 'actions', width: 220, fixed: 'right' as const },
]

function onPullFinished(status: DockerPullProgress) {
  if (status.done) {
    toast.success(`已拉取 ${status.reference}`)
    pullVisible.value = false
    resetPull()
    // The image now exists on the node: the images tab and the page counters
    // are stale until they hear about it.
    emit('changed')
  }
  // A failed pull stays in the dialog, which already shows pullError inline.
}

function resetPage() {
  page.value = 1
}

async function openPull(entry: DockerCatalogEntry) {
  pullTarget.value = entry.pull
  pullVisible.value = true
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

function openDetails(entry: DockerCatalogEntry) {
  details.value = entry
  detailsVisible.value = true
}

onBeforeUnmount(() => {
  // The pull timer is owned by the composable; leaving the tab stops this
  // page's poll without canceling the agent's pull.
})
</script>

<template>
  <DockerWorkSurface>
    <DockerNote title="示例目录，可自行输入任意镜像">
      <p>
        这是一个随面板发布的精选示例目录，不联网、不收集热度数据，也不代表官方推荐。
        拉取与创建仍走现有策略、白名单和确认；条目只是预填文本。
      </p>
    </DockerNote>

    <Toolbar aria-label="线上镜像工具栏">
      <template #start>
        <UiTag size="small">{{ total }} 个示例镜像</UiTag>
      </template>
      <template #end>
        <UiInput
          v-model="query"
          allow-clear
          placeholder="搜索镜像名、说明或标签"
          class="search"
          @input="resetPage"
        />
        <div class="source" role="group" aria-label="镜像来源筛选">
          <UiSelect v-model="source" :options="sourceOptions" @change="resetPage" />
        </div>
      </template>
    </Toolbar>

    <div class="table-scroll">
      <UiTable
        :columns="columns"
        :data="pageRows"
        :pagination="false"
        :scroll="{ x: '100%', minWidth: 900 }"
        row-key="name"
        stripe
        size="small"
      >
        <template #empty>
          <EmptyState
            kind="filtered"
            title="没有匹配的镜像"
            reason="当前搜索或来源过滤下没有条目。"
            next="清除搜索或切换回全部来源。"
            cta="清除搜索"
            @action="query = ''; source = 'all'; resetPage()"
          />
        </template>
        <template #name="{ record }">
          <div class="stack">
            <span class="mono">{{ record.name }}</span>
            <span class="tags">
              <UiTag v-for="tag in record.tags.slice(0, 3)" :key="tag" size="small">{{ tag }}</UiTag>
            </span>
          </div>
        </template>
        <template #source="{ record }">
          <UiTag :color="record.official ? 'arcoblue' : 'gray'" size="small">
            {{ record.source }}
          </UiTag>
        </template>
        <template #description="{ record }">
          <span class="desc" :title="record.description">{{ record.description }}</span>
        </template>
        <template #actions="{ record }">
          <div class="row-actions">
            <DockerCreateEntry
              :initial-image="record.pull"
              trigger-label="创建容器"
              trigger-size="mini"
            />
            <UiButton size="mini" @click="openDetails(record)">简介</UiButton>
            <UiButton size="mini" type="primary" @click="openPull(record)">拉取</UiButton>
          </div>
        </template>
      </UiTable>
    </div>

    <TableFooter
      :total="total"
      :page="page"
      :page-size="pageSize"
      @page-change="page = $event"
      @page-size-change="pageSize = $event"
    />

    <ImagePullModal
      v-model:visible="pullVisible"
      :busy="pullBusy"
      :error="pullError"
      :progress="pullProgress"
      :initial-reference="pullTarget"
      @submit="submitPull"
      @cancel-pull="cancelPull"
      @retry="resetPull"
    />

    <UiModal
      v-model:visible="detailsVisible"
      :title="details?.name ?? '镜像简介'"
      :width="560"
    >
      <p class="hint">{{ details?.description }}</p>
      <div class="tags">
        <UiTag v-for="tag in details?.tags ?? []" :key="tag" size="small">{{ tag }}</UiTag>
      </div>
      <p class="hint">来源：{{ details?.source }}。目录条目只是预填文本，不承诺镜像可用。</p>
      <template #footer>
        <div class="row-actions">
          <UiButton @click="detailsVisible = false">关闭</UiButton>
        </div>
      </template>
    </UiModal>
  </DockerWorkSurface>
</template>

<style scoped>
.search {
  width: var(--size-240);
}

.source {
  width: var(--size-120);
}

.table-scroll {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
}

.stack {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.tags,
.row-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4);
}

.row-actions {
  justify-content: flex-end;
}

.desc {
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--color-text-2);
}

.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .search {
    width: 100%;
  }
}
</style>
