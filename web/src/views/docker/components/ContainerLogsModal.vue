<script setup lang="ts">
// The container log view: a follow stream when the backend serves one, a
// bounded snapshot when it does not, and the operator controls a daily log
// session needs (tail, timestamps, pause, clear, download, auto-scroll).
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import {
  describeDockerError,
  isDockerPermissionDenied,
  type DockerContainer,
} from '../../../api/docker'
import { UiAlert, UiButton, UiEmpty, UiModal, UiSelect, UiSpin, UiTag } from '../../../components/ui'
import { LogStreamUnsupportedError, useContainerLogs } from '../useContainerLogs'

const props = defineProps<{ container: DockerContainer | null }>()
const visible = defineModel<boolean>('visible', { required: true })

const tailOptions = [100, 200, 500, 1000, 5000].map((value) => ({
  label: `最近 ${value} 行`,
  value,
}))
const tail = ref(200)
const timestamps = ref(false)
const follow = ref(true)
const autoScroll = ref(true)
const fallback = ref(false)
const denied = ref(false)
const box = ref<HTMLElement | null>(null)

const log = useContainerLogs()
const { lines, state, error, dropped, received, truncated, bytes, cursor, streamSupported } = log

const statusText = computed(() => {
  switch (state.value) {
    case 'live':
      return '实时'
    case 'connecting':
      return '连接中'
    case 'reconnecting':
      return '重连中'
    case 'paused':
      return '已暂停'
    case 'ended':
      return '流已结束'
    case 'snapshot':
      return '快照'
    case 'error':
      return '错误'
    default:
      return '未连接'
  }
})

const canFollow = computed(() => streamSupported.value)

function scrollToBottom() {
  void nextTick(() => {
    const el = box.value
    if (el) el.scrollTop = el.scrollHeight
  })
}

function onScroll() {
  const el = box.value
  if (!el) return
  autoScroll.value = el.scrollHeight - el.scrollTop - el.clientHeight < 24
}

function onDenied(e: unknown): void {
  denied.value = isDockerPermissionDenied(e) || error.value.includes('permission_denied')
}

async function startFollow(append = false, since?: string): Promise<void> {
  const container = props.container
  if (!container) return
  denied.value = false
  try {
    await log.start(container.id, {
      tail: append ? 0 : Number(tail.value),
      timestamps: timestamps.value,
      append,
      since,
    })
  } catch (e) {
    if (e instanceof LogStreamUnsupportedError) {
      fallback.value = true
      follow.value = false
      await log.loadSnapshot(container.id, Number(tail.value), timestamps.value)
      return
    }
    onDenied(e)
    if (!error.value) error.value = describeDockerError(e)
  }
}

async function loadSnapshot(): Promise<void> {
  const container = props.container
  if (!container) return
  denied.value = false
  follow.value = false
  await log.loadSnapshot(container.id, Number(tail.value), timestamps.value)
  denied.value = error.value.includes('permission_denied')
}

function refresh(): void {
  if (follow.value) void startFollow(false)
  else void loadSnapshot()
}

function toggleFollow(): void {
  if (!canFollow.value) return
  follow.value = !follow.value
  denied.value = false
  if (!follow.value) {
    log.stop('idle')
    return
  }
  // A kept buffer resumes from its last timestamp; an empty one starts with
  // the chosen tail. Without a cursor the stream starts at the live edge and
  // accepts a gap, which is the documented no-duplicate fallback.
  void startFollow(lines.value.length > 0, lines.value.length ? cursor.value : undefined)
}

function togglePause(): void {
  if (state.value === 'paused') {
    void log.resume()
    return
  }
  if (state.value === 'live' || state.value === 'connecting' || state.value === 'reconnecting') {
    log.pause()
    return
  }
  void startFollow(false)
}

function changeTimestamps(): void {
  timestamps.value = !timestamps.value
  if (visible.value) refresh()
}

function changeTail(): void {
  if (visible.value) refresh()
}

function onClear(): void {
  log.clear()
  denied.value = false
}

function download(): void {
  log.download(props.container?.name ?? 'container')
}

function scrollIfFollowing(): void {
  if (autoScroll.value) scrollToBottom()
}

watch(
  [visible, () => props.container?.id],
  ([open]) => {
    if (!open) {
      log.stop('idle')
      return
    }
    tail.value = 200
    timestamps.value = false
    follow.value = true
    autoScroll.value = true
    fallback.value = false
    denied.value = false
    void startFollow(false)
  },
)
// Scroll on every rendered line, not on the buffer length: at the display cap
// the length stops changing while lines keep arriving.
watch(received, scrollIfFollowing)
watch(fallback, (value) => {
  if (value) autoScroll.value = true
})
onBeforeUnmount(() => log.stop('idle'))
</script>

