// The chat stream state machine: one place that knows what a frame means and
// what the page should show. The view stays a renderer.

import { computed, ref, watch } from 'vue'
import {
  AiRequestError,
  approve as approveApi,
  startChat,
  type AiEvent,
  type AiMessage,
} from '../api/ai'
import { findApprovalCard, findToolCard, markApprovalCard, sameCallID } from './approval'
import {
  isApprovalExpired,
  readApprovalPlan,
  readPendingApproval,
  readTerminalFields,
  type ApprovalDecision,
  type ApprovalPlan,
  type ApprovalScope,
} from '../types/ai'
import { failureCopyFor } from '../components/ai/toolErrors'
import { accessMode } from './aiModes'
import type { AttachmentRef } from '../api/aiAttachments'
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
  /** User bubbles: the files attached to this message (P9-6). */
  attachments?: AttachmentRef[]
}

/** A transcript restored from durable history. */
export interface RestoredChat {
  sessionId: string
  items: ChatItem[]
  model?: string
  provider?: string
  /** Server draft state; streaming/interrupted must not look like a finished chat. */
  status?: 'streaming' | 'done' | 'error' | 'interrupted'
  /** `pending_approval` of the stored conversation: a write that outlived its
   * stream. It is an offer, not a lock — the composer stays usable. */
  pendingApproval?: unknown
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
  /** Plan grant offered by newer servers; absent means one-call approval. */
  plan?: ApprovalPlan | null
}

/** A `pending_approval` recovered from a saved conversation. */
export interface RevivedApproval {
  approvalId: string
  tool: string
  callId: string
  cardId: string
  expiresAt?: number
}

