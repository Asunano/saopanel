// The chat stream state machine: one place that knows what a frame means and
// what the page should show. The view stays a renderer.

import { computed, ref } from 'vue'
import {
  AiRequestError,
  approve as approveApi,
  startChat,
  type AiEvent,
  type AiMessage,
} from '../api/ai'
import { findApprovalCard, findToolCard, markApprovalCard } from './approval'
import { readTerminalFields, type ApprovalDecision } from '../types/ai'
import { activeNodeId } from './useNodeContext'

export type ChatState = 'idle' | 'connecting' | 'streaming' | 'waiting_approval' | 'done' | 'error'
type RunOutcome = 'ok' | 'transport_error' | 'server_error'

export interface ChatItem {
  id: number
  role: 'user' | 'assistant' | 'tool' | 'reasoning'
  text: string
  /** reasoning items: when the stream opened and when the answer started. */
  startedAt?: number
  endedAt?: number
  // tool cards only
  cardId?: string
  callId?: string
  name?: string
  args?: string
  argsBytes?: number
  argsTruncated?: boolean
  risk?: string
  status?: 'proposed' | 'running' | 'ok' | 'failed' | 'denied'
}

/** A transcript restored from durable history. */
export interface RestoredChat {
  sessionId: string
  items: ChatItem[]
  model?: string
  provider?: string
}

export interface PendingApproval {
  approvalId: string
  tool: string
  args: string
  argsBytes?: number
  roots: string[]
  risk: string
  node?: string
  callId: string
  // The wire card id and the numeric ChatItem id name the same card. The modal
  // and the decision both use it, never "the first card with this tool name".
  wireCardId?: string
  cardId?: number
}

export interface Banner {
  code: string
  // settings: the operator can fix it; error/fatal: the request failed.
  kind: 'settings' | 'error' | 'fatal'
  title: string
  message: string
  // action is the one button that helps. Key errors offer configuration only;
  // transient failures offer retry only; an expired session offers login.
  action: 'settings' | 'retry' | 'none' | 'login'
  settingsLabel?: string
}

const MAX_ITEMS = 200

