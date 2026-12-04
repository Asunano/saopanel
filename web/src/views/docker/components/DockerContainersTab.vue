<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  describeDockerError,
  removeContainer,
  runContainerAction,
  type DockerContainer,
} from '../../../api/docker'
import {
  EmptyState,
  StatusTag,
  TableFooter,
  Toolbar,
  UiAlert,
  UiButton,
  UiInput,
  UiSelect,
  toast,
} from '../../../components/ui'
import ContainerCard from './ContainerCard.vue'
import ContainerInspectModal from './ContainerInspectModal.vue'
import ContainerLogsModal from './ContainerLogsModal.vue'
import ContainerMoreModal from './ContainerMoreModal.vue'
import ContainerStatsModal from './ContainerStatsModal.vue'
import ContainerTable from './ContainerTable.vue'
import ContainerViewToggle from './ContainerViewToggle.vue'
import DockerConfirmModal from './DockerConfirmModal.vue'
import DockerCreateEntry from './DockerCreateEntry.vue'
import DockerWorkSurface from './DockerWorkSurface.vue'
import { useContainerList } from '../useContainerList'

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
const actionError = ref('')
const busyId = ref('')
const view = ref<'table' | 'cards'>(readView())

const moreVisible = ref(false)
const moreTarget = ref<DockerContainer | null>(null)
const inspectVisible = ref(false)
const inspectTarget = ref<DockerContainer | null>(null)
const logsVisible = ref(false)
const logsTarget = ref<DockerContainer | null>(null)
const statsVisible = ref(false)
const statsTarget = ref<DockerContainer | null>(null)
const removeVisible = ref(false)
const removeTarget = ref<DockerContainer | null>(null)
const removeBusy = ref(false)
const removeError = ref('')

const filterOptions = [
  { label: '全部状态', value: 'all' },
  { label: '运行中', value: 'running' },
  { label: '已停止', value: 'stopped' },
]

function readView(): 'table' | 'cards' {
  try {
    return window.localStorage.getItem('saopanel.docker.view') === 'cards' ? 'cards' : 'table'
  } catch {
    return 'table'
  }
}

function setView(next: 'table' | 'cards') {
  view.value = next
  try {
    window.localStorage.setItem('saopanel.docker.view', next)
  } catch {
    // A blocked storage API must not prevent switching views.
  }
}

function isRunning(container: DockerContainer): boolean {
  return (
    container.state === 'running' ||
    container.state === 'restarting' ||
    container.state === 'paused'
  )
}

const runningCount = computed(
  () => containers.value.filter((container) => isRunning(container)).length,
)

const removeDescription = computed(
  () =>
    `删除后容器 ${removeTarget.value?.name ?? ''} 及其可写层会消失；卷、镜像和网络不会被删除。` +
    '请输入完整容器名确认。',
)

async function lifecycle(container: DockerContainer, action: 'start' | 'stop' | 'restart') {
  if (busyId.value) return
  busyId.value = container.id
  actionError.value = ''
  try {
    await runContainerAction(container.id, action)
    const verb = action === 'start' ? '启动' : action === 'stop' ? '停止' : '重启'
    toast.success(`${verb} ${container.name} 成功`)
    await reload()
    emit('changed')
  } catch (e) {
    actionError.value = `${container.name}：${describeDockerError(e)}`
    toast.error(`操作容器失败：${describeDockerError(e)}`)
  } finally {
    busyId.value = ''
  }
}

function openMore(container: DockerContainer) {
  moreTarget.value = container
  moreVisible.value = true
}

function resetFilters() {
  if (!search.value && stateFilter.value === 'all') {
    void reload()
    return
  }
  search.value = ''
  stateFilter.value = 'all'
}

function openInspect(container: DockerContainer) {
  moreVisible.value = false
  inspectTarget.value = container
  inspectVisible.value = true
}

function openLogs(container: DockerContainer) {
  logsTarget.value = container
  logsVisible.value = true
}

