<script setup lang="ts">
// The transcript viewport. It owns scrolling and the "jump to bottom" rule;
// the page owns transport. That split is why the page can stay short while
// still following a stream.

import { computed, nextTick, ref, watch } from 'vue'
import { UiButton, UiSkeleton } from '../../../components/ui'
import ChatMessage from '../../../components/ai/ChatMessage.vue'
import ToolCallCard from '../../../components/ai/ToolCallCard.vue'
import { parseToolFailure, type ToolFailure } from '../../../components/ai/toolErrors'
import SetupGuide from './SetupGuide.vue'
import ChatEmpty from './ChatEmpty.vue'
import ReasoningBlock from './ReasoningBlock.vue'
import type { ChatItem, ChatState } from '../../../composables/useChatStream'
import type { ConversationSummary } from '../../../api/ai'
import type { ProviderState } from '../offline'

const props = defineProps<{
  items: ChatItem[]
  state: ChatState
  stopped: boolean
  ready: boolean
  needsSetup: boolean
  providerState: ProviderState
  providerMessage: string
  recent: ConversationSummary[]
  showRecent: boolean
}>()

const emit = defineEmits<{
  settings: []
  recheck: []
  login: []
  pick: [text: string]
  'open-history': [id: string]
  history: []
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
  // A card still waiting for approval in a transcript whose stream is gone can
  // never finish: the row says so instead of spinning forever.
  interrupted: boolean
}

type Row =
  | { kind: 'run'; run: RunGroup }
  | { kind: 'reasoning'; item: ChatItem }
  | { kind: 'item'; item: ChatItem }

const openRuns = ref<Record<string, boolean>>({})

// One turn = one tool run and one reasoning block. The model may narrate
// between tool rounds; folding every tool of the turn into the first run row is
// what stops a 12-tool inspection from printing 12 separate summaries. The same
// merge keeps reasoning to a single folded row whose preview follows the stream.
const rows = computed<Row[]>(() => {
  const out: Row[] = []
  let run: RunGroup | null = null
  let reasoning: ChatItem | null = null
  for (const item of props.items) {
    if (item.role === 'user') {
      run = null
      reasoning = null
      out.push({ kind: 'item', item })
      continue
    }
    if (item.role === 'reasoning') {
      if (reasoning) {
        reasoning.text += '\n' + item.text
        if (item.endedAt) reasoning.endedAt = item.endedAt
      } else {
        reasoning = { ...item }
        out.push({ kind: 'reasoning', item: reasoning })
      }
      continue
    }
    if (item.role === 'tool') {
      if (!run) {
        run = { key: `turn-${item.id}`, tools: [], failures: [], running: false, interrupted: false }
        out.push({ kind: 'run', run })
      }
      run.tools.push(item)
      continue
    }
    out.push({ kind: 'item', item })
  }
  const live =
    props.state === 'connecting' || props.state === 'streaming' || props.state === 'waiting_approval'
  for (const row of out) {
    if (row.kind !== 'run') continue
    row.run.failures = row.run.tools
      .filter((tool) => tool.status === 'failed')
      .map((tool) => ({ tool, error: parseToolFailure(tool.text) }))
    row.run.running = row.run.tools.some(
      (tool) => tool.status === 'running' || tool.status === 'proposed',
    )
    row.run.interrupted = row.run.running && !live
  }
  return out
})

function rowKey(row: Row): string {
  if (row.kind === 'run') return row.run.key
  return `${row.kind}-${row.item.id}`
}

function latestToolName(run: RunGroup): string {
  return run.tools[run.tools.length - 1]?.name ?? ''
}

function isRunOpen(run: RunGroup): boolean {
  return openRuns.value[run.key] ?? false
}

function runTone(run: RunGroup): 'running' | 'failed' | 'interrupted' | 'done' {
  if (run.interrupted) return 'interrupted'
  if (run.running) return 'running'
  if (run.failures.length) return 'failed'
  return 'done'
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

      <ChatEmpty
        v-if="ready && items.length === 0"
        :recent="recent"
        :show-recent="showRecent"
        @pick="emit('pick', $event)"
        @open-history="emit('open-history', $event)"
        @history="emit('history')"
      />

      <template v-for="entry in rows" :key="rowKey(entry)">
        <div v-if="entry.kind === 'run'" class="run-group">
          <button
            type="button"
            class="run-line"
            :aria-expanded="isRunOpen(entry.run)"
            @click="toggleRun(entry.run)"
          >
            <span class="run-dot" :class="runTone(entry.run)" aria-hidden="true" />
            <span class="run-title">{{ entry.run.interrupted ? '已中断' : entry.run.running ? '正在执行' : '执行过程' }}</span>
            <span class="run-count">{{ entry.run.tools.length }} 个工具</span>
            <span class="run-sep" aria-hidden="true">·</span>
            <span v-if="entry.run.interrupted" class="run-failed">未完成</span>
            <span v-else-if="entry.run.running" class="run-latest">{{ latestToolName(entry.run) }}</span>
            <span v-else-if="entry.run.failures.length" class="run-failed">
              {{ entry.run.failures.length }} 个失败
            </span>
            <span v-else class="run-done">完成</span>
            <span v-if="entry.run.running && !entry.run.interrupted" class="run-typing" aria-hidden="true"><i /><i /><i /></span>
            <span class="chev" :class="{ open: isRunOpen(entry.run) }" aria-hidden="true">▸</span>
          </button>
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
        <ReasoningBlock
          v-else-if="entry.kind === 'reasoning'"
          :item="entry.item"
        />
        <ChatMessage
          v-else-if="entry.item.text.trim() || entry.item.attachments?.length"
          :role="entry.item.role === 'user' ? 'user' : 'assistant'"
          :text="entry.item.text"
          :attachments="entry.item.attachments"
        />
      </template>

      <p v-if="stopped" class="stopped">已停止</p>

      <div v-if="state === 'connecting'" class="pending">
        <UiSkeleton :animation="true" />
        <UiSkeleton :animation="true" />
      </div>
      <span v-else-if="state === 'streaming'" class="typing" aria-hidden="true">
        <i /><i /><i />
      </span>
    </div>

    <div v-if="!atBottom" class="jump">
      <UiButton size="small" @click="scrollToEnd(true)">回到底部</UiButton>
    </div>
  </div>
</template>

<style scoped src="./ChatThread.css"></style>