// classify turns a wire code into a Chinese, actionable banner. The backend's
// msg stays in the body for the codes that have no better sentence, but it is
// never the headline.
function classify(code: string, msg: string): Banner {
  switch (code) {
    case 'provider_not_configured':
      return {
        code,
        kind: 'settings',
        title: '还没有配置模型',
        message: '填一个 OpenAI 兼容的 Base URL、模型名和 API Key 就能开始对话。',
        action: 'settings',
      }
    case 'provider_base_url_invalid':
      return {
        code,
        kind: 'settings',
        title: '模型地址不完整',
        message: 'Base URL 只填到 /v1，不要带 /chat/completions；例如 https://api.openai.com/v1。',
        action: 'settings',
      }
    case 'provider_key_unreadable':
      return {
        code,
        kind: 'settings',
        title: '已保存的模型 Key 读不出来',
        message: '通常是数据目录里的主密钥丢了，请重新填一次 Key。重试不会修好它。',
        action: 'settings',
        settingsLabel: '去配置',
      }
    case 'provider_unauthorized':
      return {
        code,
        kind: 'settings',
        title: 'API Key 无效',
        message: '上游拒绝了这枚 Key，请到设置里重新填写。重试不会让它通过。',
        action: 'settings',
        settingsLabel: '去配置',
      }
    case 'provider_rate_limited':
      return {
        code,
        kind: 'error',
        title: '请求被上游限流',
        message: '稍等片刻再重试；频繁重试只会让限流更久。',
        action: 'retry',
      }
    case 'provider_timeout':
      return {
        code,
        kind: 'error',
        title: '模型请求超时',
        message: '上游没有在时限内回答，可以重试一次。',
        action: 'retry',
      }
    case 'provider_unreachable':
      return {
        code,
        kind: 'error',
        title: '连不上模型服务',
        message: '请检查 Base URL、网络或代理，然后重试。',
        action: 'retry',
      }
    case 'provider_bad_response':
      return {
        code,
        kind: 'error',
        title: '模型返回了无法识别的响应',
        message: '端点可能不是 OpenAI 兼容接口，或模型名不对；修正后可重试。',
        action: 'retry',
      }
    case 'single_turn_tool_limit':
      return {
        code,
        kind: 'error',
        title: '本轮工具调用达到上限',
        message: '已完成的结果都保留了。可以新开对话继续；本轮已执行很多步骤，达到服务端安全上限。',
        action: 'none',
      }
    case 'session_tool_limit':
      return {
        code,
        kind: 'error',
        title: '当前会话工具调用达到上限',
        message: '这个会话累计执行的工具太多了，新开一个对话可以继续。',
        action: 'none',
      }
    case 'turn_timeout':
      return {
        code,
        kind: 'error',
        title: '本轮执行超时',
        message: '这一轮在时限内没有完成，已经返回的结果会保留；可以把任务拆小后再试。',
        action: 'retry',
      }
    case 'approval_failed':
      return {
        code,
        kind: 'error',
        title: '审批没有送达',
        message: '批准或拒绝没有发送成功，操作尚未执行；请在上面的弹窗里再点一次。',
        action: 'none',
      }
    case 'approval_decision_failed':
      return {
        code,
        kind: 'error',
        title: '审批执行失败',
        message: '服务端没有接受这次批准或拒绝，操作尚未完成；可以在弹窗里重试。',
        action: 'none',
      }
    case 'approval_already_decided':
      return {
        code,
        kind: 'error',
        title: '这次审批已经处理过',
        message: '不能重复批准；请刷新页面确认卡片状态。',
        action: 'none',
      }
    case 'approval_not_found':
      return {
        code,
        kind: 'error',
        title: '找不到待审批操作',
        message: '这张审批卡已经失效，请刷新页面后重新发起操作。',
        action: 'none',
      }
    case 'approval_expired':
      return {
        code,
        kind: 'error',
        title: '审批已经过期',
        message: '这次操作没有执行，也不能再次批准；请重新发起请求。',
        action: 'none',
      }
    case 'approval_session_lost':
      return {
        code,
        kind: 'error',
        title: '审批对应的会话已丢失',
        message: '审批记录还在，但原会话和批次已经不可用，工具没有执行；请重新发起请求。',
        action: 'none',
      }
    case 'provider_list_failed':
      return {
        code,
        kind: 'error',
        title: '读取模型配置失败',
        message: '模型配置这次没有读出来，稍后重试一次。',
        action: 'retry',
      }
    case 'ai_unavailable':
      return {
        code,
        kind: 'fatal',
        title: 'AI 服务不可用',
        message: msg || 'AI 模块没有接线，面板重启或修复配置后再试。',
        action: 'none',
      }
    case 'node_not_found':
      return {
        code,
        kind: 'error',
        title: '所选节点不存在',
        message: msg || '这个节点没有接入当前面板，请在顶部节点选择器里换一个。',
        action: 'none',
      }
    case 'node_offline':
      return {
        code,
        kind: 'error',
        title: '所选节点离线',
        message: msg || '工具调用没有发出。等节点恢复在线，或切换到其他节点后重新发送。',
        action: 'retry',
      }
    case 'node_hub_unavailable':
      return {
        code,
        kind: 'fatal',
        title: '节点服务未接线',
        message: msg || '当前面板没有节点列表；去掉节点选择后可以继续使用最近活跃节点。',
        action: 'none',
      }
    default:
      return {
        code,
        kind: 'error',
        title: '请求失败',
        message: `这次请求没有完成，可以重试。错误码：${code}`,
        action: 'retry',
      }
  }
}

// committedBanner is used once the store accepted the human decision. A later
// failure is not an approval failure, so retry is a new ordinary request.
function committedBanner(code: string): Banner {
  return {
    code,
    kind: 'error',
    title: '审批已执行，后续执行失败',
    message: `这次批准或拒绝已经生效，后面的步骤没有完成。可以重试这次请求，但不要再次批准同一个操作。错误码：${code}`,
    action: 'retry',
  }
}

// One conversation for the whole panel, not one per page: navigating to
// settings and back must keep the transcript and the session id, so every
// ref below lives at module scope and useChatStream only exposes it.
const state = ref<ChatState>('idle')
const items = ref<ChatItem[]>([])
const banner = ref<Banner | null>(null)
const pending = ref<PendingApproval | null>(null)
const approvalBusy = ref(false)
const sessionId = ref<string>('')
const model = ref<string>('')
// Provider that produced `model`. The header compares this against the
// currently selected provider, so switching models never shows the old label.
const modelProvider = ref<string>('')
const stopped = ref(false)

let controller: AbortController | null = null
let counter = 0
let lastUserText = ''
// The node the last message was sent to. Retry must not silently move a failed
// task to a node the operator selected in the meantime.
let lastNodeId = ''
let userStop = false
// The last `error` frame, if any. A stream can close with HTTP 200 and an error
// event; treating that as success is what left a card stuck in `running`.
let lastErrorCode = ''
let lastCommitted = false
let lastDecision: ApprovalDecision = ''
// Approval ids already sent. A double click (or a second click that lands after
// the first request finished) must never send the same decision twice.
const sentDecisions = new Set<string>()

