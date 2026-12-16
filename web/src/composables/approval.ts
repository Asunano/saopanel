// Card binding for the approval modal and tool results. Pure, so duplicate
// call ids and two same-named file.write cards can be exercised without a
// running transcript.

export interface ApprovalCardLike {
  id: number
  role: string
  cardId?: string
  callId?: string
  name?: string
  status?: string
}

// A terminal card is history. A tool_result or an approval that lands on one
// rewrites a finished turn — that is exactly how a repeated wire card_id used
// to overwrite the previous turn's card.
const TERMINAL = new Set(['ok', 'failed', 'denied'])

/** ChatItem ids the current turn registered (see useChatStream.turnCards). */
export type CardScope = ReadonlySet<number>

// sameCall guards a reused card id: when both sides name a call, they must name
// the same one. A frame without a call id (or a legacy card without one) is not
// contradicted by the other side.
function sameCall(item: ApprovalCardLike, callId: string): boolean {
  return !callId || !item.callId || item.callId === callId
}

function liveCard(item: ApprovalCardLike, scope?: CardScope, callId = ''): boolean {
  if (item.role !== 'tool') return false
  if (item.status && TERMINAL.has(item.status)) return false
  if (!sameCall(item, callId)) return false
  // An empty scope means "no registry for this frame" (a restored draft, a
  // legacy frame). The backward scan below is still better than first match.
  if (scope && scope.size > 0 && !scope.has(item.id)) return false
  return true
}

// findApprovalCard prefers the wire card id, then a call id that names exactly
// one live card. Only legacy frames without either fall back to the newest
// proposed card with the same tool — never the first match, never a finished
// card.
export function findApprovalCard<T extends ApprovalCardLike>(
  items: readonly T[],
  callId: string,
  tool: string,
  cardId = '',
  scope?: CardScope,
): T | undefined {
  if (cardId) {
    for (let i = items.length - 1; i >= 0; i -= 1) {
      const item = items[i]
      if (item.cardId === cardId && liveCard(item, scope, callId)) return item
    }
  }
  if (callId) {
    const exact = items.filter((entry) => entry.callId === callId && liveCard(entry, scope))
    if (exact.length === 1) return exact[0]
  }
  for (let i = items.length - 1; i >= 0; i -= 1) {
    const item = items[i]
    if (item.name === tool && item.status === 'proposed' && liveCard(item, scope)) return item
  }
  return undefined
}

// findToolCard updates the card a tool_result names. A card id is authoritative
// because two calls can share the model's call id. The scan runs backwards so
// the newest live card wins, and a card that already finished is skipped.
// Without a card id, only an unambiguous call id is accepted.
export function findToolCard<T extends ApprovalCardLike>(
  items: readonly T[],
  cardId: string,
  callId: string,
  scope?: CardScope,
): T | undefined {
  if (cardId) {
    for (let i = items.length - 1; i >= 0; i -= 1) {
      const item = items[i]
      if (item.cardId === cardId && liveCard(item, scope, callId)) return item
    }
  }
  if (!callId) return undefined
  const matches = items.filter((entry) => entry.callId === callId && liveCard(entry, scope))
  return matches.length === 1 ? matches[0] : undefined
}

// sameCallID is exported so the live-turn registry applies the same rule as the
// pure finders: a reused card id with a different call id is another call.
export function sameCallID(item: ApprovalCardLike, callId: string): boolean {
  return sameCall(item, callId)
}

// markApprovalCard changes exactly the card named by cardId. reset is the
// failure path: the request never reached the server, so proposed is the truth.
export function markApprovalCard<T extends ApprovalCardLike>(
  items: readonly T[],
  cardId: number | undefined,
  decision: 'approve' | 'deny' | 'reset' | 'failed',
): T | undefined {
  if (cardId === undefined) return undefined
  const card = items.find((entry) => entry.id === cardId)
  if (!card) return undefined
  if (decision === 'reset') card.status = 'proposed'
  else if (decision === 'deny') card.status = 'denied'
  else if (decision === 'failed') card.status = 'failed'
  else card.status = 'running'
  return card
}
