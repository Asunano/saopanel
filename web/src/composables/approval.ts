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

// findApprovalCard prefers the wire card id, then a call id that names exactly
// one card. Only legacy frames without either fall back to the newest proposed
// card with the same tool — never the first match.
export function findApprovalCard<T extends ApprovalCardLike>(
  items: readonly T[],
  callId: string,
  tool: string,
  cardId = '',
): T | undefined {
  if (cardId) {
    const exact = items.find((entry) => entry.role === 'tool' && entry.cardId === cardId)
    if (exact) return exact
  }
  if (callId) {
    const exact = items.filter((entry) => entry.role === 'tool' && entry.callId === callId)
    if (exact.length === 1) return exact[0]
  }
  for (let i = items.length - 1; i >= 0; i -= 1) {
    const item = items[i]
    if (item.role === 'tool' && item.name === tool && item.status === 'proposed') return item
  }
  return undefined
}

// findToolCard updates the card a tool_result names. A card id is authoritative
// because two calls can share the model's call id. Without a card id, only an
// unambiguous call id is accepted.
export function findToolCard<T extends ApprovalCardLike>(
  items: readonly T[],
  cardId: string,
  callId: string,
): T | undefined {
  if (cardId) {
    const exact = items.find((entry) => entry.role === 'tool' && entry.cardId === cardId)
    if (exact) return exact
  }
  if (!callId) return undefined
  const matches = items.filter((entry) => entry.role === 'tool' && entry.callId === callId)
  return matches.length === 1 ? matches[0] : undefined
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
