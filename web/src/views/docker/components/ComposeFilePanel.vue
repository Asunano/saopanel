<script setup lang="ts">
// The inline compose file editor (P10 T10). Both files are visible as tabs,
// the YAML gets a line-number gutter, and the two save verbs stay distinct:
// save-only never runs `compose up`, save-and-start does.
import { computed, ref, useId, watch } from 'vue'
import {
  describeDockerError,
  getComposeFile,
  saveCompose,
  type DockerComposeProject,
} from '../../../api/docker'
import { UiAlert, UiButton, UiCard, UiTabPane, UiTabs, UiTag, toast } from '../../../components/ui'
import { composeWarningNotice, projectNameProblem } from '../composeDraft'

const props = defineProps<{ project: DockerComposeProject | null }>()
const emit = defineEmits<{ (e: 'saved'): void }>()

const yaml = ref('')
const env = ref('')
const activeTab = ref<'yaml' | 'env'>('yaml')
// Tab and panel ids are per instance (useId), so a second panel on the page can
// never answer to the same aria-controls / aria-labelledby pair. Both are handed
// to UiTabs: the strip is Arco's, but the ids stay this component's because the
// one editor panel below belongs to it, not to Arco's own pane.
const uid = useId()
const tabId = (key: string) => `compose-file-tab-${uid}-${key}`
const panelId = () => `compose-file-panel-${uid}`
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const loadFailed = ref(false)
const gutter = ref<HTMLElement | null>(null)

const editable = computed(() => !!props.project?.panel_managed)
// A project whose name the CLI refuses can never be started, and the agent
// rejects the save too: say it here instead of letting the buttons fail.
const nameProblem = computed(() =>
  editable.value ? projectNameProblem(props.project?.name ?? '') : '',
)
const activeValue = computed({
  get: () => (activeTab.value === 'yaml' ? yaml.value : env.value),
  set: (value: string) => {
    if (activeTab.value === 'yaml') yaml.value = value
    else env.value = value
  },
})
const lineCount = computed(() => Math.max(1, activeValue.value.split('\n').length))
const canSave = computed(
  () =>
    editable.value &&
    !loadFailed.value &&
    !nameProblem.value &&
    !!yaml.value.trim() &&
    !busy.value &&
    !loading.value,
)

async function load() {
  if (!props.project) return
  error.value = ''
  loadFailed.value = false
  yaml.value = ''
  env.value = ''
  activeTab.value = 'yaml'
  if (!props.project.panel_managed) return
  loading.value = true
  try {
    const file = await getComposeFile(props.project.name)
    yaml.value = file.content
    env.value = file.env ?? ''
  } catch (e) {
    loadFailed.value = true
    error.value = describeDockerError(e)
  } finally {
    loading.value = false
  }
}

async function submit(start: boolean) {
  if (!props.project || !canSave.value) return
  busy.value = true
  error.value = ''
  try {
    const result = await saveCompose(props.project.name, yaml.value, start, env.value)
    const started = result.started ?? start
    toast.success(
      started
        ? `已保存并启动 ${result.project}（${result.services.length} 个服务）`
        : `已保存 ${result.project}，未启动或重建容器`,
    )
    if (result.warnings?.length) toast.warning(composeWarningNotice(result.warnings))
    emit('saved')
    await load()
  } catch (e) {
    // The inline alert is the single surface: the panel stays open on failure.
    error.value = describeDockerError(e)
  } finally {
    busy.value = false
  }
}

function syncScroll(event: Event) {
  const target = event.target as HTMLElement
  if (gutter.value) gutter.value.scrollTop = target.scrollTop
}

// Roving tabindex, the arrow keys, Home/End and the roles are UiTabs' now; the
// strip is Arco's own tab nav.
watch(() => props.project?.name, load, { immediate: true })
</script>

