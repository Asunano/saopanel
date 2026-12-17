<script setup lang="ts">
// Docker Engine uninstall (P9-3). The destructive half of the settings page:
// stop containers, disable the service, purge the packages, delete the CLI and
// optionally /var/lib/docker. The typed phrase and the keep-data switch are the
// operator's two decisions; both cross the approval hash.
//
// The settings page keeps only a summary row, so this dialog is the typed gate
// itself: the keep-data switch rides in the gate's default slot and the result
// is rendered in the same dialog, so the operator confirms once and reads the
// steps without the page growing a second form.
import { computed, ref, watch } from 'vue'
import {
  describeDockerError,
  uninstallDocker,
  type DockerHostStatus,
  type DockerUninstallResult,
} from '../../../api/docker'
import { UiAlert, UiStep, UiSteps, UiSwitch, UiTag, UiTypedConfirm, toast } from '../../../components/ui'

const props = defineProps<{ host: DockerHostStatus | null }>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{
  (e: 'changed'): void
  (e: 'refresh'): void
}>()

const UNINSTALL_CONFIRM = 'UNINSTALL DOCKER'

const keepData = ref(true)
const busy = ref(false)
const error = ref('')
const result = ref<DockerUninstallResult | null>(null)

const installed = computed(() => !!props.host?.installed)
// The dialog stays open after the call so the steps can be read, which means
// the gate is still armed: a finished uninstall must not be sent a second time
// from the same dialog.
const done = computed(() => !!result.value && !result.value.failed)
const canUninstall = computed(() => installed.value && !busy.value && !done.value)
const description = computed(() =>
  keepData.value
    ? '将停止全部容器（不删除容器本身），停止并禁用 docker 服务，卸载 Docker 包与 CLI；' +
      '保留 /var/lib/docker（镜像、卷和容器数据仍在磁盘上）。'
    : '将停止全部容器（不删除容器本身），停止并禁用 docker 服务，卸载 Docker 包与 CLI，' +
      '并删除 /var/lib/docker。删除后镜像、卷和容器数据无法恢复。',
)
const stepTone: Record<string, string> = {
  pending: 'gray',
  running: 'arcoblue',
  done: 'green',
  failed: 'red',
  skipped: 'orange',
}
// The same states as Arco's four: a step that never started waits, one in
// flight is in process, a finished one is done, a failed one is an error. A
// skipped step is drawn like one that never ran.
const STEP_STATUS: Record<string, 'wait' | 'process' | 'finish' | 'error'> = {
  pending: 'wait',
  running: 'process',
  done: 'finish',
  failed: 'error',
  skipped: 'wait',
}
// Where the run stopped: the first step that is not done, or the last one when
// every step is.
const currentStep = computed(() => {
  const steps = result.value?.steps ?? []
  const index = steps.findIndex((step) => step.state !== 'done')
  return index < 0 ? steps.length : index + 1
})

// Every opening starts from the safe default: no stale steps from the last run,
// no leftover error, and data kept unless the operator turns it off again.
watch(visible, (open) => {
  if (!open) return
  error.value = ''
  result.value = null
  keepData.value = true
})

async function submit(typed: string) {
  if (done.value) {
    toast.info('卸载已完成，无需重复执行')
    return
  }
  if (!canUninstall.value) return
  busy.value = true
  error.value = ''
  result.value = null
  try {
    result.value = await uninstallDocker(typed, keepData.value)
    // A failed plan is reported once, inside the result block the dialog keeps
    // open; a finished one is a toast because the dialog is about to be closed.
    if (!result.value.failed) toast.success('Docker Engine 已卸载')
    emit('changed')
  } catch (e) {
    error.value = describeDockerError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiTypedConfirm
    v-model:visible="visible"
    title="卸载 Docker Engine"
    :expected="UNINSTALL_CONFIRM"
    :description="description"
    confirm-label="卸载 Docker"
    danger
    :busy="busy"
    :error="error"
    @confirm="submit"
  >
    <div class="keep">
      <UiSwitch v-model="keepData" :disabled="busy" aria-label="保留数据（默认）" />
      <span>
        <strong>保留数据（默认）</strong>
        <span class="hint block">
          默认保留 <code>/var/lib/docker</code>；关闭后请求会显式携带 <code>keep_data: false</code>，卸载会删除镜像、容器层、卷和构建缓存，且无法通过重新安装恢复。
        </span>
      </span>
    </div>

    <UiAlert v-if="!installed && !result" type="info" title="当前未安装 Docker">
      宿主机上没有可卸载的 Docker Engine，输入确认词也不会发出请求。
    </UiAlert>

    <div v-if="result" class="plan" :class="{ failed: result.failed }">
      <div class="plan-head">
        <strong>卸载结果</strong>
        <UiTag size="small" :color="result.failed ? 'red' : 'green'">
          {{ result.failed ? '未完成' : '完成' }}
        </UiTag>
        <UiTag v-if="result.rolled_back" size="small" color="orange">
          已尝试恢复服务
        </UiTag>
        <UiTag v-if="result.data_removed" size="small" color="red">
          已删除数据目录
        </UiTag>
      </div>
      <p class="hint">
        已停止 {{ result.stopped_containers }} 个容器；
        <template v-if="result.packages?.length">
          卸载包：{{ result.packages.join(', ') }}；
        </template>
        <template v-if="result.cli_removed?.length">
          删除 CLI：{{ result.cli_removed.join(', ') }}；
        </template>
        卸载后仍检测到 Docker：{{ result.installed ? '是' : '否' }}。
      </p>
      <p v-if="result.error" class="hint error">{{ result.error }}</p>
      <!-- What the uninstall did, as Arco's step strip. Arco gives it no ARIA;
           UiSteps adds the list roles and marks the current step, which is
           what the <ol> and its numbers reported before. -->
      <UiSteps class="steps" direction="vertical" :current="currentStep" aria-label="卸载步骤">
        <UiStep
          v-for="(step, index) in result.steps || []"
          :key="`${index}-${step.title}`"
          :status="STEP_STATUS[step.state] ?? 'wait'"
        >
          <span class="step-title">{{ step.title }}</span>
          <UiTag size="small" :color="stepTone[step.state] || 'gray'">{{ step.state }}</UiTag>
          <template v-if="step.output" #description>
            <pre class="output"><code>{{ step.output }}</code></pre>
          </template>
        </UiStep>
      </UiSteps>
    </div>
  </UiTypedConfirm>
</template>

<style scoped>
.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.block {
  display: block;
}

.error {
  color: rgb(var(--danger-6));
}

.keep {
  display: flex;
  align-items: flex-start;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.plan {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-1);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.plan.failed {
  border-color: rgb(var(--danger-6));
}

.plan-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

/* Only the gap between a step's title and its state tag is this card's; the
   strip's own spacing is Arco's. */
.step-title {
  margin-right: var(--sp-8);
}

.output {
  margin: 0;
  padding: var(--sp-8);
  max-height: var(--size-160);
  overflow: auto;
  border-radius: var(--border-radius-small);
  background: var(--color-bg-1);
  color: var(--color-text-2);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
