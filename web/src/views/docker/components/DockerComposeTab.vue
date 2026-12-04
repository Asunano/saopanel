<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  composeAction,
  describeDockerError,
  listComposeProjects,
  type DockerComposeProject,
  type DockerComposeResult,
} from '../../../api/docker'
import {
  Toolbar,
  UiAlert,
  UiButton,
  UiEmpty,
  UiInput,
  UiTag,
  toast,
} from '../../../components/ui'
import { containerState } from '../format'
import ComposeEditorModal from './ComposeEditorModal.vue'
import ComposeLogsModal from './ComposeLogsModal.vue'
import ComposeRemoveModal from './ComposeRemoveModal.vue'
import DockerConfirmModal from './DockerConfirmModal.vue'
import DockerWorkSurface from './DockerWorkSurface.vue'

const emit = defineEmits<{ (e: 'changed'): void }>()
const projects = ref<DockerComposeProject[]>([])
const loading = ref(false)
const error = ref('')
const search = ref('')
const busyProject = ref('')
const lastResult = ref<DockerComposeResult | null>(null)

const editorVisible = ref(false)
const editorTarget = ref<DockerComposeProject | null>(null)
const logsVisible = ref(false)
const logsProject = ref('')
const removeVisible = ref(false)
const removeProject = ref('')

const confirmVisible = ref(false)
const confirmTarget = ref<DockerComposeProject | null>(null)
const confirmAction = ref<'up' | 'down'>('up')
const confirmError = ref('')

const filtered = computed(() => {
  const needle = search.value.trim().toLowerCase()
  if (!needle) return projects.value
  return projects.value.filter((project) =>
    [project.name, ...(project.services ?? []), ...(project.containers ?? []).map((c) => c.name)]
      .some((value) => value.toLowerCase().includes(needle)),
  )
})

const confirmDescription = computed(() => {
  const project = confirmTarget.value?.name ?? ''
  if (confirmAction.value === 'up') {
    return (
      `启动 Compose 项目 ${project} 内已停止的成员。不会创建、重建或删除任何容器，` +
      '也不会改动网络和卷；成员之间没有依赖顺序保证。请输入项目名确认。'
    )
  }
  return (
    `停止 Compose 项目 ${project} 内运行中的成员。不会删除容器、网络或卷，不会重建，` +
    '也没有依赖顺序保证。请输入项目名确认。'
  )
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    const result = await listComposeProjects()
    projects.value = result.projects ?? []
  } catch (e) {
    error.value = describeDockerError(e)
  } finally {
    loading.value = false
  }
}

function openConfirm(project: DockerComposeProject, action: 'up' | 'down') {
  confirmTarget.value = project
  confirmAction.value = action
  confirmError.value = ''
  confirmVisible.value = true
}

async function submitConfirm(_force: boolean, typedValue: string) {
  const project = confirmTarget.value
  if (!project || busyProject.value) return
  busyProject.value = project.name
  confirmError.value = ''
  try {
    const result = await composeAction(project.name, confirmAction.value, typedValue)
    lastResult.value = result
    const changed = (result.started?.length ?? 0) + (result.stopped?.length ?? 0)
    if (result.failed?.length) {
      toast.warning(`Compose 操作完成 ${changed} 个，失败 ${result.failed.length} 个`)
    } else {
      toast.success(`Compose 操作完成，共变更 ${changed} 个成员`)
    }
    confirmVisible.value = false
    confirmTarget.value = null
    await load()
    emit('changed')
  } catch (e) {
    confirmError.value = describeDockerError(e)
    toast.error(`Compose 操作失败：${describeDockerError(e)}`)
  } finally {
    busyProject.value = ''
  }
}

function resultText(result: DockerComposeResult): string {
  const parts: string[] = []
  if (result.started?.length) parts.push(`启动 ${result.started.join('、')}`)
  if (result.stopped?.length) parts.push(`停止 ${result.stopped.join('、')}`)
  if (result.failed?.length) parts.push(`失败 ${result.failed.join('、')}`)
  return parts.join('；') || '没有成员需要变更'
}

function openCreate() {
  editorTarget.value = null
  editorVisible.value = true
}

function openEdit(project: DockerComposeProject) {
  editorTarget.value = project
  editorVisible.value = true
}

function openLogs(project: DockerComposeProject) {
  logsProject.value = project.name
  logsVisible.value = true
}

function openRemove(project: DockerComposeProject) {
  removeProject.value = project.name
  removeVisible.value = true
}

onMounted(load)
</script>