function moreLogs(container: DockerContainer) {
  moreVisible.value = false
  openLogs(container)
}

function openStats(container: DockerContainer) {
  moreVisible.value = false
  statsTarget.value = container
  statsVisible.value = true
}

function openRemove(container: DockerContainer) {
  moreVisible.value = false
  removeTarget.value = container
  removeError.value = ''
  removeVisible.value = true
}

function askRestart(container: DockerContainer) {
  moreVisible.value = false
  void lifecycle(container, 'restart')
}

function moreLifecycle(container: DockerContainer, action: 'start' | 'stop') {
  moreVisible.value = false
  void lifecycle(container, action)
}

async function submitRemove(force: boolean, typedValue: string) {
  const target = removeTarget.value
  if (!target || removeBusy.value) return
  removeBusy.value = true
  removeError.value = ''
  try {
    await removeContainer(target.id, typedValue, force)
    toast.success(`已删除容器 ${target.name}`)
    removeVisible.value = false
    removeTarget.value = null
    await reload()
    emit('changed')
  } catch (e) {
    removeError.value = describeDockerError(e)
    toast.error(`删除容器失败：${describeDockerError(e)}`)
  } finally {
    removeBusy.value = false
  }
}

</script>

<template>
  <DockerWorkSurface>
    <Toolbar aria-label="容器工具栏">
      <template #start>
        <StatusTag tone="success" :text="`运行中 ${runningCount}`" dot />
        <span class="hint">已加载 {{ containers.length }} / {{ total }} 个容器</span>
      </template>
      <template #end>
        <UiInput
          v-model="search"
          allow-clear
          placeholder="搜索名称、镜像或 Compose"
          class="search"
        />
        <div class="filter-field">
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

    <UiAlert v-if="actionError" type="error" title="容器操作失败">
      {{ actionError }}
      <template #action>
        <UiButton size="small" @click="actionError = ''">关闭</UiButton>
      </template>
    </UiAlert>

    <div v-if="view === 'table'" class="table-scroll">
      <ContainerTable
        :containers="containers"
        :loading="loading"
        :busy-id="busyId"
        :filtered="Boolean(search.trim() || stateFilter !== 'all')"
        @inspect="openInspect"
        @logs="openLogs"
        @more="openMore"
        @lifecycle="lifecycle"
        @reset="resetFilters"
      />
    </div>

    <div v-else class="cards-scroll">
      <div v-if="containers.length" class="container-grid">
        <ContainerCard
          v-for="container in containers"
          :key="container.id"
          :container="container"
          :busy="busyId === container.id"
          @inspect="openInspect"
          @logs="openLogs"
          @more="openMore"
          @lifecycle="lifecycle"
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
        <UiButton v-if="hasMore" size="small" :loading="loadingMore" @click="loadMore">
          加载更多
        </UiButton>
      </template>
    </TableFooter>
  </DockerWorkSurface>

  <ContainerMoreModal
    v-model:visible="moreVisible"
    :container="moreTarget"
    @inspect="openInspect"
    @logs="moreLogs"
    @stats="openStats"
    @lifecycle="moreLifecycle"
    @restart="askRestart"
    @remove="openRemove"
    @renamed="() => { void reload(); emit('changed') }"
  />

  <ContainerInspectModal v-model:visible="inspectVisible" :container="inspectTarget" />
  <ContainerLogsModal v-model:visible="logsVisible" :container="logsTarget" />
  <ContainerStatsModal v-model:visible="statsVisible" :container="statsTarget" />

  <DockerConfirmModal
    v-model:visible="removeVisible"
    title="删除容器"
    :expected="removeTarget?.name ?? ''"
    :description="removeDescription"
    confirm-label="删除容器"
    allow-force
    force-label="强制删除运行中的容器（force）"
    :busy="removeBusy"
    :error="removeError"
    @confirm="submitRemove"
  />
</template>

<style scoped>
.toolbar,
.actions {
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
}

.cards-scroll {
  padding: var(--sp-4);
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

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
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
