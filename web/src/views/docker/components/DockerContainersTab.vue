<script setup lang="ts">
import { computed, ref, watch, type Ref } from 'vue'
import {
  describeDockerError,
  removeContainer,
  runContainerAction,
  type DockerContainer,
} from '../../../api/docker'
import {
  EmptyState,
  TableFooter,
  Toolbar,
  UiAlert,
  UiButton,
  UiInput,
  UiSelect,
  UiSkeleton,
  UiSkeletonShape,
  UiTag,
  toast,
} from '../../../components/ui'
import ContainerBackupExportModal from './ContainerBackupExportModal.vue'
import ContainerCard from './ContainerCard.vue'
import ContainerInspectModal from './ContainerInspectModal.vue'
import ContainerLogsModal from './ContainerLogsModal.vue'
import ContainerRenameModal from './ContainerRenameModal.vue'
import ContainerStatsModal from './ContainerStatsModal.vue'
import ContainerTable from './ContainerTable.vue'
import ContainerTerminalModal from './ContainerTerminalModal.vue'
import ContainerViewToggle from './ContainerViewToggle.vue'
import DockerBulkSection from './DockerBulkSection.vue'
import DockerConfirmModal from './DockerConfirmModal.vue'
import DockerCreateEntry from './DockerCreateEntry.vue'
import DockerWorkSurface from './DockerWorkSurface.vue'
import { containerFilterOptions, useContainerView } from '../containerView'
import { useContainerBulk } from '../useContainerBulk'
import { useContainerList } from '../useContainerList'

const props = defineProps<{ runningTotal?: number; refreshToken?: number }>()
const emit = defineEmits<{ (e: 'changed'): void }>()

const {
  items: containers,
  total,
  hasMore,
  search,
  state: stateFilter,
  loading,
  loadingMore,
  error,
  reload,
  loadMore,
} = useContainerList()
const busyId = ref('')
const { view, setView } = useContainerView()

const {
  selected,
  running: bulkRunning,
  done: bulkDone,
  failed: bulkFailed,
  skipped: bulkSkipped,
  canceled: bulkCanceled,
  cancelRequested: bulkCancel,
  errors: bulkErrors,
  clear: clearSelection,
  run: bulkLifecycle,
} = useContainerBulk({ containers, reload, onChanged: () => emit('changed') })

const inspectVisible = ref(false)
const inspectTarget = ref<DockerContainer | null>(null)
const logsVisible = ref(false)
const logsTarget = ref<DockerContainer | null>(null)
const statsVisible = ref(false)
const statsTarget = ref<DockerContainer | null>(null)
const backupVisible = ref(false)
const backupTarget = ref<DockerContainer | null>(null)
const renameVisible = ref(false)
const renameTarget = ref<DockerContainer | null>(null)
const terminalVisible = ref(false)
const terminalTarget = ref<DockerContainer | null>(null)
const removeVisible = ref(false)
const removeTarget = ref<DockerContainer | null>(null)
const removeBusy = ref(false)
const removeError = ref('')

const filterOptions = containerFilterOptions
function isRunning(container: DockerContainer): boolean {
  return (
    container.state === 'running' ||
    container.state === 'restarting' ||
    container.state === 'paused'
  )
}

// Host-wide from index (status.containers_running); the fallback is page-only.
const pageRunningCount = computed(() => containers.value.filter(isRunning).length)
const runningCount = computed(() => props.runningTotal ?? pageRunningCount.value)
const runningScope = computed(() => (props.runningTotal === undefined ? '本页运行中' : '运行中'))
const busyName = computed(() => containers.value.find((c) => c.id === busyId.value)?.name ?? '')
const actionsLocked = computed(() => !!busyId.value)
const removeDescription = computed(() => {
  const name = removeTarget.value?.name ?? ''
  return `删除后容器 ${name} 及其可写层会消失；镜像和网络不会被删除，命名卷始终保留。` +
    '可在下方选择同时清理由 Docker 创建的匿名卷。请输入完整容器名确认。'
})