<template>
  <DockerWorkSurface>
    <Toolbar aria-label="Compose 工具栏">
      <template #start>
        <span class="hint">{{ filtered.length }} 个项目已加载</span>
      </template>
      <template #end>
        <UiInput
          v-model="search"
          allow-clear
          placeholder="搜索项目、服务或容器"
          class="search"
        />
        <UiButton type="primary" @click="openCreate">新建项目</UiButton>
        <UiButton :loading="loading" @click="load">刷新</UiButton>
      </template>
    </Toolbar>

    <UiAlert type="info" title="面板托管的项目与只识别的项目">
      面板可以保存 compose 文件并 <code>up -d</code>（重建有变化的服务），也可以删除整个项目；
      带 <code>compose.project</code> 标签但不由面板托管的项目只能按成员启停。
    </UiAlert>

    <UiAlert v-if="error" type="error" title="读取 Compose 项目失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>

    <UiAlert
      v-if="lastResult"
      :type="lastResult.failed?.length ? 'warning' : 'success'"
      :title="`${lastResult.project} · ${lastResult.action}`"
      closable
      @close="lastResult = null"
    >
      {{ resultText(lastResult) }}
    </UiAlert>

    <div class="surface-scroll">
      <UiEmpty v-if="!loading && !error && !filtered.length" description="还没有 Compose 项目">
        <p class="hint">
          新建项目会保存一份 compose 文件并由 agent 启动；带 com.docker.compose.project
          标签的容器也会出现在这里。
        </p>
      </UiEmpty>

      <div v-else class="projects">
        <article v-for="project in filtered" :key="project.name" class="project">
        <div class="project-head">
          <div class="project-title">
            <div class="name-row">
              <strong class="mono">{{ project.name }}</strong>
              <UiTag :color="project.containers_stopped ? 'orange' : 'green'" size="small">
                {{ project.containers_running }}/{{ project.containers_total }} 运行
              </UiTag>
              <UiTag size="small" color="gray">{{ project.services.length }} 个服务</UiTag>
            </div>
            <span v-if="project.working_dir" class="hint mono">{{ project.working_dir }}</span>
            <div v-if="project.config_files?.length" class="tags">
              <UiTag v-for="file in project.config_files" :key="file" size="small" color="arcoblue">
                {{ file }}
              </UiTag>
            </div>
          </div>
          <div class="actions">
            <UiButton
              size="small"
              :loading="busyProject === project.name"
              :disabled="!!busyProject"
              @click="openConfirm(project, 'up')"
            >
              启动项目（up）
            </UiButton>
            <UiButton
              size="small"
              status="danger"
              :loading="busyProject === project.name"
              :disabled="!!busyProject"
              @click="openConfirm(project, 'down')"
            >
              停止项目（down）
            </UiButton>
            <template v-if="project.panel_managed">
              <UiButton size="small" @click="openEdit(project)">编辑文件</UiButton>
              <UiButton size="small" @click="openLogs(project)">日志</UiButton>
              <UiButton size="small" status="danger" @click="openRemove(project)">删除项目</UiButton>
            </template>
          </div>
        </div>

        <ul class="members">
          <li v-for="member in project.containers" :key="member.id" class="member">
            <UiTag :color="containerState(member.state).color" size="small">
              {{ containerState(member.state).label }}
            </UiTag>
            <span class="service">{{ member.service || '未标记服务' }}</span>
            <span class="mono">{{ member.name }}</span>
          </li>
        </ul>
        </article>
      </div>
    </div>
  </DockerWorkSurface>

  <ComposeEditorModal
    v-model:visible="editorVisible"
    :project="editorTarget"
    @saved="load(); emit('changed')"
  />

  <ComposeLogsModal v-model:visible="logsVisible" :project="logsProject" />

  <ComposeRemoveModal
    v-model:visible="removeVisible"
    :project="removeProject"
    @removed="load(); emit('changed')"
  />

  <DockerConfirmModal
    v-model:visible="confirmVisible"
    :title="confirmAction === 'up' ? '启动 Compose 项目' : '停止 Compose 项目'"
    :expected="confirmTarget?.name ?? ''"
    :description="confirmDescription"
    :confirm-label="confirmAction === 'up' ? '启动已停止成员' : '停止运行中成员'"
    :danger="confirmAction === 'down'"
    :busy="!!busyProject"
    :error="confirmError"
    @confirm="submitConfirm"
  />
</template>

<style scoped>
.project-head,
.project-title,
.name-row,
.actions,
.tags,
.members,
.member {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
}

.search {
  width: var(--size-300);
}

.projects {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.surface-scroll {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
}

.project {
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-1);
}

.project-head {
  align-items: flex-start;
  justify-content: space-between;
}

.project-title {
  min-width: 0;
  flex: 1 1 var(--size-420);
  flex-direction: column;
  gap: var(--sp-4);
}

.name-row,
.tags,
.members,
.member {
  align-items: center;
}

.actions {
  justify-content: flex-end;
}

.members {
  flex-direction: column;
  align-items: stretch;
  gap: var(--sp-4);
  margin: var(--sp-12) 0 0;
  padding: var(--sp-8) 0 0;
  border-top: 1px solid var(--color-border-1);
  list-style: none;
}

.member {
  padding: var(--sp-4) 0;
}

.service {
  min-width: var(--size-120);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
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
  .search,
  .actions {
    width: 100%;
  }

  .actions {
    justify-content: flex-start;
  }
}
</style>
