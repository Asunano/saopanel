<script setup lang="ts">
// Pull form plus its progress. The pull itself lives on the agent, so this modal
// only shows what the last poll said and can ask the agent to stop.
import { computed, ref, watch } from 'vue'
import type { DockerPullProgress } from '../../../api/docker'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  UiProgress,
  UiTag,
} from '../../../components/ui'

const props = defineProps<{
  busy: boolean
  error: string
  progress?: DockerPullProgress | null
  /** Prefilled reference (the catalogue row's pull string); empty keeps the blank form. */
  initialReference?: string
}>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{
  (e: 'submit', reference: string): void
  (e: 'cancel-pull'): void
  (e: 'retry'): void
}>()
const reference = ref('')

watch(visible, (open) => {
  if (open) reference.value = props.initialReference ?? ''
})

const running = computed(() => props.progress?.running === true)
const finished = computed(
  () => !!props.progress && !props.progress.running && !props.progress.done,
)
const percent = computed(() => Math.round(props.progress?.percent ?? 0))
const phaseText = computed(() => {
  switch (props.progress?.phase) {
    case 'resolving':
      return '解析镜像清单'
    case 'downloading':
      return '下载层'
    case 'extracting':
      return '解压层'
    case 'done':
      return '完成'
    default:
      return '准备中'
  }
})

function formatBytes(bytes: number): string {
  if (!bytes) return '0 B'
  const units = ['B', 'KiB', 'MiB', 'GiB']
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit += 1
  }
  return `${value.toFixed(unit === 0 ? 0 : 1)} ${units[unit]}`
}

function submit() {
  const value = reference.value.trim()
  if (!value) return
  emit('submit', value)
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="拉取镜像"
    :width="600"
    :busy="busy"
    @cancel="!busy && (visible = false)"
  >
    <UiAlert type="info" title="从镜像仓库拉取">
      参照 Docker 的 repository:tag 或 repository@sha256 语法。拉取在 agent 上异步执行，
      页面每秒读取一次进度；关闭窗口不会中断拉取，重新打开会接着显示。
    </UiAlert>

    <UiAlert v-if="error" type="error" title="拉取失败" role="alert">
      {{ error }}
    </UiAlert>

    <div v-if="progress && (running || progress.done || finished)" class="progress" aria-live="polite">
      <div class="progress-head">
        <span class="mono">{{ progress.reference }}</span>
        <UiTag v-if="progress.done" size="small" color="green">完成</UiTag>
        <UiTag v-else-if="progress.canceled" size="small" color="orange">已取消</UiTag>
        <UiTag v-else-if="progress.failed" size="small" color="red">失败</UiTag>
        <UiTag v-else size="small" color="arcoblue">{{ phaseText }}</UiTag>
      </div>

      <!-- Arco's percent is a 0–1 ratio; the agent reports 0–100. -->
      <UiProgress
        :percent="Math.min(1, Math.max(0, percent / 100))"
        :show-text="false"
        size="large"
      />
      <div class="progress-facts">
        <span>{{ percent }}%</span>
        <span>
          层 {{ progress.layers_done }}/{{ progress.layers_total }}
        </span>
        <span v-if="progress.bytes_total">
          {{ formatBytes(progress.bytes_current) }} / {{ formatBytes(progress.bytes_total) }}
        </span>
        <span v-if="progress.status" class="mono status">{{ progress.status }}</span>
      </div>

    </div>

    <template v-else>
      <label class="field">
        <span>镜像引用</span>
        <UiInput
          v-model="reference"
          placeholder="例如 nginx:1.27 或 registry.example.com/team/app:1.0"
          autocomplete="off"
          :disabled="busy"
          @keyup.enter="submit"
        />
      </label>

    </template>

    <template #footer>
      <div v-if="progress && (running || progress.done || finished)" class="actions">
        <UiButton v-if="running" size="small" :loading="busy" @click="emit('cancel-pull')">
          取消拉取
        </UiButton>
        <template v-else>
          <UiButton size="small" @click="emit('retry')">重新拉取</UiButton>
          <UiButton size="small" @click="visible = false">关闭</UiButton>
        </template>
      </div>
      <div v-else class="actions">
        <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
        <UiButton
          type="primary"
          :loading="busy"
          :disabled="!reference.trim()"
          @click="submit"
        >
          开始拉取
        </UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.field span {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.progress {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.progress-head,
.progress-facts {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.progress-facts {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.status {
  flex: 1 1 auto;
  color: var(--color-text-2);
  text-align: right;
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

@media (max-width: 720px) {
  .status {
    flex: 1 1 100%;
    text-align: left;
  }
}
</style>
