<script setup lang="ts">
// P11-2: the reusable Compose form. It is a pure form: no UiModal, no footer,
// no save request. The create shell and the Compose editor both mount it, so
// the YAML/.env editor and its validation exist once.
//
// Props (the shell passes one of draft/modelValue; draft wins):
//   draft?:  { project, projectDir, yaml, env, pull }
//   modelValue?: same shape, kept for the task's v-model contract
//   defaultProjectDir?: string  // shell's /docker/compose/<project> preview
//   busy?: boolean              // save/up in flight; disables inputs
//   editableProjectName?: boolean // edit mode passes false
//   dirEditable?: boolean       // edit mode passes false (directory is fixed)
//   loading?: boolean           // existing file read in flight
//   error?: string; errorTitle?: string
//   templateId?: string; showTemplate?: boolean
//
// Emits:
//   update:draft / update:modelValue — one complete draft on every field edit
//   valid — the local pre-save validation result (true/false)
//
// Exposed for the shell footer:
//   canSubmit, formValid, validate(), projectError, yamlError, dirError,
//   isCustomDir, effectiveProjectDir.
import { computed, ref, useId, watch } from 'vue'
import {
  UiAlert,
  UiCheckbox,
  UiForm,
  UiFormItem,
  UiInput,
  UiSelect,
  UiTabPane,
  UiTabs,
  UiTextarea,
} from '../../../components/ui'
import {
  composeDraftProblems,
  draftIsValid,
  projectNameSourceLabel,
  resolveComposeProject,
  type ComposeDraft,
} from '../composeDraft'
import ComposeYamlPreview from './ComposeYamlPreview.vue'
import { COMPOSE_TEMPLATES } from '../composeTemplates'

const props = withDefaults(
  defineProps<{
    draft?: ComposeDraft
    modelValue?: ComposeDraft
    defaultProjectDir?: string
    busy?: boolean
    editableProjectName?: boolean
    dirEditable?: boolean
    loading?: boolean
    error?: string
    errorTitle?: string
    templateId?: string
    showTemplate?: boolean
  }>(),
  {
    defaultProjectDir: '',
    busy: false,
    editableProjectName: true,
    dirEditable: true,
    loading: false,
    error: '',
    errorTitle: '保存失败',
    templateId: '',
    showTemplate: false,
  },
)

const emit = defineEmits<{
  (e: 'update:draft', value: ComposeDraft): void
  (e: 'update:modelValue', value: ComposeDraft): void
  (e: 'valid', value: boolean): void
}>()

const empty: ComposeDraft = { project: '', projectDir: '', yaml: '', env: '', pull: false }
const current = computed<ComposeDraft>(() => props.draft ?? props.modelValue ?? empty)
// The strip is Arco's own (UiTabs adds the roles, the roving tabindex and the
// arrow/Home/End keys); the state stays here because applyTemplate switches to
// the YAML tab from the script.
const activeTab = ref<'yaml' | 'env'>('yaml')
// Two shells mount this form and a keyboard user can open both, so every id is
// per instance: a shared one would point the second form at the first one's DOM.
const uid = useId()
const fieldId = (name: string) => `${name}-${uid}`
const selectedTemplate = ref(props.templateId)
const touched = ref({ project: false, yaml: false, dir: false })
// The checkbox is UI state; the path itself always lives in the parent draft.
// A draft that already differs from the default opens as a custom directory,
// which is what an edit of a custom project needs.
const customDir = ref(
  !!props.defaultProjectDir && !!current.value.projectDir && current.value.projectDir !== props.defaultProjectDir,
)

