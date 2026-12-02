<script setup lang="ts">
// The transcript viewport. It owns scrolling and the "jump to bottom" rule;
// the page owns transport. That split is why the page can stay short while
// still following a stream.

import { computed, nextTick, ref, watch } from 'vue'
import { StatusTag, UiButton, UiSkeleton } from '../../../components/ui'
import ChatMessage from '../../../components/ai/ChatMessage.vue'
import ToolCallCard from '../../../components/ai/ToolCallCard.vue'
import { parseToolFailure, type ToolFailure } from '../../../components/ai/toolErrors'
import SetupGuide from './SetupGuide.vue'
import ChatEmpty from './ChatEmpty.vue'
import type { ChatItem, ChatState } from '../../../composables/useChatStream'
import type { ProviderState } from '../offline'

const props = defineProps<{
  items: ChatItem[]
  state: ChatState
  stopped: boolean
  ready: boolean
  needsSetup: boolean
  providerState: ProviderState
  providerMessage: string
}>()

const emit = defineEmits<{
  settings: []
  recheck: []
  login: []
  pick: [text: string]
}>()

interface RunFailure {
  tool: ChatItem
  error: ToolFailure
}

interface RunGroup {
  key: string
  tools: ChatItem[]
  failures: RunFailure[]
  running: boolean
}

type Row =
  | { kind: 'run'; run: RunGroup }
  | { kind: 'item'; item: ChatItem }

const openRuns = ref<Record<string, boolean>>({})

// Consecutive tool cards become one collapsed run summary. The answer itself
// stays a normal message below it, so a 16-step inspection does not push the
// conclusion off the screen with 16 raw cards.
const rows = computed<Row[]>(() => {
  const out: Row[] = []
  for (let i = 0; i < props.items.length; i += 1) {
    const item = props.items[i]
    if (item.role !== 'tool') {
      out.push({ kind: 'item', item })
      continue
    }
    const tools = [item]
    while (i + 1 < props.items.length && props.items[i + 1].role === 'tool') {
      i += 1
      tools.push(props.items[i])
    }
    const failures = tools
      .filter((tool) => tool.status === 'failed')
      .map((tool) => ({ tool, error: parseToolFailure(tool.text) }))
    out.push({
      kind: 'run',
      run: {
        key: `run-${tools[0].id}`,
        tools,
        failures,
        running: tools.some((tool) => tool.status === 'running' || tool.status === 'proposed'),
      },
    })
  }
  return out
})

function rowKey(row: Row): string {
  return row.kind === 'run' ? row.run.key : `item-${row.item.id}`
}

function isRunOpen(run: RunGroup): boolean {
  return openRuns.value[run.key] ?? false
}

function toggleRun(run: RunGroup) {
  openRuns.value[run.key] = !isRunOpen(run)
}

// A collapsed run only names the failure classes and their counts. Listing all
// ten failed tools here would recreate the wall of cards this view exists to
// remove; the full list is one click away.
function failureSummary(run: RunGroup): string {
  const counts = new Map<string, number>()
  for (const failure of run.failures) {
    counts.set(failure.error.type, (counts.get(failure.error.type) ?? 0) + 1)
  }
  return [...counts.entries()].map(([type, count]) => `${type} ${count}`).join(' · ')
}

const scroller = ref<HTMLElement | null>(null)
const atBottom = ref(true)

function onScroll() {
  const el = scroller.value
  if (!el) return
  atBottom.value = el.scrollHeight - el.scrollTop - el.clientHeight < 48
}

function scrollToEnd(force = false) {
  const el = scroller.value
  if (!el || (!force && !atBottom.value)) return
  el.scrollTop = el.scrollHeight
  atBottom.value = true
}

watch(
  () => props.items.length,
  () => nextTick(() => scrollToEnd()),
)
watch(
  () => props.items[props.items.length - 1]?.text,
  () => nextTick(() => scrollToEnd()),
)