<template>
  <UiModal
    :visible="visible"
    :title="container ? `容器日志 · ${container.name}` : '容器日志'"
    :width="960"
    @cancel="visible = false"
  >
    <div class="toolbar">
      <div role="group" aria-label="日志行数">
        <div class="tail-field">
          <UiSelect v-model="tail" :options="tailOptions" @change="changeTail" />
        </div>
      </div>
      <UiButton
        size="small"
        :aria-pressed="timestamps"
        @click="changeTimestamps"
      >
        时间戳{{ timestamps ? '开' : '关' }}
      </UiButton>
      <UiButton
        v-if="canFollow"
        size="small"
        :aria-pressed="follow"
        @click="toggleFollow"
      >
        {{ follow ? '实时跟随' : '已关闭跟随' }}
      </UiButton>
      <UiButton
        v-if="canFollow && follow"
        size="small"
        :disabled="state === 'error'"
        @click="togglePause"
      >
        {{ state === 'paused' ? '继续' : '暂停' }}
      </UiButton>
      <UiButton v-if="!follow || state === 'snapshot'" size="small" @click="refresh">刷新</UiButton>
      <UiButton size="small" :aria-pressed="autoScroll" @click="autoScroll = !autoScroll">
        自动滚动{{ autoScroll ? '开' : '关' }}
      </UiButton>
      <UiButton size="small" :disabled="!lines.length" @click="onClear">清空</UiButton>
      <UiButton size="small" :disabled="!lines.length" @click="download">下载</UiButton>
    </div>

    <UiAlert v-if="denied" type="warning" title="容器不在白名单内">
      {{ error }}
      <div class="meta">
        <UiTag size="small" color="red">permission_denied</UiTag>
      </div>
      <p class="hint">
        列表和详情仍可查看，但日志、资源与写操作受 docker.allowed_containers
        限制。请管理员在 panel.yaml 加入容器名后重启面板。
      </p>
    </UiAlert>
    <UiAlert v-else-if="error && state === 'error'" type="error" title="读取容器日志失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="refresh">重试</UiButton>
      </template>
    </UiAlert>
    <UiAlert v-else-if="fallback" type="warning" title="当前后端不支持实时日志">
      已切换为快照模式：按所选行数读取一次，可点刷新重新读取；时间戳仍会随快照请求。
    </UiAlert>

    <div
      ref="box"
      class="log-shell"
      role="log"
      aria-live="polite"
      aria-label="容器日志"
      tabindex="0"
      @scroll="onScroll"
    >
      <!-- The sentence names what is being read, so it stays as the tip of Arco's spin; the
           class is the padding it had inside the log box. -->
      <UiSpin v-if="state === 'connecting' && !lines.length" class="loading" tip="正在读取日志…" />
      <div
        v-for="(line, index) in lines"
        :key="index"
        :class="['log-line', line.stream]"
      >
        <span v-if="line.stream === 'stderr'" class="prefix">stderr</span>
        <span class="text">{{ line.text }}</span>
        <span v-if="line.truncated" class="truncated">…[截断]</span>
      </div>
      <UiEmpty
        v-if="!lines.length && state !== 'connecting' && !error"
        description="这个容器暂时没有日志输出"
      />
    </div>

    <template #footer>
      <div class="footer">
        <div class="meta" aria-live="polite">
          <UiTag size="small" color="gray">{{ bytes }} 字符</UiTag>
          <UiTag size="small" color="gray">显示 {{ lines.length }} 行</UiTag>
          <UiTag v-if="received > lines.length" size="small" color="gray">
            共接收 {{ received }} 行
          </UiTag>
          <UiTag size="small" :color="state === 'live' ? 'green' : 'gray'">{{ statusText }}</UiTag>
          <UiTag v-if="dropped" size="small" color="orange">已丢弃较早 {{ dropped }} 行</UiTag>
          <UiTag v-if="truncated" size="small" color="orange">快照已截断（保留最新）</UiTag>
          <UiTag v-if="timestamps" size="small" color="blue">时间戳</UiTag>
        </div>
        <UiButton @click="visible = false">关闭</UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.toolbar,
.footer,
.meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.toolbar {
  margin-bottom: var(--sp-12);
}

.tail-field {
  flex: 0 0 var(--size-160);
  width: var(--size-160);
  max-width: 100%;
}

.log-shell {
  min-height: var(--size-240);
  max-height: 56vh;
  overflow: auto;
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-fill-1);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  line-height: 1.6;
}

.log-line {
  display: flex;
  gap: var(--sp-8);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.log-line.stderr {
  color: rgb(var(--danger-6));
}

.prefix,
.truncated {
  flex: 0 0 auto;
  color: var(--color-text-3);
}

.text {
  min-width: 0;
}

.loading {
  padding: var(--sp-16);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.footer {
  justify-content: space-between;
  margin-top: var(--sp-16);
}

.hint {
  margin: var(--sp-4) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
