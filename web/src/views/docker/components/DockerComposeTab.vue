<script setup lang="ts">
// The compose workspace shell (P10 T10). Left master list, right detail; the
// selected project is remembered in localStorage and falls back to the first
// row when it disappears. Docker actions stay here so the panes are presentational.
import { computed, onMounted, ref } from 'vue'
import {
  applyCompose,
  describeDockerError,
  getDockerComposeStorage,
  listComposeProjects,
  type DockerComposeProject,
  type DockerComposeStorage,
} from '../../../api/docker'
import { UiAlert, UiButton, UiEmpty, UiTag, toast } from '../../../components/ui'
import {
  loadComposeSelection,
  saveComposeSelection,
} from '../composeSelection'
import ComposeDetail from './ComposeDetail.vue'
import ComposeEditorModal from './ComposeEditorModal.vue'
import ComposeLogsModal from './ComposeLogsModal.vue'
import ComposeMasterList from './ComposeMasterList.vue'
import ComposeRemoveModal from './ComposeRemoveModal.vue'
import ComposeTemplateGallery from './ComposeTemplateGallery.vue'
import DockerNote from './DockerNote.vue'
import DockerWorkSurface from './DockerWorkSurface.vue'

const emit = defineEmits<{ (e: 'changed'): void }>()
const projects = ref<DockerComposeProject[]>([])
const loading = ref(false)
const error = ref('')
const search = ref('')
const storage = ref<DockerComposeStorage | null>(null)
const storageError = ref('')
const selectedName = ref(loadComposeSelection())
const mobileDetail = ref(false)
const applyBusy = ref('')

const editorVisible = ref(false)
const createTemplate = ref('')
const templateVisible = ref(false)
const logsVisible = ref(false)
const logsProject = ref('')
const removeVisible = ref(false)
const removeProject = ref('')

const selectedProject = computed(
  () => projects.value.find((project) => project.name === selectedName.value) ?? null,
)
const selectedSource = computed(() => {
  const source = selectedProject.value?.storage_source
  if (source === 'custom') return '自定义目录'
  if (source === 'default') return '默认目录'
  return ''
})
const selectedIsCustom = computed(() => selectedProject.value?.storage_source === 'custom')

async function loadStorage() {
  storageError.value = ''
  try {
    storage.value = await getDockerComposeStorage()
  } catch (e) {
    storageError.value = describeDockerError(e)
  }
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    projects.value = (await listComposeProjects()).projects ?? []
    const names = new Set(projects.value.map((project) => project.name))
    let next = selectedName.value
    if (!next || !names.has(next)) {
      const saved = loadComposeSelection()
      next = names.has(saved) ? saved : (projects.value[0]?.name ?? '')
    }
    selectedName.value = next
    if (next) saveComposeSelection(next)
  } catch (e) {
    error.value = describeDockerError(e)
  } finally {
    loading.value = false
  }
}

function selectProject(project: DockerComposeProject) {
  selectedName.value = project.name
  saveComposeSelection(project.name)
  mobileDetail.value = true
}

function openCreate() {
  createTemplate.value = ''
  editorVisible.value = true
}

function openTemplate(id: string) {
  createTemplate.value = id
  editorVisible.value = true
}

function openLogs() {
  if (!selectedProject.value) return
  logsProject.value = selectedProject.value.name
  logsVisible.value = true
}

function openRemove() {
  if (!selectedProject.value) return
  removeProject.value = selectedProject.value.name
  removeVisible.value = true
}

async function applySelected() {
  const project = selectedProject.value
  if (!project || applyBusy.value) return
  applyBusy.value = project.name
  try {
    await applyCompose(project.name)
    toast.success(`已应用 ${project.name} 的存储文件（up -d）`)
    await afterAction()
  } catch (e) {
    toast.error(`应用 Compose 文件失败：${describeDockerError(e)}`)
  } finally {
    applyBusy.value = ''
  }
}

async function afterAction() {
  await load()
  emit('changed')
}

onMounted(() => {
  void load()
  void loadStorage()
})
</script>

