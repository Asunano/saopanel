<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  describeDockerError,
  removeContainer,
  runContainerAction,
  type DockerContainer,
} from '../../../api/docker'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiInput,
  UiSelect,
  toast,
} from '../../../components/ui'
import ContainerInspectModal from './ContainerInspectModal.vue'
import ContainerLogsModal from './ContainerLogsModal.vue'
import ContainerMoreModal from './ContainerMoreModal.vue'
import ContainerStatsModal from './ContainerStatsModal.vue'
import ContainerTable from './ContainerTable.vue'
import DockerConfirmModal from './DockerConfirmModal.vue'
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

function openInspect(container: DockerContainer) {
  moreVisible.value = false
  inspectTarget.value = container
  inspectVisible.value = true
}

function openLogs(container: DockerContainer) {
  logsTarget.value = container
  logsVisible.value = true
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
  <UiCard :bordered="false">
    <div class="toolbar">
      <div class="filters">
        <UiInput
          v-model="search"
          allow-clear
          placeholder="搜索名称、ID、镜像或 Compose（服务端）"
          class="search"
        />
        <div class="filter-field">
          <UiSelect v-model="stateFilter" :options="filterOptions" />
        </div>
      </div>
      <div class="actions">
        <span class="hint">
          已加载 {{ containers.length }} / {{ total }} 个容器 · 本页 {{ runningCount }} 个运行中
        </span>
        <UiButton :loading="loading" @click="reload">刷新</UiButton>
      </div>
    </div>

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

    <ContainerTable
      :containers="containers"
      :loading="loading"
      :busy-id="busyId"
      @inspect="openInspect"
      @logs="openLogs"
      @more="openMore"
      @lifecycle="lifecycle"
    />

    <div v-if="hasMore" class="more">
      <UiButton :loading="loadingMore" long @click="loadMore">
        加载更多（已显示 {{ containers.length }} / {{ total }}）
      </UiButton>
    </div>
  </UiCard>

  <ContainerMoreModal
    v-model:visible="moreVisible"
    :container="moreTarget"
    @inspect="openInspect"
    @stats="openStats"
    @restart="askRestart"
    @remove="openRemove"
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
.filters,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.toolbar {
  justify-content: space-between;
  margin-bottom: var(--sp-12);
}

.filters {
  flex: 1 1 360px;
}

.search {
  width: 280px;
}

.filter-field {
  flex: 0 0 132px;
  width: 132px;
  max-width: 100%;
}

.actions {
  justify-content: flex-end;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.more {
  display: flex;
  justify-content: center;
  margin-top: var(--sp-12);
}

@media (max-width: 720px) {
  .search,
  .filter-field {
    width: 100%;
  }

  .filter-field {
    flex: 1 1 100%;
  }
}
</style>
