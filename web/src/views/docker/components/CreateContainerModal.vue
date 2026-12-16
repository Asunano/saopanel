<script setup lang="ts">
// The create dialog shell (P11). Two modes, one form mounted at a time: the
// right column is a v-if/v-else pair, so "单容器" and "Compose 项目" can never
// appear side by side. The left column only carries the mode choice, the
// default storage location and a short hint — no form fields.
//
// The shell owns the drafts so switching modes does not overwrite the other
// form's work, and it owns the footer verbs so save-only and save-and-start
// stay visibly distinct for Compose.
import { computed, reactive, ref, useId, watch } from 'vue'
import {
  createContainer,
  describeDockerError,
  getDockerComposeStorage,
  isDockerPermissionDenied,
  saveCompose,
} from '../../../api/docker'
import { UiAlert, UiButton, UiModal, UiTabPane, UiTabs, toast } from '../../../components/ui'
import { composeWarningNotice, resolveComposeProjectName } from '../composeDraft'
import ComposeCreateForm from './ComposeCreateForm.vue'
import SingleContainerForm from './SingleContainerForm.vue'

interface SingleDraft {
  image: string
  name: string
  ports: string
  env: string
  binds: string
  bindRoot: string
  restart: string
  cmd: string
  network: string
  memoryMiB: string
  cpuCores: string
}

// Shared with ComposeCreateForm; kept local so the shell does not depend on a
// component's exported types (script setup cannot export them).
interface ComposeDraft { project: string; projectDir: string; yaml: string; env: string; pull: boolean }

type CreateMode = 'single' | 'compose'
// Tab and panel ids are per instance (useId), so a second dialog can never
// answer to the same aria-controls / aria-labelledby pair. They are handed to
// UiTabs because the strip is Arco's while the one panel below is this shell's.
const uid = useId()
const tabId = (key: string) => `create-mode-tab-${uid}-${key}`
const panelId = () => `create-mode-panel-${uid}`

// P11 D1/D3 plan defaults. GET /compose/storage replaces them at open time so
// the preview follows the installed root; these two stay as the fallback and
// are what the source contract test pins.
const BINDS_ROOT = '/opt/saopanel/docker/binds'
const COMPOSE_ROOT = '/opt/saopanel/docker/compose'

const props = withDefaults(defineProps<{ visible: boolean; initialImage?: string }>(), { initialImage: '' })
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'created'): void }>()

const mode = ref<CreateMode>('single')
const busy = ref(false)
const error = ref('')
const denied = ref(false)
const singleValid = ref(false)
const composeValid = ref(false)
const singleForm = ref<InstanceType<typeof SingleContainerForm> | null>(null)
const bindRootBase = ref(BINDS_ROOT)
const composeRootBase = ref(COMPOSE_ROOT)
async function loadRoots() {
  try {
    const storage = await getDockerComposeStorage()
    if (storage.bind_root) bindRootBase.value = storage.bind_root.replace(/\/+$/, '')
    if (storage.compose_root) composeRootBase.value = storage.compose_root.replace(/\/+$/, '')
  } catch { /* The plan defaults stay; the agent still resolves the final path. */ }
}

function blankSingle(): SingleDraft {
  return {
    image: props.initialImage, name: '', ports: '', env: '', binds: '', bindRoot: '',
    restart: 'unless-stopped', cmd: '', network: '', memoryMiB: '', cpuCores: '',
  }
}
const blankCompose = (): ComposeDraft => ({ project: '', projectDir: '', yaml: '', env: '', pull: false })

const singleDraft = reactive<SingleDraft>(blankSingle())
const composeDraft = reactive<ComposeDraft>(blankCompose())

