<script setup lang="ts">
// The compose project's inline log pane (P10 T10). It is a bounded snapshot,
// not a second streaming implementation: the full follow/SSE surface stays in
// the container log dialog, which the member table still opens.
import { ref, watch } from 'vue'
import { composeLogs, describeDockerError } from '../../../api/docker'
import { UiAlert, UiButton, UiCard, UiSelect, UiSkeleton, UiTag } from '../../../components/ui'

const props = defineProps<{ project: string }>()
const emit = defineEmits<{ (e: 'open-full'): void }>()

const tail = ref('300')
const tailOptions = [
  { label: '最近 100 行', value: '100' },
  { label: '最近 300 行', value: '300' },
  { label: '最近 1000 行', value: '1000' },
]
const logs = ref('')
const loading = ref(false)
const error = ref('')
const truncated = ref(false)
// Which project's text is on screen, and which request may still answer.
const shownProject = ref('')
let requestId = 0

async function load() {
  if (!props.project) return
  const id = ++requestId
  const project = props.project
  if (shownProject.value !== project) {
    // A project switch must never leave the previous project's text on screen,
    // not even while the new request is in flight.
    logs.value = ''
    truncated.value = false
    shownProject.value = project
  }
  loading.value = true
  error.value = ''
  try {
    const out = await composeLogs(project, Number(tail.value))
    if (id !== requestId) return
    logs.value = out.logs
    truncated.value = out.truncated
  } catch (e) {
    if (id !== requestId) return
    logs.value = ''
    error.value = describeDockerError(e)
  } finally {
    if (id === requestId) loading.value = false
  }
}

watch(
  () => [props.project, tail.value],
  () => void load(),
  { immediate: true },
)
</script>

<template>
  <UiCard class="log-pane" role="group" aria-labelledby="compose-log-title">
    <div class="log-body">
    <header class="bar">
      <h3 id="compose-log-title">编排日志</h3>
      <UiTag size="small" color="gray">快照</UiTag>
      <UiTag v-if="truncated" size="small" color="orange">已截断</UiTag>
      <span class="spacer" />
      <div class="tail-field">
        <UiSelect v-model="tail" :options="tailOptions" size="small" aria-label="日志行数" />
      </div>
      <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
      <UiButton size="small" @click="emit('open-full')">完整日志</UiButton>
    </header>
    <UiAlert v-if="error" type="error" title="读取编排日志失败">{{ error }}</UiAlert>
    <!-- While the first read is in flight the console has nothing to show, and "读取中…" named nothing:
         the placeholder is Arco's skeleton inside the console box. -->
    <UiSkeleton v-else-if="loading && !logs" class="console" :animation="true" />
    <!-- tabindex makes the scrollable pane a keyboard stop (the global
         [tabindex]:focus-visible ring then shows where the focus is). -->
    <pre v-else tabindex="0" class="console">{{ logs || '这个项目还没有日志输出' }}</pre>
    </div>
  </UiCard>
</template>

<style scoped>
.log-pane {
  flex: 0 0 auto;
}

.log-body {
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

.tail-field {
  flex: 0 0 var(--size-160);
  width: var(--size-160);
  max-width: 100%;
}

.console {
  max-height: var(--size-320);
  margin: 0;
  padding: var(--sp-12);
  overflow: auto;
  border-radius: var(--border-radius-medium);
  background: #0b1020;
  color: #d7e2f0;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  line-height: 1.5;
  white-space: pre;
}

@media (max-width: 720px) {
  .tail-field {
    flex: 1 1 100%;
  }
}
</style>
