// Wire fields shared by the terminal `error` and `done` frames, plus the
// additive ones the mode / plan-grant work introduced. Everything here is
// optional on the wire: an older backend omits it and the UI behaves as before,
// so every reader below must return a safe value instead of throwing.

export type ApprovalDecision = 'approved' | 'denied' | ''

export interface TerminalFields {
  approvalCommitted: boolean
  decision: ApprovalDecision
  providerId: string
  pendingApproval: string
}

export function readTerminalFields(data: Record<string, unknown>): TerminalFields {
  const decision = String(data.decision ?? '')
  return {
    approvalCommitted: data.approval_committed === true,
    decision: decision === 'approved' || decision === 'denied' ? decision : '',
    providerId: String(data.provider_id ?? ''),
    pendingApproval: String(data.pending_approval ?? ''),
  }
}

/** `turn` = auto-allow the rest of this turn; `call` = this call only. */
export type ApprovalScope = 'turn' | 'call'

/**
 * The plan carried by an `approval` SSE frame (`plan` is optional on the wire).
 * `mode` is the access mode string the server applied; `expires_at` is only
 * present on newer servers.
 */
export interface ApprovalPlan {
  scope: ApprovalScope
  tools: string[]
  remaining: number
  mode: string
  /** Milliseconds; undefined when the server did not send one. */
  expiresAt?: number
}

/** `pending_approval` of `GET /api/ai/conversations/{id}`. */
export interface PendingApprovalWire {
  approvalId: string
  tool: string
  args: string
  cardId: string
  callId: string
  expiresAt?: number
}

// The server may send a unix timestamp (seconds or milliseconds) or an RFC3339
// string. A value that cannot be read is "no expiry", never "expired now".
function toMillis(value: unknown): number | undefined {
  if (typeof value === 'number' && Number.isFinite(value) && value > 0) {
    return value < 1e12 ? Math.round(value * 1000) : Math.round(value)
  }
  if (typeof value === 'string' && value.trim()) {
    const parsed = Date.parse(value)
    if (!Number.isNaN(parsed)) return parsed
    const numeric = Number(value)
    if (Number.isFinite(numeric) && numeric > 0) return toMillis(numeric)
  }
  return undefined
}

export function readApprovalPlan(value: unknown): ApprovalPlan | null {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null
  const raw = value as Record<string, unknown>
  const tools = Array.isArray(raw.tools)
    ? raw.tools.map((item) => String(item ?? '').trim()).filter(Boolean)
    : []
  const remaining = Number(raw.remaining)
  return {
    scope: raw.scope === 'call' ? 'call' : 'turn',
    tools,
    remaining: Number.isFinite(remaining) && remaining > 0 ? Math.floor(remaining) : 0,
    mode: String(raw.mode ?? ''),
    expiresAt: toMillis(raw.expires_at ?? raw.expiresAt),
  }
}

export function readPendingApproval(value: unknown): PendingApprovalWire | null {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null
  const raw = value as Record<string, unknown>
  const approvalId = String(raw.approval_id ?? raw.approvalId ?? '').trim()
  if (!approvalId) return null
  const argsRaw = raw.args
  const args =
    typeof argsRaw === 'string'
      ? argsRaw
      : argsRaw && typeof argsRaw === 'object'
        ? JSON.stringify(argsRaw)
        : '{}'
  return {
    approvalId,
    tool: String(raw.tool ?? ''),
    args,
    cardId: String(raw.card_id ?? raw.cardId ?? ''),
    callId: String(raw.call_id ?? raw.callId ?? ''),
    expiresAt: toMillis(raw.expires_at ?? raw.expiresAt),
  }
}

export function isApprovalExpired(expiresAt: number | undefined, now = Date.now()): boolean {
  return typeof expiresAt === 'number' && expiresAt > 0 && now >= expiresAt
}

/** One footer button of the approval dialog. */
export interface ApprovalAction {
  decision: 'approve' | 'deny'
  scope: ApprovalScope
  label: string
  primary: boolean
}

/**
 * The footer of the approval dialog. Without a plan there is exactly one
 * approval (this call). A turn plan adds the wide answer in front of it, and a
 * plan whose own scope is `call` keeps the narrow one.
 *
 * Pure on purpose: the button set is a protocol decision, not styling, so it is
 * asserted by .tmp-e2e/ai/modes-check.mjs instead of by clicking a dialog.
 */
export function approvalActions(plan: ApprovalPlan | null | undefined): ApprovalAction[] {
  const deny: ApprovalAction = { decision: 'deny', scope: 'call', label: '拒绝', primary: false }
  const once: ApprovalAction = { decision: 'approve', scope: 'call', label: '批准', primary: true }
  if (!plan || plan.scope === 'call') return [deny, once]
  return [
    deny,
    { decision: 'approve', scope: 'call', label: '仅这次', primary: false },
    { decision: 'approve', scope: 'turn', label: '允许本轮', primary: true },
  ]
}
