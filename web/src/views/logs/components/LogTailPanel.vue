<script setup lang="ts">
// Live SSE tail with pause, resume, clear and reconnect. Auto-scroll follows
// the bottom only while the operator is already at the bottom.
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import type { LogSource } from '../../../api/logs'
import { UiAlert, UiButton, UiCard, UiTag } from '../../../components/ui'
import { sourceLabel } from '../format'
import { useLogTail } from '../useLogTail'

const props = defineProps<{ source: LogSource | null }>()

const tail = useLogTail(500)
const { lines, state, error } = tail

const box = ref<HTMLElement | null>(null)
const follow = ref(true)

const statusText = computed(() => {
  switch (state.value) {
    case 'connecting':
      return '连接中'
    case 'live':
      return '已连接'
    case 'paused':
      return '已暂停'
    case 'error':
      return '连接异常'
    default:
      return '未连接'
  }
})

const statusColor = computed(() => {
  switch (state.value) {
    case 'live':
      return 'green'
    case 'paused':
      return 'gray'
    case 'error':
      return 'red'
    default:
      return 'blue'
  }
})

function onScroll() {
  const el = box.value
  if (!el) return
  follow.value = el.scrollHeight - el.scrollTop - el.clientHeight < 24
}

watch(
  () => lines.value.length,
  async () => {
    if (!follow.value) return
    await nextTick()
    const el = box.value
    if (el) el.scrollTop = el.scrollHeight
  },
)

watch(
  () => props.source?.id,
  (id) => {
    follow.value = true
    tail.start(id ?? '')
  },
  { immediate: true },
)

onBeforeUnmount(() => tail.dispose())
</script>

<template>
  <UiCard :bordered="false" title="实时日志">
    <div class="toolbar">
      <UiTag size="small" :color="statusColor">{{ statusText }}</UiTag>
      <span class="hint">{{ lines.length }} 行</span>
      <UiButton v-if="state === 'paused'" size="small" type="primary" @click="tail.resume()">
        继续
      </UiButton>
      <UiButton
        v-else
        size="small"
        :disabled="state !== 'live' && state !== 'error'"
        @click="tail.pause()"
      >
        暂停
      </UiButton>
      <UiButton size="small" :disabled="!lines.length" @click="tail.clear()">清空</UiButton>
      <UiButton size="small" :disabled="state === 'connecting'" @click="tail.reconnect()">
        重连
      </UiButton>
    </div>

    <div class="source-line">
      <span class="hint">{{ source ? sourceLabel(source) : '未选择日志源' }}</span>
    </div>
    <UiAlert v-if="error" type="warning">{{ error }}</UiAlert>
    <div ref="box" class="tail" @scroll="onScroll">
      <code v-for="(line, index) in lines" :key="index">{{ line }}</code>
      <span v-if="!lines.length" class="empty">
        {{ state === 'paused' ? '已暂停，继续后从断点接收新日志。' : '等待日志行…' }}
      </span>
    </div>
    <p class="hint">
      只读尾部窗口，最多保留 500 行，不下载整份文件；文件源暂停后继续会从上次位置续传。
    </p>
  </UiCard>
</template>

<style scoped>
.toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin-bottom: var(--sp-8);
}

.source-line {
  margin-bottom: var(--sp-8);
}

.tail {
  display: flex;
  flex-direction: column;
  min-height: 260px;
  max-height: 460px;
  overflow-x: auto;
  overflow-y: auto;
  padding: var(--sp-8);
  background: var(--color-fill-1);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  font-family: var(--font-family-code);
  font-size: var(--fs-hint);
}

.tail code {
  white-space: pre-wrap;
  word-break: break-all;
}

.empty {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