export function useChatStream(activeProviderId: () => string = () => '') {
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

  // textHistory is the small, safe context sent with a message when the
  // server-side in-memory session may be gone. Tool cards are omitted: they
  // contain raw payloads, and a restored conversation only needs its prose.
  function textHistory(omitTrailingUser = false): AiMessage[] {
    const out: AiMessage[] = []
    for (const item of items.value) {
      if (item.role !== 'user' && item.role !== 'assistant') continue
      const content = item.text.trim()
      if (content) out.push({ role: item.role, content })
    }
    if (omitTrailingUser && out.length > 0 && out[out.length - 1].role === 'user') {
      out.pop()
    }
    if (out.length > 24) out.splice(0, out.length - 24)
    let chars = out.reduce((sum, message) => sum + message.content.length, 0)
    while (chars > 16 * 1024 && out.length > 1) {
      chars -= out[0].content.length
      out.shift()
    }
    return out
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
      case 'reasoning':
        onReasoning(String(event.data.text ?? ''))
        break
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
        onDone(event.data)
        break
      default:
        break
    }
  }

  // One thinking block per model call. Deltas append to the open block; the
  // first answer token, a tool call, or the terminal frame closes it, which is
  // what gives the header its "用时 N 秒".
  function onReasoning(text: string) {
    if (!text) return
    let item: ChatItem | undefined
    for (let i = items.value.length - 1; i >= 0; i -= 1) {
      const candidate = items.value[i]
      if (candidate.role === 'reasoning' && candidate.endedAt === undefined) {
        item = candidate
        break
      }
      if (candidate.role === 'user' || candidate.role === 'assistant' || candidate.role === 'tool') break
    }
    if (!item) {
      item = { id: nextId(), role: 'reasoning', text: '', startedAt: Date.now() }
      push(item)
    }
    item.text += text
    state.value = 'streaming'
  }

  function closeReasoning() {
    for (let i = items.value.length - 1; i >= 0; i -= 1) {
      const item = items.value[i]
      if (item.role === 'reasoning') {
        if (item.endedAt === undefined) item.endedAt = Date.now()
        return
      }
      if (item.role === 'user' || item.role === 'assistant' || item.role === 'tool') return
    }
  }

  function onDelta(text: string) {
    if (!text) return
    closeReasoning()
    let item = assistantItem()
    if (!item) {
      item = { id: nextId(), role: 'assistant', text: '' }
      push(item)
    }
    item.text += text
    state.value = 'streaming'
  }

  function onToolCall(data: Record<string, unknown>) {
    closeReasoning()
    const risk = String(data.risk ?? 'read')
    const argsBytes = Number(data.args_bytes ?? 0)
    push({
      id: nextId(),
      role: 'tool',
      text: '',
      cardId: String(data.card_id ?? ''),
      callId: String(data.id ?? ''),
      name: String(data.name ?? ''),
      args: String(data.args ?? '{}'),
      argsBytes,
      argsTruncated: Boolean(data.args_truncated),
      risk,
      // A read runs immediately; a write waits for the human, so its card
      // starts as "proposed" and turns "running" only after approval.
      status: risk === 'read' ? 'running' : 'proposed',
    })
  }

  function onToolResult(data: Record<string, unknown>) {
    const callId = String(data.id ?? '')
    const cardId = String(data.card_id ?? '')
    const item = findToolCard(items.value, cardId, callId)
    if (!item) return
    const summary = String(data.summary ?? '')
    if (data.ok) item.status = 'ok'
    else item.status = /denied/i.test(summary) ? 'denied' : 'failed'
    item.text = summary
  }

  // cardFor and decide share the pure binding in approval.ts: the modal and the
  // decision must name the same ChatItem, not merely the same tool name.
  function cardFor(tool: string, callId: string, cardId: string): ChatItem | undefined {
    return findApprovalCard(items.value, callId, tool, cardId)
  }

  function onApproval(data: Record<string, unknown>) {
    const tool = String(data.tool ?? '')
    const wireCall = String(data.call_id ?? '')
    const wireCard = String(data.card_id ?? '')
    // Prefer the wire card id, then an unambiguous call id. The fallback card's
    // own id is written back into pending, so a later decision cannot hit
    // whichever same-named card happens to be first.
    const card = cardFor(tool, wireCall, wireCard)
    pending.value = {
      approvalId: String(data.approval_id ?? ''),
      tool,
      args: String(data.args ?? '{}'),
      argsBytes: Number(data.args_bytes ?? 0),
      roots: Array.isArray(data.roots) ? (data.roots as string[]) : [],
      risk: card?.risk ?? 'write',
      node: String(data.node ?? ''),
      callId: card?.callId || wireCall,
      wireCardId: card?.cardId || wireCard,
      cardId: card?.id,
    }
    state.value = 'waiting_approval'
  }

  function onError(data: Record<string, unknown>) {
    closeReasoning()
    const code = String(data.code ?? 'error')
    const terminal = readTerminalFields(data)
    lastErrorCode = code
    lastCommitted = terminal.approvalCommitted
    lastDecision = terminal.decision
    banner.value = lastCommitted && code !== 'approval_already_decided'
      ? committedBanner(code)
      : classify(code, String(data.msg ?? ''))
    state.value = 'error'
  }

  function onDone(data: Record<string, unknown>) {
    closeReasoning()
    // The session id is what makes turn two a continuation instead of a new
    // conversation. It arrives on done, including on a failed turn.
    const id = String(data.session_id ?? '')
    if (id) sessionId.value = id
    const terminal = readTerminalFields(data)
    const name = String(data.model ?? '')
    const active = activeProviderId()
    // A late frame from the provider the user just left must not overwrite the
    // model label of the provider that is active now.
    if (name && (!terminal.providerId || !active || terminal.providerId === active)) model.value = name
    if (terminal.providerId === active) modelProvider.value = terminal.providerId
    if (terminal.approvalCommitted) {
      lastCommitted = true
      lastDecision = terminal.decision
      // A done carrying committed=true after an error can confirm what the
      // error frame said; it must not turn a committed failure into proposed.
      if (lastErrorCode === 'approval_already_decided') {
        banner.value = classify(lastErrorCode, '')
      } else if (lastErrorCode) {
        banner.value = committedBanner(lastErrorCode)
      }
    }
    // An error frame is a terminal fact even if a pending approval still exists.
    // Checking banner first prevents onDone from repainting `error` as waiting.
    if (banner.value) {
      state.value = 'error'
      return
    }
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
    if (error instanceof AiRequestError) return classify(error.code, error.message)
    const raw = error instanceof Error ? error.message : ''
    const transport = /fetch|network|load failed/i.test(raw)
    return {
      code: 'error',
      kind: 'error',
      title: transport ? '网络请求失败' : '请求失败',
      message: transport
        ? '请求没有送达服务端，请检查网络或代理后重试。'
        : raw || '请求没有完成，请稍后重试。',
      action: 'retry',
    }
  }

  function open(): AbortController {
    controller = new AbortController()
    return controller
  }

  async function run(events: AsyncGenerator<AiEvent>): Promise<RunOutcome> {
    lastErrorCode = ''
    lastCommitted = false
    lastDecision = ''
    try {
      await consume(events)
      if (lastErrorCode) {
        // HTTP 200, but the server ended the turn with an error event.
        if (state.value === 'connecting' || state.value === 'streaming') state.value = 'error'
        return 'server_error'
      }
      if (state.value === 'connecting') state.value = 'done'
      return 'ok'
    } catch (error) {
      if (error instanceof DOMException && error.name === 'AbortError') {
        if (userStop) stopped.value = true
        state.value = 'idle'
        return 'transport_error'
      }
      banner.value = describe(error)
      state.value = 'error'
      lastErrorCode = error instanceof AiRequestError ? error.code : 'network_error'
      return error instanceof AiRequestError ? 'server_error' : 'transport_error'
    } finally {
      controller = null
      userStop = false
    }
  }

  async function send(message: string) {
    const text = message.trim()
    if (!text || !canSend.value) return
    sentDecisions.clear()
    lastUserText = text
    banner.value = null
    pending.value = null
    stopped.value = false
    // Build before pushing: the current message travels in `message`, not in
    // the history array.
    const history = textHistory()
    lastNodeId = activeNodeId()
    push({ id: nextId(), role: 'user', text })
    state.value = 'connecting'
    await run(startChat(text, sessionId.value || undefined, history, open().signal, lastNodeId))
  }

  // retry re-sends the last user message without adding a second bubble, and
  // drops everything a failed turn produced after that user message: assistant
  // text and tool cards both belong to the failed attempt.
  function dropFailedAnswer() {
    let lastUser = -1
    for (let i = items.value.length - 1; i >= 0; i -= 1) {
      if (items.value[i].role === 'user') {
        lastUser = i
        break
      }
    }
    if (lastUser >= 0) items.value.splice(lastUser + 1)
    pending.value = null
    sentDecisions.clear()
  }

  async function retry() {
    if (!lastUserText || !canSend.value) return
    dropFailedAnswer()
    banner.value = null
    stopped.value = false
    state.value = 'connecting'
    const history = textHistory(true)
    await run(startChat(lastUserText, sessionId.value || undefined, history, open().signal, lastNodeId))
  }

  async function decide(decision: 'approve' | 'deny') {
    const current = pending.value
    if (!current || approvalBusy.value) return
    if (sentDecisions.has(current.approvalId)) return
    sentDecisions.add(current.approvalId)
    approvalBusy.value = true
    // One id, one card: approving the second same-named file.write must not
    // recolour the first one.
    markApprovalCard(items.value, current.cardId, decision)
    banner.value = null
    stopped.value = false
    state.value = 'connecting'
    let outcome: RunOutcome = 'transport_error'
    try {
      outcome = await run(approveApi(current.approvalId, decision, open().signal))
    } finally {
      approvalBusy.value = false
    }
    if (outcome === 'ok') {
      if (pending.value?.approvalId === current.approvalId) pending.value = null
      if (pending.value) state.value = 'waiting_approval'
      else if (!banner.value) state.value = 'done'
      return
    }
    if (lastCommitted) {
      // The decision reached the store. Never rewind this card, even when a
      // later step (advanceBatch, a second approval, pick or the model) failed.
      if (pending.value?.approvalId === current.approvalId) pending.value = null
      const card = items.value.find((entry) => entry.id === current.cardId)
      if (card) {
        // The tool_result frame, when it arrived, is the authoritative status.
        // Only a card still running is settled here; never repaint ok or failed.
        if (lastDecision === 'denied') card.status = 'denied'
        else if (card.status === 'running' || card.status === 'proposed') card.status = 'ok'
      }
      state.value = pending.value ? 'waiting_approval' : 'error'
      return
    }
    if (outcome === 'transport_error') {
      // The request never reached the server: keep the approval, put the card
      // back to proposed, and leave the modal open for a real retry.
      restoreApproval(current, 'approval_failed')
      return
    }
    // HTTP 200 with an `error` frame, or a non-2xx JSON response. A retryable
    // decision failure keeps the modal; a terminal one closes it.
    const code = lastErrorCode
    if (
      code === 'approval_already_decided' ||
      code === 'approval_not_found' ||
      code === 'approval_expired' ||
      code === 'approval_session_lost'
    ) {
      if (pending.value?.approvalId === current.approvalId) pending.value = null
      markApprovalCard(items.value, current.cardId, 'failed')
      state.value = 'error'
      return
    }
    const retryCode = code === 'approval_decision_failed' || code.startsWith('http_')
      ? 'approval_decision_failed'
      : 'approval_failed'
    restoreApproval(current, retryCode)
  }

  // restoreApproval keeps the same pending object and rewinds only the card.
  function restoreApproval(current: PendingApproval, code: string) {
    sentDecisions.delete(current.approvalId)
    if (pending.value?.approvalId === current.approvalId) {
      pending.value = current
      markApprovalCard(items.value, current.cardId, 'reset')
      state.value = 'waiting_approval'
      banner.value = classify(code, '')
    }
  }

  function stop() {
    if (!controller) return
    userStop = true
    controller.abort()
    controller = null
    state.value = 'idle'
  }

  // restore swaps the live transcript for a saved one. History is read-only
  // until the next message; the next send carries its text as context so a
  // panel restart cannot silently drop the conversation.
  function restore(input: RestoredChat) {
    clear()
    const maxID = input.items.reduce((max, item) => Math.max(max, Number(item.id) || 0), 0)
    if (maxID > counter) counter = maxID
    items.value = input.items.map((item) => ({
      ...item,
      id: Number(item.id) || nextId(),
      // A save happens at a terminal state. If an older save caught a running
      // card, show it as completed rather than a spinner that can never end.
      status: item.status === 'running' || item.status === 'proposed' ? 'ok' : item.status,
    }))
    sessionId.value = input.sessionId
    model.value = input.model ?? ''
    modelProvider.value = input.provider ?? ''
    lastUserText = [...items.value].reverse().find((item) => item.role === 'user')?.text ?? ''
    state.value = 'done'
  }

  function clear() {
    userStop = false
    controller?.abort()
    controller = null
    sentDecisions.clear()
    items.value = []
    banner.value = null
    pending.value = null
    sessionId.value = ''
    model.value = ''
    modelProvider.value = ''
    stopped.value = false
    lastUserText = ''
    lastNodeId = ''
    state.value = 'idle'
  }

  return {
    state, items, banner, pending, sessionId, model, modelProvider, stopped, approvalBusy,
    canSend, busy, send, stop, decide, retry, clear, restore,
  }
}