const disabled = computed(() => props.busy || props.loading)
const problems = computed(() => composeDraftProblems(current.value, props.defaultProjectDir))
// The field may stay empty: the YAML's top-level `name:`, else its first
// service, names the project; the resolved name is previewed, never guessed.
const resolvedProject = computed(() => resolveComposeProject(current.value))
const projectError = computed(() => problems.value.project)
const yamlError = computed(() => problems.value.yaml)
const dirError = computed(() => problems.value.projectDir)
const formValid = computed(() => draftIsValid(problems.value))
const canSubmit = computed(() => formValid.value && !disabled.value)
// Empty + inferable = no error; no name, or a bad inferred one, shows at once
// when there is YAML to blame (otherwise on touch): the file did it, not input.
const showProjectError = computed(
  () => !!projectError.value && (touched.value.project || !!resolvedProject.value.name || !!current.value.yaml.trim() || !!current.value.project.trim()),
)
const showYamlError = computed(() => !!yamlError.value && (touched.value.yaml || !!current.value.yaml))
const showDirError = computed(() => !!dirError.value && (touched.value.dir || !!current.value.projectDir))
// A path that differs from the shell's default is custom even when the local
// checkbox was initialised before the parent loaded it (the edit dialog seeds
// an empty draft, then fills working_dir from the agent). Using only the local
// checkbox would preview relative binds under the default directory for a
// project that actually lives elsewhere.
const isCustomDir = computed(
  () => customDir.value || (!!props.defaultProjectDir && !!current.value.projectDir && current.value.projectDir !== props.defaultProjectDir),
)
const effectiveProjectDir = computed(() => {
  if (isCustomDir.value && current.value.projectDir) return current.value.projectDir
  return props.defaultProjectDir || current.value.projectDir
})
const templateOptions = computed(() => [
  { label: '不使用模板', value: '' },
  ...COMPOSE_TEMPLATES.map((item) => ({ label: item.name, value: item.id })),
])

watch(
  () => props.defaultProjectDir,
  (dir, previous) => {
    if (!dir) return
    // A checked custom box must not freeze the shell's placeholder path
    // (`.../<project>`): while the field still equals the previous default,
    // follow the new default. Once the operator types a real custom path it
    // differs from previous and is left alone.
    const followsDefault = !customDir.value || !current.value.projectDir || current.value.projectDir === previous
    if (followsDefault && current.value.projectDir !== dir) updateDraft({ projectDir: dir })
  },
  { immediate: true },
)
watch(() => props.templateId, (id) => { selectedTemplate.value = id })
watch(formValid, (value) => emit('valid', value), { immediate: true })

function updateDraft(patch: Partial<ComposeDraft>) {
  const next = { ...current.value, ...patch }
  emit('update:draft', next)
  emit('update:modelValue', next)
}

function setField<K extends keyof ComposeDraft>(key: K, value: ComposeDraft[K]) {
  updateDraft({ [key]: value } as Pick<ComposeDraft, K>)
}

function setCustom(checked: boolean) {
  customDir.value = checked
  touched.value.dir = true
  if (!checked && props.defaultProjectDir && current.value.projectDir !== props.defaultProjectDir) updateDraft({ projectDir: props.defaultProjectDir })
}

function applyTemplate(id: string) {
  selectedTemplate.value = id
  const template = COMPOSE_TEMPLATES.find((item) => item.id === id)
  if (!template) return
  updateDraft({ yaml: template.yaml })
  activeTab.value = 'yaml'
}

function validate(): boolean {
  touched.value = { project: true, yaml: true, dir: true }
  return formValid.value
}

defineExpose({
  canSubmit,
  formValid,
  validate,
  projectError,
  yamlError,
  dirError,
  isCustomDir,
  effectiveProjectDir,
})
</script>