// A blank name still has a default root, but only the agent knows the generated
// sp-<12hex>; the preview says <container> instead of pretending to know it.
const defaultBindRoot = computed(() => `${bindRootBase.value}/${singleDraft.name.trim() || '<container>'}`)
// Empty field: YAML top-level name, else first service; placeholder only when neither.
const resolvedComposeProject = computed(() => resolveComposeProjectName(composeDraft))
const defaultComposeDir = computed(() => `${composeRootBase.value}/${resolvedComposeProject.value || '<project>'}`)
const defaultLocation = computed(() => (mode.value === 'single' ? defaultBindRoot.value : defaultComposeDir.value))
const modeHint = computed(() =>
  mode.value === 'single'
    ? '不填挂载时不会创建默认挂载；相对源落在数据根目录。绝对源仍按 www/data 白名单校验。'
    : '仅保存只写入 compose.yaml；保存并启动才会执行 docker compose up -d。')
const errorTitle = computed(() => (mode.value === 'compose' ? '保存 Compose 项目失败' : denied.value ? '创建失败：权限不足' : '创建失败'))
const canSubmitSingle = computed(() => singleValid.value && !busy.value)
const canSubmitCompose = computed(() => composeValid.value && !busy.value)
// A reactive const must not be the target of v-model: the compiled handler would
// assign to the const itself. Copy the child's complete draft instead.
const applySingle = (next: SingleDraft) => Object.assign(singleDraft, next)
const applyCompose = (next: ComposeDraft) => Object.assign(composeDraft, next)

function reset() {
  mode.value = 'single'
  error.value = ''
  denied.value = false
  singleValid.value = false
  composeValid.value = false
  Object.assign(singleDraft, blankSingle())
  Object.assign(composeDraft, blankCompose())
}

// Reset before the right column mounts, so the first paint already has the
// image the caller passed and none of the previous open's text.
watch(visible, (open) => {
  if (!open) { error.value = ''; return }
  reset()
  void loadRoots()
})

// Roving tabindex, the arrow keys, Home/End and the roles are UiTabs' now; the
// guard stays here because only the shell knows the request is in flight.
function setMode(next: CreateMode) {
  if (busy.value || mode.value === next) return
  // Both drafts live here, so the hidden form's input survives the switch even
  // though its DOM is unmounted.
  mode.value = next
  error.value = ''
  denied.value = false
}

function close() { if (!busy.value) visible.value = false }

async function submitSingle() {
  const request = singleForm.value?.buildRequest()
  if (!request || !canSubmitSingle.value) return
  busy.value = true
  error.value = ''
  denied.value = false
  try {
    const out = await createContainer(request)
    toast.success(`已创建并启动容器 ${out.name}`)
    visible.value = false
    emit('created')
  } catch (e) {
    // The dialog stays open and shows this inline; a toast would repeat it.
    denied.value = isDockerPermissionDenied(e)
    error.value = describeDockerError(e)
  } finally {
    busy.value = false
  }
}

