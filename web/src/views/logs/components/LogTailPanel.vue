<script setup lang="ts">
// Live SSE tail with pause, resume, clear and reconnect. Auto-scroll follows
// the bottom only while the operator is already at the bottom.
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import type { LogSource } from '../../../api/logs'
import { EmptyState, UiAlert, UiButton, UiCard } from '../../../components/ui'
import { sourceLabel } from '../format'
import { useLogTail, type TailState } from '../useLogTail'

const props = withDefaults(
  defineProps<{ source: LogSource | null; filter?: string }>(),
  { filter: '' },
)
const emit = defineEmits<{
  (e: 'state', value: { state: TailState; follow: boolean; lines: number }): void
}>()

const tail = useLogTail(500)
const { lines, state, error } = tail
const box = ref<HTMLElement | null>(null)
const follow = ref(true)

const filteredLines = computed(() => {
  const needle = props.filter.trim().toLowerCase()
  if (!needle) return lines.value
  return lines.value.filter((line) => line.toLowerCase().includes(needle))
})

function scrollToBottom() {
  void nextTick(() => {
    const el = box.value
    if (el) el.scrollTop = el.scrollHeight
  })
}

function onScroll() {
  const el = box.value
  if (!el) return
  follow.value = el.scrollHeight - el.scrollTop - el.clientHeight < 24
}

function toggleFollow() {
  follow.value = !follow.value
  if (follow.value) scrollToBottom()
}

watch(
  () => filteredLines.value.length,
  () => {
    if (follow.value) scrollToBottom()
  },
)
watch(follow, (value) => {
  if (value) scrollToBottom()
})
watch(
  [state, follow, () => lines.value.length],
  () => emit('state', { state: state.value, follow: follow.value, lines: lines.value.length }),
  { immediate: true },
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

defineExpose({
  pause: () => tail.pause(),
  resume: () => tail.resume(),
  reconnect: () => tail.reconnect(),
  toggleFollow,
})
</script>

<template>
  <UiCard class="tail-card" title="实时日志" fill>
    <template #extra>
      <div class="tail-actions">
        <UiButton size="small" :aria-pressed="follow" @click="toggleFollow">
          {{ follow ? '跟随中' : '已暂停跟随' }}
        </UiButton>
        <UiButton size="small" :disabled="!lines.length" @click="tail.clear()">清空</UiButton>
      </div>
    </template>

    <p class="hint tail-meta">
      {{ source ? sourceLabel(source) : '未选择日志源' }} ·
      {{ filter ? `${filteredLines.length} / ${lines.length}` : lines.length }} 行
    </p>

    <UiAlert v-if="error && lines.length" type="warning">{{ error }}</UiAlert>
    <div class="tail-stage">
      <div ref="box" class="tail" @scroll="onScroll">
        <EmptyState
          v-if="error && !lines.length"
          kind="error"
          title="日志流已断开"
          :reason="error"
          next="可以点击重连，已接收的缓冲不会因等待而清空。"
          cta="重连"
          @action="tail.reconnect()"
        />
        <EmptyState
          v-else-if="!filteredLines.length && filter"
          kind="filtered"
          title="没有匹配的日志行"
          :reason="`当前过滤词为“${filter}”。`"
          next="清除顶部过滤词，或等待新的日志行。"
        />
        <code v-for="(line, index) in filteredLines" :key="index">{{ line }}</code>
        <span
          v-if="!filteredLines.length && !filter && !error"
          class="hint"
        >
          {{ state === 'paused' ? '已暂停，继续后从断点接收新日志。' : '等待日志行…' }}
        </span>
      </div>
      <!-- The only page-local floating layer: a paused stream keeps its buffer,
           so the marker floats over the tail instead of moving into the layout. -->
      <Transition name="tail-fade">
        <span v-if="state === 'paused'" class="tail-paused" role="status">
          已暂停 · 继续后从断点续传
        </span>
      </Transition>
    </div>
    <p class="hint tail-foot">
      只读尾部窗口，最多保留 500 行；文件源暂停后继续会从上次文件位置续传。
    </p>
  </UiCard>
</template>

<style scoped>
.tail-card {
  display: flex;
  height: 100%;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
}

.tail-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
}

.tail-meta {
  flex: 0 0 auto;
  margin: 0 0 var(--sp-8);
}

/* The log surface is the one thing Arco has no component for: a monospace
   tail window. Everything around it is the card's own header and body. */
.tail-stage {
  position: relative;
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
}

.tail {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  flex-direction: column;
  overflow-x: auto;
  overflow-y: auto;
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.tail code {
  white-space: pre-wrap;
  word-break: break-all;
}

.tail-foot {
  flex: 0 0 auto;
  margin: var(--sp-8) 0 0;
}

.tail-paused {
  position: absolute;
  right: var(--sp-12);
  bottom: var(--sp-12);
  padding: var(--sp-4) var(--sp-12);
  border-radius: var(--border-radius-round);
  background: rgba(var(--gray-1), 0.72);
  backdrop-filter: blur(4px);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  pointer-events: none;
}

.tail-fade-enter-active,
.tail-fade-leave-active {
  transition: opacity 0.16s ease, transform 0.16s ease;
}

.tail-fade-enter-from,
.tail-fade-leave-to {
  opacity: 0;
  transform: translateY(var(--sp-4));
}

@media (prefers-reduced-motion: reduce) {
  .tail-fade-enter-active,
  .tail-fade-leave-active {
    transition: none;
  }
}
</style>
