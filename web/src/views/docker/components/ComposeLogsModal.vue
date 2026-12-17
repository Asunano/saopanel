<script setup lang="ts">
// `docker compose logs --tail=N --no-color` for one project. Read-only, and the
// output is bounded by the agent.
import { ref, watch } from 'vue'
import { composeLogs, describeDockerError } from '../../../api/docker'
import { UiAlert, UiButton, UiModal, UiSkeleton, UiTag } from '../../../components/ui'

const props = defineProps<{ visible: boolean; project: string }>()
const emit = defineEmits<{ (e: 'update:visible', value: boolean): void }>()

const logs = ref('')
const loading = ref(false)
const error = ref('')
const truncated = ref(false)
// The project whose text is on screen, and the request that may still answer.
const shownProject = ref('')
let requestId = 0

watch(
  () => props.visible,
  (open) => {
    if (open) void load()
  },
)

async function load() {
  if (!props.project) return
  const id = ++requestId
  const project = props.project
  if (shownProject.value !== project) {
    // Opening another project starts blank: its title must never sit above the
    // previous project's log text, and a failed read must show the error alone.
    logs.value = ''
    truncated.value = false
    shownProject.value = project
  }
  loading.value = true
  error.value = ''
  try {
    const out = await composeLogs(project, 300)
    if (id !== requestId) return
    logs.value = out.logs
    truncated.value = out.truncated
  } catch (e) {
    if (id !== requestId) return
    logs.value = ''
    truncated.value = false
    error.value = describeDockerError(e)
  } finally {
    if (id === requestId) loading.value = false
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="`Compose 日志 · ${project}`"
    :width="860"
    @cancel="emit('update:visible', false)"
  >
    <UiAlert v-if="error" type="error" title="读取日志失败" role="alert">{{ error }}</UiAlert>

    <div class="bar">
      <UiTag size="small" color="gray">最近 300 行</UiTag>
      <UiTag v-if="logs" size="small" color="gray">显示 {{ logs.split('\n').length }} 行</UiTag>
      <UiTag v-if="truncated" size="small" color="orange">已截断</UiTag>
    </div>

    <!-- While the first read is in flight the console has nothing to show, and "读取中…" named nothing:
         the placeholder is Arco's skeleton inside the log box. -->
    <UiSkeleton v-if="loading && !logs" class="logs" :animation="true" />
    <template v-else>
      <!-- tabindex makes the scrollable pane a keyboard stop (the global
           [tabindex]:focus-visible ring then shows where the focus is). -->
      <pre tabindex="0" class="logs">{{ logs || '没有日志输出' }}</pre>
    </template>
    <template #footer>
      <div class="bar-actions">
        <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
        <UiButton size="small" @click="emit('update:visible', false)">关闭</UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin: var(--sp-12) 0 var(--sp-8);
}

.bar-actions {
  display: flex;
  gap: var(--sp-8);
  margin-left: auto;
}

.logs {
  max-height: var(--size-420);
  margin: 0;
  padding: var(--sp-12);
  overflow: auto;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-1);
  color: var(--color-text-2);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  line-height: 1.45;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
