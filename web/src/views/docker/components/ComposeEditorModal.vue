<script setup lang="ts">
// Create or edit one compose file. P11 splits the editable surface into
// ComposeCreateForm: the modal keeps the save verbs and the existing
// template/.env behaviour, while the form owns the fields and local preview.
// The agent still parses the YAML; risky settings (privileged, host network,
// docker.sock…) are accepted and returned as warnings, not refusals.
import { computed, ref, watch } from 'vue'
import {
  describeDockerError,
  getComposeFile,
  getDockerComposeStorage,
  saveCompose,
  type DockerComposeProject,
} from '../../../api/docker'
import { UiAlert, UiButton, UiModal, UiTypedConfirm, toast } from '../../../components/ui'
import {
  composeDraftProblems,
  composeWarningNotice,
  draftIsValid,
  resolveComposeProjectName,
  type ComposeDraft,
} from '../composeDraft'
import { COMPOSE_TEMPLATES } from '../composeTemplates'
import ComposeCreateForm from './ComposeCreateForm.vue'

const props = defineProps<{
  visible: boolean
  project: DockerComposeProject | null
  templateId?: string
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'saved'): void
}>()

const empty = (): ComposeDraft => ({ project: '', projectDir: '', yaml: '', env: '', pull: false })
const draft = ref<ComposeDraft>(empty())
// The draft as it was loaded: closing compares against it, so an untouched
// editor (or one that could not be read) never asks before it closes.
const loaded = ref<ComposeDraft>(empty())
const discardOpen = ref(false)
const DISCARD_CONFIRM = '放弃修改'
const storageRoot = ref('')
const storageLoading = ref(false)
const loading = ref(false)
const busy = ref(false)
const error = ref('')
// A failed read of an existing file must not fall back to the template: saving
// that would overwrite the project with nginx and (with up) start it. Keep Save
// disabled until the operator retries the read successfully.
const loadFailed = ref(false)

const editing = computed(() => !!props.project)
const title = computed(() => (editing.value ? `编辑 ${props.project?.name}` : '新建 Compose 项目'))
const errorTitle = computed(() => (loadFailed.value ? '读取 Compose 文件失败' : '保存失败'))
const problems = computed(() => composeDraftProblems(draft.value, defaultProjectDir.value))
const dirty = computed(() => JSON.stringify(draft.value) !== JSON.stringify(loaded.value))
const canSave = computed(
  () =>
    !loadFailed.value &&
    !busy.value &&
    !loading.value &&
    draftIsValid(problems.value),
)
const defaultProjectDir = computed(() => {
  const project = props.project
  if (!editing.value) {
    // Empty project field: the file's top-level name, else the first service.
    const name = resolveComposeProjectName(draft.value)
    return name && storageRoot.value ? `${storageRoot.value.replace(/\/+$/, '')}/${name}` : ''
  }
  if (!project) return ''
  if (project.default_dir) return project.default_dir
  // Older agents do not answer default_dir. A default-managed project's
  // working_dir is its default; a custom one must not be overwritten by it.
  if (project.storage_source === 'custom') return ''
  return project.working_dir ?? ''
})

const TEMPLATE = `services:
  web:
    image: nginx:alpine
    ports:
      - "8080:80"
    restart: unless-stopped
`

watch(
  () => props.visible,
  (open) => {
    if (!open) return
    error.value = ''
    void load()
  },
)

async function loadStorage() {
  if (storageRoot.value || storageLoading.value) return
  storageLoading.value = true
  try {
    storageRoot.value = (await getDockerComposeStorage()).compose_root ?? ''
  } catch {
    // The directory display is informative; a failure must not block editing.
    storageRoot.value = ''
  } finally {
    storageLoading.value = false
  }
}

async function load() {
  loadFailed.value = false
  error.value = ''
  if (!props.project) {
    const template = COMPOSE_TEMPLATES.find((item) => item.id === props.templateId)
    draft.value = {
      ...empty(),
      yaml: template?.yaml ?? TEMPLATE,
    }
    loaded.value = { ...draft.value }
    void loadStorage()
    return
  }
  // Seed an empty document, not the template: if the read fails, the editor
  // visibly has nothing to save instead of looking like a valid new project.
  draft.value = {
    ...empty(),
    project: props.project.name,
    projectDir: props.project.working_dir ?? '',
  }
  void loadStorage()
  loading.value = true
  try {
    const file = await getComposeFile(props.project.name)
    draft.value = { ...draft.value, yaml: file.content, env: file.env ?? '' }
  } catch (e) {
    loadFailed.value = true
    error.value = describeDockerError(e)
  } finally {
    loading.value = false
    loaded.value = { ...draft.value }
  }
}

