// The chat stream state machine: one place that knows what a frame means and
// what the page should show. The view stays a renderer.

import { computed, ref } from 'vue'
import { AiRequestError, approve as approveApi, startChat, type AiEvent } from '../api/ai'

export type ChatState = 'idle' | 'connecting' | 'streaming' | 'waiting_approval' | 'done' | 'error'

export interface ChatItem {
  id: number
  role: 'user' | 'assistant' | 'tool'
  text: string
  // tool cards only
  callId?: string
  name?: string
  args?: string
  risk?: string
  status?: 'proposed' | 'ok' | 'failed' | 'denied'
}

export interface PendingApproval {
  approvalId: string
  tool: string
  args: string
  roots: string[]
}

export interface Banner {
  code: string
  message: string
  // settings: the operator can fix it; fatal: the assistant is unavailable.
  kind: 'settings' | 'fatal' | 'error'
}

const MAX_ITEMS = 200

export function useChatStream() {
  const state = ref<ChatState>('idle')
  const items = ref<ChatItem[]>([])
  const banner = ref<Banner | null>(null)
  const pending = ref<PendingApproval | null>(null)
  const sessionId = ref<string>('')
  const lastError = ref('')

  let controller: AbortController | null = null
  let counter = 0

  const busy = computed(() => state.value === 'connecting' || state.value === 'streaming')
  const canSend = computed(() => !busy.value && state.value !== 'waiting_approval')

  function nextId(): number {
    counter += 1
    return counter
  }

  // push keeps the DOM bounded: the last 200 items are all a person can read
  // in one session, and an unbounded list is a slow tab by lunchtime.
  function push(item: ChatItem) {
    items.value.push(item)
    if (items.value.length > MAX_ITEMS) items.value.splice(0, items.value.length - MAX_ITEMS)
  }

  // assistantItem returns the bubble a delta belongs to, and stops at a tool
  // card: an answer that continues after "the tool ran" is a new bubble, not a
  // sentence glued onto the pre-tool paragraph.
  function assistantItem(): ChatItem | undefined {
    for (let i = items.value.length - 1; i >= 0; i -= 1) {
      const item = items.value[i]
      if (item.role === 'assistant') return item
      if (item.role === 'user' || item.role === 'tool') return undefined
    }
    return undefined
  }

  function onEvent(event: AiEvent) {
    switch (event.name) {
      case 'delta':
        onDelta(String(event.data.text ?? ''))
        break
      case 'tool_call':
        onToolCall(event.data)
        break
      case 'tool_result':
        onToolResult(event.data)
        break
      case 'approval_required':
        onApproval(event.data)
        break
      case 'error':
        onError(event.data)
        break
      case 'done':
        onDone()
        break
      default:
        break
    }
  }

  function onDelta(text: string) {
    if (!text) return
    let item = assistantItem()
    if (!item) {
      item = { id: nextId(), role: 'assistant', text: '' }
      push(item)
    }
    item.text += text
    state.value = 'streaming'
  }

  function onToolCall(data: Record<string, unknown>) {
    push({
      id: nextId(),
      role: 'tool',
      text: '',
      callId: String(data.id ?? ''),
      name: String(data.name ?? ''),
      args: String(data.args ?? '{}'),
      risk: String(data.risk ?? 'read'),
      status: 'proposed',
    })
  }

  function onToolResult(data: Record<string, unknown>) {
    const callId = String(data.id ?? '')
    const item = items.value.find((entry) => entry.callId === callId)
    if (item) {
      item.status = data.ok ? 'ok' : 'failed'
      item.text = String(data.summary ?? '')
    }
  }

  function onApproval(data: Record<string, unknown>) {
    pending.value = {
      approvalId: String(data.approval_id ?? ''),
      tool: String(data.tool ?? ''),
      args: String(data.args ?? '{}'),
      roots: Array.isArray(data.roots) ? (data.roots as string[]) : [],
    }
    state.value = 'waiting_approval'
  }

  function onError(data: Record<string, unknown>) {
    lastError.value = `${String(data.code ?? 'error')}: ${String(data.msg ?? '')}`
    // A failed turn is not a broken panel: the banner carries the code and the
    // conversation stays on screen.
    banner.value = { code: String(data.code ?? 'error'), message: lastError.value, kind: 'error' }
    state.value = 'error'
  }

  function onDone() {
    if (pending.value) {
      state.value = 'waiting_approval'
      return
    }
    state.value = 'done'
  }

  async function consume(events: AsyncGenerator<AiEvent>) {
    for await (const event of events) onEvent(event)
  }

  function describe(error: unknown): Banner {
    if (error instanceof AiRequestError) {
      if (error.code === 'provider_not_configured') {
        return { code: error.code, message: '还没有配置模型：去设置里填 Base URL、模型名和 API Key。', kind: 'settings' }
      }
      if (error.code === 'ai_unavailable') {
        return { code: error.code, message: `AI 不可用：${error.message}`, kind: 'fatal' }
      }
      return { code: error.code, message: error.message, kind: 'error' }
    }
    if (error instanceof DOMException && error.name === 'AbortError') {
      return { code: 'aborted', message: '已停止', kind: 'error' }
    }
    return { code: 'error', message: error instanceof Error ? error.message : '请求失败', kind: 'error' }
  }

  async function run(events: AsyncGenerator<AiEvent>) {
    try {
      await consume(events)
      if (state.value === 'connecting') state.value = 'done'
    } catch (error) {
      if (error instanceof DOMException && error.name === 'AbortError') {
        state.value = 'idle'
        return
      }
      banner.value = describe(error)
      state.value = 'error'
    } finally {
      controller = null
    }
  }

  async function send(message: string) {
    const text = message.trim()
    if (!text || !canSend.value) return
    banner.value = null
    pending.value = null
    push({ id: nextId(), role: 'user', text })
    controller = new AbortController()
    state.value = 'connecting'
    await run(startChat(text, sessionId.value || undefined, controller.signal))
  }

  async function decide(decision: 'approve' | 'deny') {
    const current = pending.value
    if (!current) return
    pending.value = null
    controller = new AbortController()
    state.value = 'connecting'
    await run(approveApi(current.approvalId, decision, controller.signal))
  }

  function stop() {
    controller?.abort()
    state.value = 'idle'
  }

  return { state, items, banner, pending, sessionId, lastError, canSend, busy, send, stop, decide }
}
