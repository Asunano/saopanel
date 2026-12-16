<script setup lang="ts">
// A container shell in a modal. The ticket comes from the docker module (which
// checks the allowlist), the socket from the terminal module, and the bytes go
// straight to a Docker exec: the panel never runs the command itself.
import { computed, nextTick, ref, watch } from 'vue'
import {
  containerTerminalTicket,
  describeDockerError,
  type DockerContainer,
} from '../../../api/docker'
import { UiAlert, UiButton, UiModal, UiSelect, UiTag, statusColor } from '../../../components/ui'
import { useTerminalSession } from '../../terminal/session'

const props = defineProps<{ visible: boolean; container: DockerContainer | null }>()
const emit = defineEmits<{ (e: 'update:visible', value: boolean): void }>()

const shell = ref('sh')
const shellOptions = [
  { label: '/bin/sh', value: 'sh' },
  { label: '/bin/bash', value: 'bash' },
  { label: '/bin/ash', value: 'ash' },
]

const {
  status,
  error,
  notice,
  output,
  opened,
  outputEl,
  inputEl,
  statusText,
  atLogin,
  connect,
  disconnect,
  onKeydown,
  onPaste,
  onCompositionStart,
  onCompositionEnd,
  focusTerminal,
} = useTerminalSession(async () => {
  const target = props.container
  if (!target) throw new Error('没有选中容器')
  return containerTerminalTicket(target.id, shell.value)
})

const title = computed(() =>
  props.container ? `容器终端 · ${props.container.name}` : '容器终端',
)
const busy = computed(() => status.value === 'connecting' || status.value === 'connected')
const issue = computed(() => error.value || notice.value)
const placeholder = computed(() =>
  atLogin.value
    ? `点击“连接”在 ${props.container?.name ?? '容器'} 中打开 ${shell.value}。`
    : '',
)
const sessionNote = computed(() => {
  const info = opened.value
  if (!info) return '空闲 10 分钟 / 最长 30 分钟'
  return `${info.target || props.container?.name || 'container'} · ${info.shell} · ${info.cols}×${info.rows}`
})

function close() {
  disconnect()
  emit('update:visible', false)
}

function toggle() {
  if (busy.value) {
    disconnect()
    return
  }
  void connect()
}

watch(
  () => props.visible,
  (open) => {
    if (open) {
      void nextTick(() => {
        focusTerminal()
        connect()
      })
    } else {
      disconnect()
    }
  },
)
</script>

<template>
  <UiModal
    :visible="visible"
    :title="title"
    :width="960"
    :mask-closable="false"
    :footer="false"
    @cancel="close"
  >
    <UiAlert type="info" title="在容器内打开的 shell">
      会话在容器的命名空间里，权限是这个容器镜像配置的用户；宿主机不受影响。
      镜像里没有 sh 时（如 distroless）连接会失败，这是预期结果。
    </UiAlert>

    <UiAlert v-if="issue" type="error" title="终端连接问题">
      {{ issue }}
    </UiAlert>

    <div class="bar">
      <UiTag
        size="small"
        :color="statusColor(status === 'connected' ? 'success' : status === 'error' ? 'danger' : 'neutral')"
      >
        {{ statusText }}
      </UiTag>
      <div class="shell" role="group" aria-label="Shell 选择">
        <UiSelect
          v-model="shell"
          :options="shellOptions"
          :disabled="busy"
        />
      </div>
      <span class="hint">{{ sessionNote }}</span>
      <div class="bar-actions">
        <UiButton size="small" @click="focusTerminal">聚焦</UiButton>
        <UiButton size="small" :type="busy ? 'secondary' : 'primary'" @click="toggle">
          {{ busy ? '断开' : '连接' }}
        </UiButton>
        <UiButton size="small" @click="close">关闭</UiButton>
      </div>
    </div>

    <div class="frame" @click="focusTerminal">
      <pre ref="outputEl" class="output">{{ output || placeholder }}</pre>
      <textarea
        ref="inputEl"
        class="keys"
        aria-label="容器终端输入"
        spellcheck="false"
        autocapitalize="off"
        autocomplete="off"
        @keydown="onKeydown"
        @paste="onPaste"
        @compositionstart="onCompositionStart"
        @compositionend="onCompositionEnd"
      />
    </div>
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
  flex-wrap: wrap;
  gap: var(--sp-8);
  margin-left: auto;
}

.shell {
  width: var(--size-160);
}

.frame {
  position: relative;
  display: flex;
  flex-direction: column;
  height: var(--size-420);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-1);
  cursor: text;
}

.output {
  flex: 1 1 auto;
  min-height: 0;
  margin: 0;
  overflow: auto;
  color: var(--color-text-1);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  line-height: 1.45;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.keys {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  padding: 0;
  border: 0;
  background: transparent;
  color: transparent;
  caret-color: transparent;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  opacity: 0;
  resize: none;
}


@media (max-width: 720px) {
  .frame {
    height: var(--size-320);
  }

  .shell {
    width: 100%;
  }
}
</style>
