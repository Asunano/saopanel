<script setup lang="ts">
// `docker compose logs --tail=N --no-color` for one project. Read-only, and the
// output is bounded by the agent.
import { ref, watch } from 'vue'
import { composeLogs, describeDockerError } from '../../../api/docker'
import { UiAlert, UiButton, UiModal, UiTag } from '../../../components/ui'

const props = defineProps<{ visible: boolean; project: string }>()
const emit = defineEmits<{ (e: 'update:visible', value: boolean): void }>()

const logs = ref('')
const loading = ref(false)
const error = ref('')
const truncated = ref(false)

watch(
  () => props.visible,
  (open) => {
    if (open) void load()
  },
)

async function load() {
  if (!props.project) return
  loading.value = true
  error.value = ''
  try {
    const out = await composeLogs(props.project, 300)
    logs.value = out.logs
    truncated.value = out.truncated
  } catch (e) {
    error.value = describeDockerError(e)
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="`Compose 日志 · ${project}`"
    :width="860"
    :footer="false"
    @cancel="emit('update:visible', false)"
  >
    <UiAlert v-if="error" type="error" title="读取日志失败">{{ error }}</UiAlert>

    <div class="bar">
      <UiTag size="small" color="gray">最近 300 行</UiTag>
      <UiTag v-if="truncated" size="small" color="orange">已截断</UiTag>
      <div class="bar-actions">
        <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
        <UiButton size="small" @click="emit('update:visible', false)">关闭</UiButton>
      </div>
    </div>

    <pre class="logs">{{ logs || (loading ? '读取中…' : '没有日志输出') }}</pre>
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