/** `grant_used`: how many calls this turn's plan has auto-allowed. */
export interface GrantUsage {
  planId: string
  tool: string
  count: number
  remaining: number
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
    default: {
      // Modes, plan grants and the session budget already have Chinese,
      // actionable copy next to the cards; reuse it instead of duplicating.
      const copy = failureCopyFor(code)
      if (copy) {
        return { code, kind: 'error', title: copy.type, message: copy.message, action: 'none' }
      }
      return {
        code,
        kind: 'error',
        title: '请求失败',
        message: `这次请求没有完成，可以重试。错误码：${code}`,
        action: 'retry',
      }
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
// `grant_used` frames of the running turn. A counter, not a dialog: the whole
// point of a plan grant is that the operator is not asked again.
const grantUsed = ref<GrantUsage | null>(null)
// A `pending_approval` read back from history. It never sets `waiting_approval`,
// so the composer stays usable; answering it is optional.
const revived = ref<RevivedApproval | null>(null)
const sessionId = ref<string>('')
const model = ref<string>('')
// Provider that produced `model`. The header compares this against the
// currently selected provider, so switching models never shows the old label.
const modelProvider = ref<string>('')
const stopped = ref(false)
// Bumped only when a live stream ends in `done`. History saves on this counter,
// so restoring a transcript, stopping a turn or failing one never rewrites the
// server draft with a browser-side snapshot.
const turnDone = ref(0)
// The turn counter that already reached the server. turnDone > turnSaved means
// "a finished turn is not in the history yet": the page saves it. The flag
// lives next to the stream (module scope) so a turn that finished while the
// operator was on another page is still saved when they come back.
const turnSaved = ref(0)

let controller: AbortController | null = null
let counter = 0
// wire card id -> ChatItem.id, only for the cards the current turn created. A
// wire id is unique inside one server session, and a session restarts its
// sequence at card_1 after its TTL, so a result must bind through this
// registry instead of "the first card with this id". decide() keeps it: an
// approval resumes the same turn; send/retry/clear/restore start a new one.
let turnCards = new Map<string, number>()
let lastUserText = ''
// The files of the last message. Retry resends the same ids: the upload is
// already on the pinned node and must not disappear because the model failed.
let lastAttachmentIds: string[] = []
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

// A full reload destroys the module-scope transcript. Persist a bounded draft so
// the in-flight answer survives the refresh and can be shown as "interrupted"
// instead of an empty chat. History remains the durable source for finished
// turns; this snapshot only bridges the gap while a turn is running.
const DRAFT_KEY = 'saopanel.ai.draft.v1'
const DRAFT_TTL_MS = 24 * 60 * 60 * 1000
const DRAFT_MAX_ITEMS = 80

interface ChatDraft {
  v: 1
  updatedAt: number
  state: ChatState
  sessionId: string
  model: string
  modelProvider: string
  items: ChatItem[]
  pending: PendingApproval | null
  lastUserText: string
  lastNodeId: string
  lastAttachmentIds: string[]
}

let draftTimer: number | undefined

function storage(): Storage | null {
  try {
    return typeof window === 'undefined' ? null : window.localStorage
  } catch {
    return null
  }
}

function removeDraft() {
  if (draftTimer) {
    window.clearTimeout(draftTimer)
    draftTimer = undefined
  }
  try {
    storage()?.removeItem(DRAFT_KEY)
  } catch {
    // Storage can be unavailable in private mode; the stream still works.
  }
}

function saveDraftNow() {
  const target = storage()
  if (!target) return
  if (!items.value.length) {
    removeDraft()
    return
  }
  const bounded = items.value.slice(-DRAFT_MAX_ITEMS).map((item) => ({
    ...item,
    text: item.text.length > 100_000 ? item.text.slice(0, 100_000) : item.text,
    args: item.args && item.args.length > 40_000 ? item.args.slice(0, 40_000) : item.args,
  }))
  const draft: ChatDraft = {
    v: 1,
    updatedAt: Date.now(),
    state: state.value,
    sessionId: sessionId.value,
    model: model.value,
    modelProvider: modelProvider.value,
    items: bounded,
    pending: pending.value,
    lastUserText,
    lastNodeId,
    lastAttachmentIds,
  }
  try {
    target.setItem(DRAFT_KEY, JSON.stringify(draft))
  } catch {
    // A quota failure must not break the live stream; history still saves on
    // the terminal frame.
  }
}

function scheduleDraftSave() {
  if (typeof window === 'undefined') return
  if (draftTimer) window.clearTimeout(draftTimer)
  draftTimer = window.setTimeout(saveDraftNow, 350)
}

function loadDraft(): ChatDraft | null {
  try {
    const raw = storage()?.getItem(DRAFT_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as ChatDraft
    if (!parsed || parsed.v !== 1 || !Array.isArray(parsed.items) || !parsed.items.length) return null
    if (Date.now() - Number(parsed.updatedAt) > DRAFT_TTL_MS) {
      storage()?.removeItem(DRAFT_KEY)
      return null
    }
    return parsed
  } catch {
    return null
  }
}

// resetTurnCards starts a new turn's registry. Every entry point that begins a
// new turn (send/retry/clear/restore) calls it; decide() deliberately does not.
function resetTurnCards() {
  turnCards = new Map()
}

// liveTurnIDs is the scope handed to the pure card finders: only a card this
// turn registered may receive a result or an approval. undefined means "no
// registry" (a restored draft, a legacy frame), where the finder still scans
// backwards and skips finished cards.
function liveTurnIDs(): ReadonlySet<number> | undefined {
  if (!turnCards.size) return undefined
  return new Set(turnCards.values())
}

function cardForWire(wireCard: string, callId = ''): ChatItem | undefined {
  if (!wireCard) return undefined
  const id = turnCards.get(wireCard)
  if (id === undefined) return undefined
  const card = items.value.find((item) => item.id === id)
  // A duplicated wire id shares its registry slot; the call id is what tells
  // the two frames apart, so a mismatch means "not this card".
  if (!card || !sameCallID(card, callId)) return undefined
  return card
}

export function useChatStream(activeProviderId: () => string = () => '') {
  const busy = computed(() => state.value === 'connecting' || state.value === 'streaming')
  const canSend = computed(() => !busy.value && state.value !== 'waiting_approval')

  // Every token mutates items; the deep watch coalesces to one write per 350ms
  // per tick, and beforeunload flushes the last partial text synchronously.
  watch(
    [items, state, pending, sessionId, model, modelProvider],
    () => scheduleDraftSave(),
    { deep: true },
  )

  function nextId(): number {
    counter += 1
    return counter
  }

  // push keeps the DOM bounded: the last 200 items are all a person can read
  // in one session, and an unbounded list is a slow tab by lunchtime.
  function push(item: ChatItem) {
    items.value.push(item)
    if (items.value.length > MAX_ITEMS) {
      items.value.splice(0, items.value.length - MAX_ITEMS)
      // A trimmed card can never receive its result; drop it from the registry
      // so a later frame cannot resolve to a ChatItem that no longer exists.
      const live = new Set(items.value.map((entry) => entry.id))
      for (const [wire, id] of turnCards) if (!live.has(id)) turnCards.delete(wire)
    }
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
      case 'session':
        onSession(event.data)
        break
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
      case 'grant_used':
        onGrantUsed(event.data)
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

  // The server announces the session in the X-AI-Session response header,
  // which stream() turns into a synthetic `session` frame before the first SSE
  // frame. Persist it immediately (not on the 350ms debounce) so a reload in
  // the middle of an answer still finds the conversation instead of starting
  // a new one.
  function onSession(data: Record<string, unknown>) {
    const id = String(data.session_id ?? '')
    if (!id) return
    sessionId.value = id
    saveDraftNow()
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

  // registerCardId returns the wire id this turn will use for a card. The
  // server mints card_<epoch>_<n>, but an older server (or a sequence that
  // restarted) can repeat card_1 inside one turn; the repeat is renamed locally
  // so its result cannot overwrite the first card.
  function registerCardId(wire: string): string {
    if (!wire) return ''
    if (!turnCards.has(wire)) return wire
    let n = 2
    let next = `${wire}_dup${n}`
    while (turnCards.has(next)) {
      n += 1
      next = `${wire}_dup${n}`
    }
    console.warn(`[ai] duplicate card_id "${wire}" in one turn; renamed to "${next}"`)
    return next
  }

  function onToolCall(data: Record<string, unknown>) {
    closeReasoning()
    const risk = String(data.risk ?? 'read')
    const argsBytes = Number(data.args_bytes ?? 0)
    const cardId = registerCardId(String(data.card_id ?? ''))
    const item: ChatItem = {
      id: nextId(),
      role: 'tool',
      text: '',
      cardId,
      callId: String(data.id ?? ''),
      name: String(data.name ?? ''),
      args: String(data.args ?? '{}'),
      argsBytes,
      argsTruncated: Boolean(data.args_truncated),
      risk,
      // A read runs immediately; a write waits for the human, so its card
      // starts as "proposed" and turns "running" only after approval.
      status: risk === 'read' ? 'running' : 'proposed',
    }
    push(item)
    if (cardId) turnCards.set(cardId, item.id)
  }

  function onToolResult(data: Record<string, unknown>) {
    const callId = String(data.id ?? '')
    const cardId = String(data.card_id ?? '')
    const summary = String(data.summary ?? '')
    const ok = Boolean(data.ok)
    const status = ok ? 'ok' : /denied/i.test(summary) ? 'denied' : 'failed'
    // The registry is authoritative: it names the card this turn created, so a
    // card_1 restored from an older turn can never receive this result.
    const card = cardForWire(cardId, callId) ?? findToolCard(items.value, cardId, callId, liveTurnIDs())
    if (!card) {
      // The tool ran but no card names it: the tool_call frame was lost, or the
      // transcript was trimmed past it. Warn and show the result on a synthetic
      // card instead of dropping it and leaving the turn looking unfinished.
      console.warn(
        `[ai] tool_result without a card: card_id="${cardId}" id="${callId}" name="${String(data.name ?? '')}"`,
      )
      const item: ChatItem = {
        id: nextId(),
        role: 'tool',
        text: summary,
        cardId,
        callId,
        name: String(data.name ?? ''),
        args: '{}',
        risk: 'read',
        status,
      }
      push(item)
      if (cardId) turnCards.set(cardId, item.id)
      return
    }
    card.status = status
    card.text = summary
  }

  // cardFor and decide share the pure binding in approval.ts: the modal and the
  // decision must name the same ChatItem, not merely the same tool name.
  function cardFor(tool: string, callId: string, cardId: string): ChatItem | undefined {
    return cardForWire(cardId, callId) ??
      findApprovalCard(items.value, callId, tool, cardId, liveTurnIDs())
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
      // Absent on a one-call approval (older server, or a destructive tool that
      // never joins a plan), which the modal renders as the single-call dialog.
      plan: readApprovalPlan(data.plan),
    }
    state.value = 'waiting_approval'
  }

  // A plan grant auto-allows the rest of the turn's writes. Showing the count
  // is the whole feedback loop: no modal, no card flip, just "N calls allowed
  // by plan X".
  function onGrantUsed(data: Record<string, unknown>) {
    const planId = String(data.plan_id ?? '')
    const remaining = Number(data.remaining)
    const previous = grantUsed.value
    const samePlan = !!previous && (!planId || !previous.planId || previous.planId === planId)
    grantUsed.value = {
      planId: planId || previous?.planId || '',
      tool: String(data.tool ?? ''),
      count: (samePlan ? previous.count : 0) + 1,
      remaining: Number.isFinite(remaining) && remaining > 0 ? Math.floor(remaining) : 0,
    }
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
      // The operator already answered this approval and the decision was sent,
      // so the done frame closes the turn: the write ran (or was denied) and
      // the transcript is complete. A second approval in the same batch brings
      // its own pending id, and that one is still waiting.
      if (!sentDecisions.has(pending.value.approvalId)) {
        state.value = 'waiting_approval'
        return
      }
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
      // Only a live turn that actually finished is worth saving; restore() and
      // the error/idle paths never bump this counter.
      if (state.value === 'done') turnDone.value += 1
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

  async function send(message: string, attachments: AttachmentRef[] = []) {
    const text = message.trim()
    if (!text || !canSend.value) return
    resetTurnCards()
    sentDecisions.clear()
    lastUserText = text
    banner.value = null
    pending.value = null
    grantUsed.value = null
    revived.value = null
    stopped.value = false
    // Build before pushing: the current message travels in `message`, not in
    // the history array.
    const history = textHistory()
    lastNodeId = activeNodeId()
    lastAttachmentIds = attachments.map((item) => item.id)
    push({ id: nextId(), role: 'user', text, ...(attachments.length ? { attachments } : {}) })
    state.value = 'connecting'
    await run(startChat(text, sessionId.value || undefined, history, open().signal, lastNodeId,
      lastAttachmentIds, accessMode.value))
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
    resetTurnCards()
    dropFailedAnswer()
    banner.value = null
    grantUsed.value = null
    revived.value = null
    stopped.value = false
    state.value = 'connecting'
    const history = textHistory(true)
    await run(startChat(lastUserText, sessionId.value || undefined, history, open().signal, lastNodeId,
      lastAttachmentIds, accessMode.value))
  }

  async function decide(decision: 'approve' | 'deny', scope: ApprovalScope = 'call') {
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
    // Close the approval modal as soon as the decision is sent: the continuation
    // can stream for minutes and the modal must not look stuck while it runs.
    // A request that never reached the server reopens it via restoreApproval.
    pending.value = null
    let outcome: RunOutcome = 'transport_error'
    try {
      // scope=turn allows the rest of this turn's plan; call is one call. A
      // denial is never a grant, so it always travels as `call`.
      outcome = await run(approveApi(
        current.approvalId,
        decision,
        decision === 'approve' ? scope : 'call',
        open().signal,
      ))
    } catch {
      // A thrown transport error must not leave the approval in sentDecisions:
      // otherwise every later click is ignored and the modal has no escape.
      restoreApproval(current, 'approval_failed')
      return
    } finally {
      approvalBusy.value = false
    }
    // `pending` was cleared when the decision was sent; events handled while
    // awaiting may have installed the next approval, so read it through a
    // function to defeat the stale null narrowing.
    const livePending = (): PendingApproval | null => pending.value
    if (outcome === 'ok') {
      if (livePending()?.approvalId === current.approvalId) pending.value = null
      if (livePending()) state.value = 'waiting_approval'
      else if (!banner.value) state.value = 'done'
      return
    }
    if (lastCommitted) {
      // The decision reached the store. Never rewind this card, even when a
      // later step (advanceBatch, a second approval, pick or the model) failed.
      if (livePending()?.approvalId === current.approvalId) pending.value = null
      const card = items.value.find((entry) => entry.id === current.cardId)
      if (card) {
        // The tool_result frame, when it arrived, is the authoritative status.
        // Only a card still running is settled here; never repaint ok or failed.
        if (lastDecision === 'denied') card.status = 'denied'
        else if (card.status === 'running' || card.status === 'proposed') card.status = 'ok'
      }
      state.value = livePending() ? 'waiting_approval' : 'error'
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
      if (livePending()?.approvalId === current.approvalId) pending.value = null
      markApprovalCard(items.value, current.cardId, 'failed')
      state.value = 'error'
      return
    }
    const retryCode = code === 'approval_decision_failed' || code.startsWith('http_')
      ? 'approval_decision_failed'
      : 'approval_failed'
    restoreApproval(current, retryCode)
  }

  // decideRevived answers the approval a saved conversation still carries. It
  // is always scope=call: the operator never saw a plan dialog, so there is no
  // turn-wide grant to inherit, and a grant is exactly what must not be
  // invented on the client.
  async function decideRevived(decision: 'approve' | 'deny') {
    const current = revived.value
    if (!current || approvalBusy.value) return
    approvalBusy.value = true
    banner.value = null
    stopped.value = false
    // restore() prefixes stored card ids, so the wire card_id of the approval
    // will not match; the call id is what names the same card.
    const card = items.value.find(
      (item) =>
        item.role === 'tool' &&
        (item.cardId === current.cardId ||
          (!!current.callId && item.callId === current.callId)),
    )
    markApprovalCard(items.value, card?.id, decision)
    revived.value = null
    state.value = 'connecting'
    try {
      await run(approveApi(current.approvalId, decision, 'call', open().signal))
    } finally {
      approvalBusy.value = false
    }
    // A spent or rejected approval leaves a card that can never finish.
    if (lastErrorCode && card && card.status === 'running') card.status = 'failed'
  }

  // restoreApproval keeps the same pending object and rewinds only the card.
  function restoreApproval(current: PendingApproval, code: string) {
    sentDecisions.delete(current.approvalId)
    // The modal was closed optimistically when the decision was sent, so a
    // request that never reached the server reopens it here. A newer approval
    // that arrived meanwhile must not be overwritten.
    if (!pending.value || pending.value.approvalId === current.approvalId) {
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
    const interrupted = input.status === 'streaming' || input.status === 'interrupted'
    const maxID = input.items.reduce((max, item) => Math.max(max, Number(item.id) || 0), 0)
    if (maxID > counter) counter = maxID
    let unfinished = 0
    items.value = input.items.map((item) => {
      const id = Number(item.id) || nextId()
      // A running card can never finish once its stream is gone, and it is not
      // a success either: show it as failed. A proposed write never started —
      // it stays proposed, so the card still says "等待确认" instead of "已执行".
      const status = item.status === 'running' ? 'failed' : item.status
      if (item.status === 'running' || item.status === 'proposed') unfinished += 1
      return {
        ...item,
        id,
        // History ids belong to another session: prefix them so a new turn's
        // card_1 can never bind to a card restored from an older turn.
        cardId: item.cardId ? `hist:${item.cardId}:${id}` : item.cardId,
        status,
      }
    })
    sessionId.value = input.sessionId
    model.value = input.model ?? ''
    modelProvider.value = input.provider ?? ''
    lastUserText = [...items.value].reverse().find((item) => item.role === 'user')?.text ?? ''
    // A stored pending approval outlives its stream (a panel restart, a closed
    // tab). It is an offer, not a lock: the composer stays usable and the strip
    // above it answers with scope=call. An expired one is only a sentence.
    const stored = readPendingApproval(input.pendingApproval)
    const storedExpired = !!stored && isApprovalExpired(stored.expiresAt)
    if (stored && !storedExpired) {
      revived.value = {
        approvalId: stored.approvalId,
        tool: stored.tool,
        callId: stored.callId,
        cardId: stored.cardId,
        expiresAt: stored.expiresAt,
      }
    }
    if (storedExpired) {
      state.value = 'done'
      banner.value = {
        code: 'approval_expired',
        kind: 'settings',
        title: '审批已过期',
        message: '这次审批已经过期，操作没有执行，可以重新发起。',
        action: 'none',
      }
    } else if (stored) {
      // Nothing is blocked: the strip offers 批准 / 拒绝, the next message works.
      state.value = 'done'
      banner.value = null
    } else if (interrupted) {
      state.value = 'error'
      banner.value = {
        code: 'stream_interrupted',
        kind: 'error',
        title: '上次回复中断',
        message: '服务端已保存已收到的内容；连接在完成前断开，可以继续查看或重新发送。',
        action: 'none',
      }
    } else if (unfinished > 0) {
      // The turn ended while a write still waited for approval: the approval is
      // gone with the server session, so say so instead of pretending it ran.
      state.value = 'done'
      banner.value = {
        code: 'approval_interrupted',
        kind: 'settings',
        title: '有操作停在审批中',
        message: `这段对话有 ${unfinished} 个工具调用没有执行完（等待审批或执行中被中断），服务端会话已结束；需要时请重新发起。`,
        action: 'none',
      }
    } else {
      state.value = 'done'
      banner.value = null
    }
    // No save here: restoring a transcript must not rewrite the server draft.
    scheduleDraftSave()
  }

  function restoreDraft(): boolean {
    // Only a fresh page has an empty module state. A route remount already has
    // the live transcript and may still have a running controller; never
    // overwrite it with the localStorage snapshot.
    if (items.value.length || state.value !== 'idle') return false
    const draft = loadDraft()
    if (!draft || !draft.items.length) return false
    clear()
    const maxID = draft.items.reduce((max, item) => Math.max(max, Number(item.id) || 0), 0)
    if (maxID > counter) counter = maxID
    const waiting = draft.state === 'waiting_approval' && !!draft.pending
    items.value = draft.items.map((item) => ({
      ...item,
      id: Number(item.id) || nextId(),
      // A running card lost its stream; a proposed write never started and keeps
      // saying "等待确认" (the banner explains that the approval is gone).
      status: item.status === 'running' && !waiting ? 'failed' : item.status,
    }))
    sessionId.value = draft.sessionId
    model.value = draft.model
    modelProvider.value = draft.modelProvider
    pending.value = waiting ? draft.pending : null
    // The approval resumes this turn, so its card is registered again: the
    // tool_result of the resumed stream must bind to the card the operator saw.
    if (waiting && draft.pending?.wireCardId && draft.pending.cardId !== undefined) {
      turnCards.set(draft.pending.wireCardId, draft.pending.cardId)
    }
    lastUserText = draft.lastUserText
    lastNodeId = draft.lastNodeId
    lastAttachmentIds = Array.isArray(draft.lastAttachmentIds) ? draft.lastAttachmentIds : []
    stopped.value = false
    if (waiting) {
      state.value = 'waiting_approval'
      banner.value = null
    } else if (draft.state === 'connecting' || draft.state === 'streaming') {
      state.value = 'error'
      banner.value = {
        code: 'stream_interrupted',
        kind: 'error',
        title: '回复已中断',
        message: '页面刷新导致连接断开；已保留收到的内容，可以继续查看或重新发送。',
        action: 'none',
      }
    } else {
      state.value = 'done'
      banner.value = null
    }
    scheduleDraftSave()
    return true
  }

  // markTurnSaved records that the history store has the given turn. The turn
  // number is passed in because a new turn can finish while the previous save
  // is still in flight; marking the newer one would skip its own save.
  function markTurnSaved(turn: number) {
    if (turn > turnSaved.value) turnSaved.value = turn
  }

  function clear() {
    removeDraft()
    resetTurnCards()
    userStop = false
    controller?.abort()
    controller = null
    sentDecisions.clear()
    items.value = []
    banner.value = null
    pending.value = null
    grantUsed.value = null
    revived.value = null
    sessionId.value = ''
    model.value = ''
    modelProvider.value = ''
    stopped.value = false
    lastUserText = ''
    lastAttachmentIds = []
    lastNodeId = ''
    // A new conversation starts with nothing to save: the pending turn is
    // abandoned here, so the page does not write an empty transcript later.
    turnSaved.value = turnDone.value
    state.value = 'idle'
  }

  // adoptSession binds the browser to the id an attachment upload minted, so the
  // first message continues that conversation instead of starting a second one.
  function adoptSession(id: string) {
    if (!id || sessionId.value) return
    sessionId.value = id
  }

  return {
    state, items, banner, pending, sessionId, model, modelProvider, stopped, approvalBusy,
    grantUsed, revived,
    turnDone, turnSaved, markTurnSaved,
    canSend, busy, send, stop, decide, decideRevived, retry, clear, restore, restoreDraft,
    saveDraftNow, adoptSession,
  }
}