async function submitCompose(up: boolean) {
  // Never an empty path segment: an empty field means "use the file's name".
  const project = resolvedComposeProject.value
  if (!project || !composeDraft.yaml.trim() || !canSubmitCompose.value) return
  busy.value = true
  error.value = ''
  denied.value = false
  const defaultDir = `${composeRootBase.value}/${project}`
  const projectDir = composeDraft.projectDir.trim()
  // Only fields the request really uses travel: the agent derives the default
  // directory, and a save-only call never pulls (the backend also ignores pull
  // when up is false, so sending it would just misdescribe the action).
  const opts: { projectDir?: string; pull?: boolean } = {}
  if (projectDir && projectDir !== defaultDir) opts.projectDir = projectDir
  if (up && composeDraft.pull) opts.pull = true
  try {
    const result = await saveCompose(project, composeDraft.yaml, up, composeDraft.env, opts)
    const started = result.started ?? up
    toast.success(
      started
        ? `已保存并启动 ${result.project}（${result.services.length} 个服务）`
        : `已保存 ${result.project}，未启动或重建容器`,
    )
    if (result.warnings?.length) toast.warning(composeWarningNotice(result.warnings))
    visible.value = false
    emit('created')
  } catch (e) {
    // A pull failure never runs up, so the dialog stays open with the YAML.
    error.value = describeDockerError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <!-- Arco closes by itself after `cancel` (Esc and the close icon both go through
       it), so @cancel="close" cannot hold a save open: the guard that keeps the
       YAML on screen when the request fails has to be on-before-cancel. -->
  <UiModal
    v-model:visible="visible"
    title="新建容器"
    :width="960"
    :mask-closable="false"
    :unmount-on-close="true"
    :on-before-cancel="() => !busy"
    @cancel="close"
  >
    <div class="create-shell">
      <aside class="mode-side" aria-label="创建方式">
        <!-- Arco 的竖排页签条。左栏除了页签还装着默认路径和提示，Arco 的竖排
             Tabs 自带右侧内容区、且页签列宽度由标题决定，装不下这个 240px 的
             左栏结构，所以只用它的页签（hide-content），右栏的面板仍归本组件，
             并把 id 交给 UiTabs 作为 aria-controls 的目标。上下（以及原来的左右）
             方向键、Home/End 和 roving tabindex 由 UiTabs 补齐；busy 时页签禁用。 -->
        <UiTabs
          :active-key="mode"
          direction="vertical"
          size="small"
          aria-label="创建方式"
          :tab-id="tabId"
          :panel-id="panelId"
          hide-content
          @update:active-key="(k) => setMode(k as CreateMode)"
        >
          <UiTabPane key="single" title="单容器" :disabled="busy" />
          <UiTabPane key="compose" title="Compose 项目" :disabled="busy" />
        </UiTabs>

        <div class="side-block">
          <span class="side-label">{{ mode === 'single' ? '默认数据根' : '默认项目目录' }}</span>
          <code class="path">{{ defaultLocation }}</code>
          <p class="hint">{{ modeHint }}</p>
        </div>

        <p class="hint">
          两种方式互斥：切换后右侧只保留当前表单，另一份草稿留在内存里，切回时不会丢。
        </p>
      </aside>

      <section class="mode-body">
        <!-- One panel for both modes: the alert and the form are swapped in
             place, so the panel keeps one id that both tabs control. -->
        <div :id="panelId()" role="tabpanel" :aria-labelledby="tabId(mode)">
          <UiAlert v-if="error" type="error" :title="errorTitle">{{ error }}</UiAlert>

          <!-- Exactly one form in the DOM: v-if / v-else, never two columns. -->
          <SingleContainerForm
            v-if="mode === 'single'"
            ref="singleForm"
            :model-value="singleDraft"
            :default-bind-root="defaultBindRoot"
            @update:model-value="applySingle"
            @valid="singleValid = $event"
          />
          <ComposeCreateForm
            v-else
            :draft="composeDraft"
            :default-project-dir="defaultComposeDir"
            :busy="busy"
            @update:draft="applyCompose"
            @valid="composeValid = $event"
          />
        </div>
      </section>
    </div>

    <template #footer>
      <div class="actions">
        <UiButton :disabled="busy" @click="close">取消</UiButton>
        <template v-if="mode === 'single'">
          <UiButton
            type="primary"
            :loading="busy"
            :disabled="!canSubmitSingle"
            @click="submitSingle"
          >
            创建并启动
          </UiButton>
        </template>
        <template v-else>
          <UiButton :disabled="!canSubmitCompose" @click="submitCompose(false)">
            仅保存
          </UiButton>
          <UiButton
            type="primary"
            :loading="busy"
            :disabled="!canSubmitCompose"
            @click="submitCompose(true)"
          >
            保存并启动
          </UiButton>
        </template>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.create-shell {
  display: grid;
  grid-template-columns: var(--size-240) minmax(0, 1fr);
  gap: var(--sp-24);
  align-items: start;
}

.mode-side {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
  min-width: 0;
}

.side-block {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.side-label {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.path {
  display: block;
  color: var(--color-text-1);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  word-break: break-all;
}

.mode-body {
  min-width: 0;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
}

@media (max-width: 760px) {
  .create-shell {
    grid-template-columns: minmax(0, 1fr);
    gap: var(--sp-16);
  }

  .actions > * {
    flex: 1 1 auto;
  }
}
</style>