async function lifecycle(container: DockerContainer, action: 'start' | 'stop' | 'restart') {
  if (busyId.value) {
    toast.info(`正在操作 ${busyName.value || '其他容器'}，请等待完成后再试`)
    return
  }
  busyId.value = container.id
  try {
    await runContainerAction(container.id, action)
    const verb = action === 'start' ? '启动' : action === 'stop' ? '停止' : '重启'
    toast.success(`${verb} ${container.name} 成功`)
    await reload()
    emit('changed')
  } catch (e) {
    toast.error(`操作容器失败：${container.name}：${describeDockerError(e)}`)
  } finally {
    busyId.value = ''
  }
}

function resetFilters() {
  if (!search.value && stateFilter.value === 'all') {
    void reload()
    return
  }
  search.value = ''
  stateFilter.value = 'all'
}

// Every dialog opens the same way: remember the row, then show the dialog. One
// helper keeps the action keys readable and the target/visible pairs uniform.
function openDialog(
  target: Ref<DockerContainer | null>,
  visible: Ref<boolean>,
  container: DockerContainer,
) {
  target.value = container
  visible.value = true
}

function openRemove(container: DockerContainer) {
  removeTarget.value = container
  removeError.value = ''
  removeVisible.value = true
}

function onRenamed() {
  void reload().then(() => emit('changed'))
}

// Bulk cleanup moved to the tab-strip menu. The shell bumps the token after a
// prune, which is the same reload the removed toolbar entry did.
watch(
  () => props.refreshToken,
  () => {
    void reload().then(() => emit('changed'))
  },
)

function onAction(container: DockerContainer, key: string) {
  if (key === 'inspect') openDialog(inspectTarget, inspectVisible, container)
  else if (key === 'logs') openDialog(logsTarget, logsVisible, container)
  else if (key === 'stats') openDialog(statsTarget, statsVisible, container)
  else if (key === 'backup') openDialog(backupTarget, backupVisible, container)
  else if (key === 'rename') openDialog(renameTarget, renameVisible, container)
  else if (key === 'terminal') openDialog(terminalTarget, terminalVisible, container)
  else if (key === 'remove') openRemove(container)
  else if (key === 'start' || key === 'stop' || key === 'restart') void lifecycle(container, key)
}

async function submitRemove(force: boolean, typedValue: string, removeVolumes = false) {
  const target = removeTarget.value
  if (!target || removeBusy.value) return
  removeBusy.value = true
  removeError.value = ''
  try {
    await removeContainer(target.id, typedValue, force, removeVolumes)
    toast.success(`已删除容器 ${target.name}`)
    removeVisible.value = false
    removeTarget.value = null
    await reload()
    emit('changed')
  } catch (e) {
    // The confirmation dialog stays open and shows this inline; a toast would
    // repeat the same sentence.
    removeError.value = describeDockerError(e)
  } finally {
    removeBusy.value = false
  }
}
</script>