<template>
  <DockerWorkSurface>
    <DockerNote title="面板托管的项目与只识别的项目">
      <p>
        面板可以保存 compose 文件（可只保存）并应用 <code>up -d</code>（重建有变化的服务），
        也可以删除整个项目；带 <code>compose.project</code> 标签但不由面板托管的项目只能按成员启停。
      </p>
      <p v-if="storage">
        默认项目目录：<code>{{ storage.compose_root }}/&lt;项目名&gt;</code>；
        自定义项目使用项目详情中的实际目录，Docker data-root 在
        <code>{{ storage.data_root }}</code>。
      </p>
    </DockerNote>
    <UiAlert v-if="!storage && storageError" type="warning" title="未能读取 Compose 默认存储位置">
      {{ storageError }}
      <template #action>
        <UiButton size="small" @click="loadStorage">重试</UiButton>
      </template>
    </UiAlert>

    <div class="compose-split" :class="{ 'show-detail': mobileDetail }">
      <ComposeMasterList
        class="master-pane"
        :projects="projects"
        :selected="selectedName"
        :loading="loading"
        :error="error"
        :search="search"
        @update:search="search = $event"
        @select="selectProject"
        @create="openCreate"
        @templates="templateVisible = true"
        @refresh="load"
      />

      <div v-if="selectedProject" class="detail-pane">
        <p class="storage-line">
          <span class="storage-label">存储位置</span>
          <code>{{ selectedProject.working_dir || '未返回 working_dir' }}</code>
          <UiTag v-if="selectedSource" size="small" color="gray">{{ selectedSource }}</UiTag>
          <span v-if="selectedIsCustom && selectedProject.default_dir" class="hint">
            默认目录 {{ selectedProject.default_dir }}
          </span>
        </p>
        <UiAlert
          v-if="selectedProject.warnings?.length"
          type="warning"
          title="风险提示（不会阻止保存）"
        >
          <ul class="risk-list">
            <li v-for="item in selectedProject.warnings" :key="item">{{ item }}</li>
          </ul>
        </UiAlert>
        <ComposeDetail
          class="detail-body"
          :project="selectedProject"
          :apply-busy="applyBusy === selectedProject.name"
          @changed="afterAction"
          @back="mobileDetail = false"
          @apply="applySelected"
          @logs="openLogs"
          @remove="openRemove"
        />
      </div>
      <UiEmpty v-else class="detail-pane" description="从左侧选择一个 Compose 项目">
        <p class="hint">还没有项目时，可以先新建项目，或从“编排模板”的示例片段开始。</p>
      </UiEmpty>
    </div>
  </DockerWorkSurface>

  <ComposeEditorModal
    v-model:visible="editorVisible"
    :project="null"
    :template-id="createTemplate"
    @saved="afterAction"
  />
  <ComposeTemplateGallery
    v-model:visible="templateVisible"
    @select="openTemplate"
  />
  <ComposeLogsModal v-model:visible="logsVisible" :project="logsProject" />
  <ComposeRemoveModal
    v-model:visible="removeVisible"
    :project="removeProject"
    @removed="afterAction"
  />
</template>

<style scoped>
.compose-split {
  display: grid;
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  grid-template-columns: minmax(var(--size-260), var(--size-320)) minmax(0, 1fr);
  gap: var(--sp-12);
}

.master-pane,
.detail-pane {
  min-width: 0;
  min-height: 0;
}

.detail-pane {
  display: flex;
  flex-direction: column;
}

.detail-body {
  flex: 1 1 auto;
  min-height: 0;
}

.storage-line {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.storage-label {
  flex: 0 0 auto;
}

.storage-line code {
  min-width: 0;
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.risk-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: 0;
  padding-left: var(--sp-16);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .compose-split {
    display: flex;
    flex-direction: column;
  }

  .compose-split .master-pane {
    display: flex;
    flex: 1 1 auto;
  }

  .compose-split .detail-pane {
    display: none;
  }

  .compose-split.show-detail .master-pane {
    display: none;
  }

  .compose-split.show-detail .detail-pane {
    display: flex;
    flex: 1 1 auto;
  }
}
</style>