defineExpose({ scrollToEnd })
</script>

<template>
  <div class="thread-wrap">
    <div ref="scroller" class="thread" @scroll="onScroll">
      <SetupGuide
        v-if="needsSetup"
        :state="providerState"
        :message="providerMessage"
        @settings="emit('settings')"
        @recheck="emit('recheck')"
        @login="emit('login')"
      />

      <ChatEmpty v-if="ready && items.length === 0" @pick="emit('pick', $event)" />

      <template v-for="entry in rows" :key="rowKey(entry)">
        <div v-if="entry.kind === 'run'" class="run-group">
          <div class="run-head">
            <UiButton
              size="mini"
              type="text"
              :aria-expanded="isRunOpen(entry.run)"
              @click="toggleRun(entry.run)"
            >
              {{ isRunOpen(entry.run) ? '收起' : '展开' }}运行情况
            </UiButton>
            <StatusTag tone="neutral" :text="`${entry.run.tools.length} 个工具`" />
            <StatusTag
              v-if="entry.run.failures.length"
              tone="danger"
              :text="`${entry.run.failures.length} 个失败`"
            />
            <StatusTag v-if="entry.run.running" tone="info" text="执行中" dot />
          </div>
          <p v-if="!isRunOpen(entry.run) && entry.run.failures.length" class="run-failure-summary">
            <span class="failure-type">失败原因</span>
            <span>{{ failureSummary(entry.run) }}</span>
          </p>
          <div v-if="isRunOpen(entry.run)" class="run-tools">
            <ToolCallCard
              v-for="tool in entry.run.tools"
              :key="tool.id"
              :name="tool.name ?? ''"
              :args="tool.args ?? '{}'"
              :args-bytes="tool.argsBytes ?? 0"
              :args-truncated="tool.argsTruncated ?? false"
              :risk="tool.risk ?? 'read'"
              :status="tool.status ?? 'proposed'"
              :result="tool.text"
            />
          </div>
        </div>
        <ChatMessage
          v-else-if="entry.item.text.trim()"
          :role="entry.item.role === 'user' ? 'user' : 'assistant'"
          :text="entry.item.text"
        />
      </template>

      <p v-if="stopped" class="stopped">已停止</p>

      <div v-if="state === 'connecting'" class="pending">
        <UiSkeleton :animation="true" />
        <UiSkeleton :animation="true" />
      </div>
      <span v-else-if="state === 'streaming'" class="cursor">▍</span>
    </div>

    <div v-if="!atBottom" class="jump">
      <UiButton size="small" @click="scrollToEnd(true)">回到底部</UiButton>
    </div>
  </div>
</template>

<style scoped>
.thread-wrap {
  position: relative;
  display: flex;
  flex: 1;
  min-width: 0;
  min-height: 0;
}

.thread {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-width: 0;
  min-height: 0;
  gap: var(--sp-12);
  overflow-x: hidden;
  overflow-y: auto;
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-1);
}

.thread > * {
  width: 100%;
  max-width: 880px;
  margin-inline: auto;
}

.run-group {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  width: 100%;
  min-width: 0;
}

.run-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.run-failure-summary {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: var(--sp-8);
  margin: 0;
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.failure-type {
  color: rgb(var(--danger-6));
  font-weight: 500;
}

.run-tools {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  width: 100%;
  min-width: 0;
}

.stopped {
  margin: 0;
  font-size: var(--fs-hint);
  color: var(--color-text-3);
}

.cursor {
  align-self: flex-start;
  color: var(--color-text-3);
  animation: blink 1s step-end infinite;
}

.pending {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.jump {
  position: absolute;
  right: var(--sp-16);
  bottom: var(--sp-16);
}

@keyframes blink {
  50% {
    opacity: 0;
  }
}

@media (max-width: 720px) {
  .thread {
    padding: var(--sp-12);
    border-radius: var(--border-radius-large);
  }
}
</style>