<template>
  <DockerWorkSurface>
    <Toolbar aria-label="容器工具栏">
      <template #start>
        <UiTag size="small" color="green">{{ `${runningScope} ${runningCount}` }}</UiTag>
      </template>
      <template #end>
        <UiInput
          v-model="search"
          allow-clear
          placeholder="搜索名称、镜像或 Compose"
          class="search"
        />
        <div class="filter-field" role="group" aria-label="状态筛选">
          <UiSelect v-model="stateFilter" :options="filterOptions" />
        </div>
        <ContainerViewToggle :model-value="view" @update:model-value="setView" />
        <DockerCreateEntry @created="() => { void reload(); emit('changed') }" />
        <UiButton :loading="loading" @click="reload">刷新</UiButton>
      </template>
    </Toolbar>

    <UiAlert v-if="error" type="error" title="读取容器列表失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="reload">重试</UiButton>
      </template>
    </UiAlert>

    <DockerBulkSection
      v-if="view === 'table'"
      :selected="selected.length"
      :done="bulkDone"
      :running="bulkRunning"
      :failed="bulkFailed"
      :skipped="bulkSkipped"
      :canceled="bulkCanceled"
      :errors="bulkErrors"
      @start="bulkLifecycle('start')"
      @stop="bulkLifecycle('stop')"
      @restart="bulkLifecycle('restart')"
      @cancel="bulkCancel = true"
      @clear="clearSelection"
      @dismiss-errors="bulkErrors = []"
    />

    <div v-if="view === 'table'" class="table-scroll">
      <ContainerTable
        v-model:selected-keys="selected"
        :containers="containers"
        :loading="loading"
        :busy-id="busyId"
        :busy-name="busyName"
        :actions-locked="actionsLocked"
        :filtered="Boolean(search.trim() || stateFilter !== 'all')"
        @action="onAction"
        @reset="resetFilters"
      />
    </div>

    <div v-else class="cards-scroll">
      <!-- The cards are blocks, so the placeholder is one block per cell in the
           real card grid, not a paragraph of text lines. -->
      <div v-if="loading && !containers.length" class="cards-loading container-grid">
        <UiSkeleton v-for="index in 6" :key="index" :animation="true">
          <UiSkeletonShape class="card-skeleton" />
        </UiSkeleton>
      </div>
      <div v-else-if="containers.length" class="container-grid">
        <ContainerCard
          v-for="container in containers"
          :key="container.id"
          :container="container"
          :busy="busyId === container.id"
          :busy-name="busyName"
          :actions-locked="actionsLocked"
          @action="onAction"
        />
      </div>
      <EmptyState
        v-else
        :kind="search.trim() || stateFilter !== 'all' ? 'filtered' : 'empty'"
        :title="
          search.trim() || stateFilter !== 'all' ? '没有匹配的容器' : '还没有容器'
        "
        :reason="
          search.trim() || stateFilter !== 'all'
            ? '当前搜索或状态筛选下没有容器。'
            : 'Docker daemon 可用，但本机还没有容器。'
        "
        :next="
          search.trim() || stateFilter !== 'all'
            ? '清除筛选后重新加载。'
            : '启动容器后刷新列表。'
        "
        :cta="search.trim() || stateFilter !== 'all' ? '清除筛选' : '刷新'"
        @action="resetFilters"
      />
    </div>

    <TableFooter :total="total" :shown="containers.length" displayed-only>
      <template #summary>
        <span class="hint">共 {{ total }} 个容器</span>
        <!-- Only meaningful while another page exists: with no next page the
             footer already says 共 N 个容器 and the ratio would repeat it. -->
        <span v-if="hasMore" class="hint">
          已加载 {{ containers.length }} / {{ total }} 个容器
        </span>
        <UiButton v-if="hasMore" size="small" :loading="loadingMore" @click="loadMore">
          加载更多
        </UiButton>
      </template>
    </TableFooter>
  </DockerWorkSurface>

  <ContainerInspectModal v-model:visible="inspectVisible" :container="inspectTarget" />
  <ContainerLogsModal v-model:visible="logsVisible" :container="logsTarget" />
  <ContainerStatsModal v-model:visible="statsVisible" :container="statsTarget" />
  <ContainerBackupExportModal v-model:visible="backupVisible" :container="backupTarget" />
  <ContainerRenameModal v-model:visible="renameVisible" :container="renameTarget" @renamed="onRenamed" />
  <ContainerTerminalModal v-model:visible="terminalVisible" :container="terminalTarget" />

  <DockerConfirmModal
    v-model:visible="removeVisible"
    title="删除容器"
    :expected="removeTarget?.name ?? ''"
    :description="removeDescription"
    confirm-label="删除容器"
    allow-force
    force-label="强制删除运行中的容器（force）"
    allow-volumes
    volumes-label="同时删除该容器的匿名卷（remove_volumes）"
    :busy="removeBusy"
    :error="removeError"
    @confirm="submitRemove"
  />
</template>

<style scoped>
.toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}
.search {
  width: var(--size-280);
}
.table-scroll,
.cards-scroll {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
  padding: var(--sp-4);
}
/* Card view must not claim "no containers" while the first page is still on
   the wire; the table view already shows its own spinner. */
.cards-loading {
  padding: var(--sp-16);
}

.card-skeleton {
  width: 100%;
  height: var(--size-200);
}

.container-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(250px, 1fr));
  gap: var(--sp-12);
}
.filter-field {
  flex: 0 0 132px;
  width: 132px;
  max-width: 100%;
}
@media (max-width: 720px) {
  .search,
  .filter-field {
    width: 100%;
  }
  .filter-field {
    flex: 1 1 100%;
  }
  .container-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