<template>
  <UiAlert v-if="error" type="error" :title="errorTitle" role="alert">{{ error }}</UiAlert>

  <UiForm :model="current" layout="vertical" class="compose-form" aria-label="Compose 项目表单">
    <UiFormItem
      label="项目名（同时是 compose project 名；可留空）"
      :validate-status="showProjectError ? 'error' : undefined"
    >
      <UiInput
        :id="fieldId('compose-project')"
        :model-value="current.project"
        placeholder="例如 halo；留空则用 compose.yaml 顶层 name"
        :disabled="disabled || !editableProjectName"
        autocomplete="off"
        @update:model-value="setField('project', $event)"
        @blur="touched.project = true"
      />
      <template #extra>
        <span v-if="showProjectError" class="field-error">{{ projectError }}</span>
        <span v-else-if="!current.project.trim() && resolvedProject.name" class="hint resolved">
          将使用：<code>{{ resolvedProject.name }}</code>（来自{{ projectNameSourceLabel(resolvedProject.source) }}）
        </span>
        <span class="hint">留空则使用 compose.yaml 顶层 name；无 name 用首个 service。填写时按输入。1–64 位，以小写字母或数字开头，仅可含小写字母、数字、_、-（Docker Compose 的要求）；文件夹直接使用项目名。</span>
      </template>
    </UiFormItem>

    <UiFormItem label="项目目录">
      <div class="dir-default">
        <span class="dir-label">默认</span>
        <code>{{ defaultProjectDir || '保存时由 agent 按安装根计算' }}</code>
      </div>
      <div v-if="!dirEditable && current.projectDir" class="dir-default">
        <span class="dir-label">实际</span>
        <code>{{ current.projectDir }}</code>
      </div>
      <UiCheckbox
        v-if="dirEditable"
        :model-value="customDir"
        :disabled="disabled"
        @update:model-value="(v) => setCustom(Boolean(v))"
      >
        自定义项目目录（必须是绝对路径；已有的 compose.yaml 不会被覆盖）
      </UiCheckbox>
      <UiInput
        v-if="dirEditable && customDir"
        :model-value="current.projectDir"
        :placeholder="defaultProjectDir || '/srv/compose/halo'"
        :disabled="disabled"
        autocomplete="off"
        aria-label="自定义项目目录"
        @update:model-value="setField('projectDir', $event)"
        @blur="touched.dir = true"
      />
      <template #extra>
        <span v-if="showDirError" class="field-error">{{ dirError }}</span>
        <span v-else-if="!dirEditable" class="hint">
          编辑已有项目时目录固定；要换目录请删除项目后按新目录重建。
        </span>
        <span v-else-if="customDir" class="hint">
          留空或与默认目录相同表示使用默认位置；自定义目录会持久化到节点，重启后列表仍能定位。
        </span>
      </template>
    </UiFormItem>

    <UiFormItem v-if="showTemplate" label="编排模板（示例片段）">
      <UiSelect
        :model-value="selectedTemplate"
        :options="templateOptions"
        :disabled="disabled"
        @change="(v) => applyTemplate(String(v))"
      />
      <template #extra>
        <span class="hint">模板只是预填文本，保存仍受同一 compose 校验；不是“一键安装应用”。</span>
      </template>
    </UiFormItem>

    <!-- Arco 的页签条。role/aria、roving tabindex 和方向键由 UiTabs 补齐；
         两个面板仍是 v-if，所以任一时刻只有当前页签的内容在 DOM 里，
         与手写页签条时的行为一致。 -->
    <UiTabs v-model:active-key="activeTab" size="small" aria-label="Compose 文件">
      <UiTabPane key="yaml" title="配置文件">
        <div v-if="activeTab === 'yaml'" class="field">
          <label class="field-label" :for="fieldId('compose-yaml')">compose.yaml</label>
          <UiTextarea
            :id="fieldId('compose-yaml')"
            :model-value="current.yaml"
            class="yaml"
            :auto-size="{ minRows: 10, maxRows: 20 }"
            spellcheck="false"
            :disabled="disabled"
            @update:model-value="setField('yaml', $event)"
            @blur="touched.yaml = true"
          />
          <span v-if="showYamlError" class="field-error">{{ yamlError }}</span>
          <span v-else class="hint">YAML 由 agent 校验；风险配置只提示、不会阻止保存，下面只是本地预览。</span>
        </div>
      </UiTabPane>
      <UiTabPane key="env" title=".env">
        <div v-if="activeTab === 'env'" class="field">
          <label class="field-label" :for="fieldId('compose-env')">
            .env（可能含密码；权限 0600，保存前一份为 .env.bak）
          </label>
          <UiTextarea
            :id="fieldId('compose-env')"
            :model-value="current.env"
            class="yaml"
            :auto-size="{ minRows: 10, maxRows: 20 }"
            spellcheck="false"
            placeholder="DB_PASSWORD=change-me"
            :disabled="disabled"
            @update:model-value="setField('env', $event)"
          />
          <span class="hint">留空表示保留现有 .env；每行必须是 KEY=VALUE 或注释，最多 64 KiB。</span>
        </div>
      </UiTabPane>
    </UiTabs>

    <ComposeYamlPreview
      v-if="current.yaml.trim()"
      :yaml="current.yaml"
      :project-dir="effectiveProjectDir"
    />

    <UiCheckbox
      :model-value="current.pull"
      :disabled="disabled"
      @update:model-value="(v) => setField('pull', Boolean(v))"
    >
      启动前 pull（先执行 compose pull；pull 失败不会执行 up）
    </UiCheckbox>
  </UiForm>
</template>

<style scoped>
.compose-form {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-12);
}

.field {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.field-label {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.yaml :deep(textarea) {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.dir-default {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.dir-label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.dir-default code {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.field-error {
  color: rgb(var(--danger-6));
  font-size: var(--fs-hint);
}
</style>