// Closing with unsaved YAML asks once: Esc, the mask and 取消 all come here.
function requestClose() {
  if (busy.value) return
  if (!dirty.value) {
    emit('update:visible', false)
    return
  }
  discardOpen.value = true
}

function discard() {
  discardOpen.value = false
  emit('update:visible', false)
}

async function submit(start: boolean) {
  if (!canSave.value) return
  busy.value = true
  error.value = ''
  try {
    const projectDir = draft.value.projectDir.trim()
    const opts: { projectDir?: string; pull?: boolean } = {}
    // The editor cannot move an existing project; only creation carries a custom
    // directory. The persisted mapping already locates the edit target.
    if (!editing.value && projectDir && projectDir !== defaultProjectDir.value) {
      opts.projectDir = projectDir
    }
    if (start && draft.value.pull) opts.pull = true
    const result = await saveCompose(
      resolveComposeProjectName(draft.value),
      draft.value.yaml,
      start,
      draft.value.env,
      opts,
    )
    // The response, not the clicked button, owns the truth: a save-only call
    // must never claim the project was started, and a save+up call must never
    // claim it was not.
    const started = result.started ?? start
    toast.success(
      started
        ? `已保存并启动 ${result.project}（${result.services.length} 个服务）`
        : `已保存 ${result.project}，未启动或重建容器；可在列表点“应用文件（启动）”`,
    )
    if (result.warnings?.length) toast.warning(composeWarningNotice(result.warnings))
    emit('update:visible', false)
    emit('saved')
  } catch (e) {
    error.value = describeDockerError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="title"
    :width="760"
    :busy="busy"
    @cancel="requestClose"
  >
    <UiAlert type="info" title="面板保存并托管这份 compose 文件">
      文件写到面板目录下（0600），由 agent 运行 <code>docker compose up -d</code>。
      privileged、network_mode/pid/ipc/userns_mode=host、cap_add、devices、挂载 docker.sock
      与绝对路径 bind 不会阻止保存；它们会提高容器对宿主的权限，保存后请留意风险提示。
    </UiAlert>

    <ComposeCreateForm
      :draft="draft"
      :default-project-dir="defaultProjectDir"
      :busy="busy"
      :loading="loading"
      :error="error"
      :error-title="errorTitle"
      :editable-project-name="!editing"
      :dir-editable="!editing"
      :template-id="templateId"
      :show-template="!editing"
      @update:draft="draft = $event"
    />

    <p class="hint">
      “仅保存”只写入文件，不会运行 <code>up -d</code>；“保存并启动”会按新文件重建有变化的服务。
      保存不会删除已有容器。
    </p>
    <p v-if="editing && problems.project" class="hint error">
      这个项目的名字不符合 Docker Compose 的规则，agent 会拒绝保存（启动也会被 CLI 拒绝）；
      请删除项目后用新名字重建。
    </p>
    <p v-if="loadFailed" class="hint error">
      当前文件没有读出来，保存已禁用；点“取消”后重新打开或先修复读取错误，避免用模板覆盖现有文件。
    </p>

    <template #footer>
      <div class="actions">
        <UiButton :disabled="busy" @click="requestClose">取消</UiButton>
        <UiButton :disabled="!canSave" @click="submit(false)">仅保存（不启动）</UiButton>
        <UiButton type="primary" :loading="busy" :disabled="!canSave" @click="submit(true)">
          保存并启动（up -d）
        </UiButton>
      </div>
    </template>
  </UiModal>

  <UiTypedConfirm
    v-model:visible="discardOpen"
    title="放弃未保存的修改"
    :expected="DISCARD_CONFIRM"
    description="编辑器里有未保存的 compose.yaml / .env 修改，关闭后这些修改会丢失。请输入“放弃修改”确认关闭。"
    confirm-label="放弃修改"
    danger
    @confirm="discard"
  />
</template>

<style scoped>
.hint {
  margin: var(--sp-8) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.error {
  color: rgb(var(--danger-6));
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}
</style>