<template>
  <UiCard class="file-panel" role="group" aria-labelledby="compose-file-title">
    <div class="file-body">
    <header class="bar">
      <h3 id="compose-file-title">配置文件</h3>
      <UiTag v-if="project?.config_files?.length" size="small" color="gray">
        {{ project.config_files[0] }}
      </UiTag>
      <span class="spacer" />
      <!-- Arco 的页签条。两个页签共用下面那一块编辑区（编辑器、提示和保存按钮
           只按当前页签换内容），Arco 自带的面板区装不下这种“一个面板、两个
           页签”的结构，所以关掉它，由本组件的 tabpanel 继续担任面板，
           并在 editable 时把它的 id 交给 UiTabs 作为 aria-controls 的目标。 -->
      <UiTabs
        v-if="editable"
        :active-key="activeTab"
        size="small"
        aria-label="Compose 文件"
        :tab-id="tabId"
        :panel-id="editable ? panelId : undefined"
        hide-content
        @update:active-key="(k) => (activeTab = k as 'env' | 'yaml')"
      >
        <UiTabPane key="yaml" title="配置文件" />
        <UiTabPane key="env" title=".env" />
      </UiTabs>
    </header>

    <UiAlert v-if="!editable" type="info" title="这个项目不由面板托管">
      面板只识别到 compose 标签，没有保存文件，因此这里不提供编辑。可在成员表里启停容器。
    </UiAlert>
    <template v-else>
      <UiAlert v-if="error" type="error" title="文件操作失败">{{ error }}</UiAlert>
      <UiAlert v-if="loadFailed" type="warning" title="保存已禁用">
        当前文件没有读出来，避免用空内容覆盖现有 compose 文件；修复读取错误后重试。
      </UiAlert>
      <UiAlert v-if="nameProblem" type="warning" title="项目名不符合 Docker Compose 的规则">
        {{ nameProblem }}。agent 会拒绝保存，启动也会被 CLI 拒绝；请删除项目后用新名字重建。
      </UiAlert>

      <!-- One panel for both tabs: the editor, its hint and the save verbs are
           swapped in place, so the panel keeps one id that both tabs control and
           aria-labelledby names whichever tab is selected. -->
      <div
        :id="panelId()"
        class="file-panel-body"
        role="tabpanel"
        :aria-labelledby="tabId(activeTab)"
      >
        <div class="editor">
          <div ref="gutter" class="gutter" aria-hidden="true">
            <span v-for="line in lineCount" :key="line">{{ line }}</span>
          </div>
          <textarea
            v-model="activeValue"
            class="code"
            :aria-label="activeTab === 'yaml' ? 'docker-compose 文件内容' : '.env 文件内容'"
            :disabled="loading || busy"
            :spellcheck="false"
            :placeholder="activeTab === 'env' ? 'DB_PASSWORD=change-me' : ''"
            @scroll="syncScroll"
          />
        </div>

        <p class="hint">
          {{
            activeTab === 'yaml'
              ? '保存仍由 agent 校验；privileged、host 网络、docker.sock 与绝对路径 bind 只提示风险，不会阻止保存。'
              : '.env 可能含密码：权限 0600，保存前保留一份 .env.bak；留空表示保留现有内容，最多 64 KiB。'
          }}
        </p>

        <div class="actions">
          <UiButton :disabled="!canSave" @click="submit(false)">仅保存（不启动）</UiButton>
          <UiButton type="primary" :loading="busy" :disabled="!canSave" @click="submit(true)">
            保存并启动（up -d）
          </UiButton>
        </div>
      </div>
    </template>
    </div>
  </UiCard>
</template>

<style scoped>
.file-panel {
  flex: 0 0 auto;
}

.file-body {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.bar h3 {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.spacer {
  flex: 1 1 auto;
}

.actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

/* The tabpanel wrapper repeats .file-body's column so wrapping the three
   swapped blocks does not change their rhythm. */
.file-panel-body {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
}

.editor {
  display: flex;
  min-width: 0;
  max-height: var(--size-360);
  overflow: hidden;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-1);
}

.gutter {
  display: flex;
  flex: 0 0 var(--size-64);
  flex-direction: column;
  padding: var(--sp-8) var(--sp-4);
  overflow: hidden;
  border-right: 1px solid var(--color-border-1);
  color: var(--color-text-4);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  line-height: 1.5;
  text-align: right;
  user-select: none;
}

.code {
  flex: 1 1 auto;
  min-width: 0;
  min-height: var(--size-260);
  padding: var(--sp-8);
  overflow: auto;
  border: 0;
  background: transparent;
  color: var(--color-text-1);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  line-height: 1.5;
  resize: vertical;
  white-space: pre;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .actions {
    justify-content: flex-start;
  }

  .editor {
    max-height: var(--size-320);
  }
}
</style>
