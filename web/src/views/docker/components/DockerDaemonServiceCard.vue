<script setup lang="ts">
// Docker service lifecycle (P10 T1). A host whose Docker is installed but whose
// daemon is stopped is the most common "Docker is broken" state; this card turns
// it into one button instead of a systemctl trip. The stop/restart verbs are
// behind an advanced toggle because they stop every running container unless the
// daemon runs with live-restore.
//
// It is the 服务状态 row of the settings card, so it brings no card of its own:
// the row, the advanced panel and the alerts are the row's content, and the
// settings page supplies the card around them. Start/stop/restart are ordinary
// service verbs, so they confirm through the lightweight popconfirm; the wire
// still carries the fixed phrase the agent binds to the approval hash.
import { computed, ref } from 'vue'
import {
  describeDockerError,
  hostService,
  type DockerHostStatus,
  type DockerServiceResult,
} from '../../../api/docker'
import {
  SettingsRow,
  UiAlert,
  UiButton,
  UiPopconfirm,
  UiTag,
} from '../../../components/ui'

const props = withDefaults(
  defineProps<{
    host: DockerHostStatus | null
    runningContainers?: number
  }>(),
  { runningContainers: 0 },
)
const emit = defineEmits<{ (e: 'changed'): void; (e: 'refresh'): void }>()

type ServiceAction = 'start' | 'stop' | 'restart'

const advanced = ref(false)
const pending = ref<ServiceAction | null>(null)
const busy = ref(false)
const error = ref('')
const result = ref<DockerServiceResult | null>(null)

const PHRASES: Record<ServiceAction, string> = {
  start: 'START DOCKER',
  stop: 'STOP DOCKER',
  restart: 'RESTART DOCKER',
}

const phrase = computed(() => (pending.value ? PHRASES[pending.value] : ''))

const actionTitle = computed(() => {
  switch (pending.value) {
    case 'start':
      return '启动 Docker 服务'
    case 'stop':
      return '停止 Docker 服务'
    case 'restart':
      return '重启 Docker 服务'
    default:
      return 'Docker 服务'
  }
})

function describe(action: ServiceAction): string {
  const count = props.runningContainers
  const impact =
    count > 0
      ? `当前有 ${count} 个运行中的容器。未启用 live-restore 时，停止守护进程会停止全部容器；重启后只有 restart=always/unless-stopped 的容器会自动回来。`
      : '未启用 live-restore 时，停止守护进程会停止全部容器；重启后只有设置了重启策略的容器会自动回来。'
  if (action === 'stop') return `${impact} 停止后需要再点“启动 Docker”恢复。确认停止？`
  if (action === 'restart') return `${impact} 重启不会删除容器，但服务会短暂中断。确认重启？`
  return '启动守护进程。若 Docker 尚未安装，请先在 Docker 主机面板完成安装。确认启动？'
}

const state = computed(
  () => props.host?.service_state || (props.host?.daemon_running ? 'running' : 'stopped'),
)
const canControl = computed(() => props.host?.can_control !== false && !!props.host?.service_managed)
const stateLabel = computed(() => {
  if (!props.host?.installed && state.value !== 'running') return '未安装'
  if (state.value === 'running') return '运行中'
  if (state.value === 'unknown') return '未知'
  return '已停止'
})
// The row is a grid of its own; everything below it (the advanced panel and the
// alerts) only exists while there is something to say, so the wrapper that
// spaces them is rendered on the same conditions.
const showExtras = computed(
  () => advanced.value || !canControl.value || !!error.value || !!result.value,
)

async function run(action: ServiceAction) {
  if (busy.value) return
  pending.value = action
  busy.value = true
  error.value = ''
  result.value = null
  try {
    result.value = await hostService(action, PHRASES[action])
    emit('changed')
  } catch (e) {
    error.value = describeDockerError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <SettingsRow label="服务状态">
    <div class="line">
      <UiTag :color="state === 'running' ? 'green' : state === 'stopped' ? 'red' : 'gray'" size="small">
        {{ stateLabel }}
      </UiTag>
    </div>
    <p class="note">通过宿主机的 init 系统控制 Docker 守护进程。</p>
    <template #status>
      <div class="actions">
        <UiPopconfirm
          v-if="state !== 'running'"
          :content="describe('start')"
          @ok="run('start')"
        >
          <UiButton
            size="small"
            type="primary"
            :disabled="!canControl"
            :loading="busy && pending === 'start'"
          >
            启动 Docker
          </UiButton>
        </UiPopconfirm>
        <UiButton
          size="small"
          :disabled="!canControl"
          :aria-expanded="advanced"
          @click="advanced = !advanced"
        >
          {{ advanced ? '收起高级操作' : '高级操作' }}
        </UiButton>
        <UiButton size="small" @click="emit('refresh')">重新检查</UiButton>
      </div>
    </template>
  </SettingsRow>

  <div v-if="showExtras" class="extras">
    <div v-if="advanced" class="advanced">
      <UiAlert type="warning" title="停止或重启会中断所有容器">
        未启用 live-restore 时，dockerd 停止会停止全部运行中的容器。重启后只有
        restart=always/unless-stopped 的容器会自动恢复。建议在维护窗口执行。
      </UiAlert>
      <div class="actions">
        <UiPopconfirm :content="describe('stop')" @ok="run('stop')">
          <UiButton
            size="small"
            status="danger"
            :disabled="!canControl"
            :loading="busy && pending === 'stop'"
          >
            停止 Docker
          </UiButton>
        </UiPopconfirm>
        <UiPopconfirm :content="describe('restart')" @ok="run('restart')">
          <UiButton
            size="small"
            :disabled="!canControl"
            :loading="busy && pending === 'restart'"
          >
            重启 Docker
          </UiButton>
        </UiPopconfirm>
      </div>
    </div>

    <UiAlert v-if="!canControl" type="info" title="无法从面板控制服务">
      没有识别到受支持的 init 系统，或 Docker CLI 尚未安装。请在宿主机执行
      <code>systemctl start docker</code>（或对应的 init 命令），然后点「重新检查」。
    </UiAlert>

    <UiAlert v-if="error" type="error" title="服务操作失败" role="alert">{{ error }}</UiAlert>

    <UiAlert v-if="result" type="info" :title="`${actionTitle}结果`">
      <p>
        操作：<code>{{ result.action }}</code> · 之前 {{ result.previous_running ? '运行中' : '已停止' }} ·
        现在 {{ result.running ? '运行中' : '已停止' }}
        <UiTag size="small" :color="result.verified ? 'green' : 'orange'">
          {{ result.verified ? '已验证' : '状态未确认' }}
        </UiTag>
      </p>
      <pre v-if="result.output" class="output">{{ result.output }}</pre>
    </UiAlert>
  </div>
</template>

<style scoped>
.line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.note {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.extras {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
  padding: var(--sp-12) 0;
}

.advanced {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
}

.output {
  max-height: var(--size-180);
  margin: var(--sp-8) 0 0;
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}
</style>
