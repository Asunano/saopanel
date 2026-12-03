// The AI endpoints, and the only place that talks to them.
//
// EventSource cannot POST, and both endpoints need a body (a message, an
// approval decision) plus an AbortSignal, so the stream is read from
// fetch's ReadableStream and framed by hand. One parser, two methods.
//
// A non-2xx answer arrives as JSON (503 ai_unavailable, 409
// provider_not_configured, 422 args_invalid) and is thrown as AiRequestError so
// the view can show a banner instead of an empty answer.

export interface AiEvent {
  name: string
  data: Record<string, unknown>
}

export class AiRequestError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message)
  }
}

/** One request, streamed. Yields every SSE frame until the server closes. */
async function* stream(path: string, body: unknown, signal?: AbortSignal): AsyncGenerator<AiEvent> {
  const response = await fetch(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    signal,
  })
  if (!response.ok) throw await failure(response)
  if (!response.body) throw new AiRequestError(response.status, 'no_stream', '响应没有可读取的流')

  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })
      let cut = buffer.indexOf('\n\n')
      while (cut >= 0) {
        const frame = parseFrame(buffer.slice(0, cut))
        buffer = buffer.slice(cut + 2)
        if (frame) yield frame
        cut = buffer.indexOf('\n\n')
      }
    }
  } finally {
    reader.releaseLock()
  }
}

function parseFrame(raw: string): AiEvent | null {
  let name = 'message'
  const data: string[] = []
  for (const line of raw.split('\n')) {
    if (line.startsWith(':')) continue // heartbeat comment
    if (line.startsWith('event: ')) name = line.slice(7).trim()
    else if (line.startsWith('data: ')) data.push(line.slice(6))
  }
  if (data.length === 0) return null
  try {
    return { name, data: JSON.parse(data.join('\n')) as Record<string, unknown> }
  } catch {
    return { name, data: { raw: data.join('\n') } }
  }
}

async function failure(response: Response): Promise<AiRequestError> {
  let code = `http_${response.status}`
  let message = response.statusText || '请求失败'
  try {
    const body = (await response.json()) as { error?: { code?: string; msg?: string } }
    if (body.error?.code) code = body.error.code
    if (body.error?.msg) message = body.error.msg
  } catch {
    // A proxy answered with HTML; the status is all we have.
  }
  return new AiRequestError(response.status, code, message)
}

/** Start (or continue) a conversation. `history` is only used when the server
 * has already forgotten the in-memory session; the backend ignores it otherwise. */
export interface AiMessage {
  role: string
  content: string
}

export function startChat(
  message: string,
  sessionId: string | undefined,
  history: AiMessage[] = [],
  signal?: AbortSignal,
  nodeId = '',
) {
  return stream('/api/ai/chat', {
    message,
    session_id: sessionId,
    ...(history.length ? { messages: history } : {}),
    ...(nodeId ? { node_id: nodeId } : {}),
  }, signal)
}

/** Answer a pending approval; the same stream continues the turn. */
export function approve(approvalId: string, decision: 'approve' | 'deny', signal?: AbortSignal) {
  return stream('/api/ai/approve', { approval_id: approvalId, decision }, signal)
}

// ---------------------------------------------------------------------------
// Model configuration (settings page). The server answers masked rows only:
// there is no endpoint that returns a plaintext key.
// ---------------------------------------------------------------------------

export interface Provider {
  id: string
  /** Channel that owns the endpoint and key; models group under it. */
  channel_id?: string
  channel_name?: string
  kind: string
  base_url: string
  model: string
  /** Masked key, e.g. "sk-****1234"; empty for a keyless provider. */
  key: string
  key_last4: string
  enabled: boolean
  /** Computed by the server from base_url; false means only disable/delete. */
  base_url_valid: boolean
  /** auto | on | off */
  thinking: 'auto' | 'on' | 'off'
  /** '', low, medium, high, xhigh, max */
  reasoning_effort: string
  /** 0 = the panel's default context budget. */
  context_tokens: number
  /** 0 = no output cap. */
  max_output_tokens: number
}

export interface ProviderInput {
  id?: string
  kind: string
  base_url: string
  model: string
  /** Plaintext on the wire only; empty keeps the stored key. */
  key?: string
  enabled?: boolean
  thinking?: Provider['thinking']
  reasoning_effort?: string
  context_tokens?: number
  max_output_tokens?: number
}

// ---------------------------------------------------------------------------
// Channels and models. A channel is one endpoint + one key; the models behind
// it are rows under that channel, so adding five models asks for the key once.
// ---------------------------------------------------------------------------

export interface AiModel {
  id: string
  channel_id: string
  model: string
  display_name: string
  enabled: boolean
  thinking: 'auto' | 'on' | 'off'
  reasoning_effort: string
  context_tokens: number
  max_output_tokens: number
}

export interface AiChannel {
  id: string
  name: string
  kind: string
  base_url: string
  /** Masked: "sk-****1234" or "" for a keyless channel. */
  key: string
  key_last4: string
  base_url_valid: boolean
  models: AiModel[]
}

export interface ChannelInput {
  id?: string
  name: string
  kind: string
  base_url: string
  /** Plaintext on the wire only; empty keeps the stored key. */
  key?: string
}

export interface ChannelModelInput {
  model: string
  display_name?: string
}

export interface ModelPatch {
  display_name?: string
  enabled?: boolean
  thinking?: AiModel['thinking']
  reasoning_effort?: string
  context_tokens?: number
  max_output_tokens?: number
}

export async function listChannels(): Promise<{ channels: AiChannel[]; active_model_id: string }> {
  const body = await json<{ channels?: AiChannel[]; active_model_id?: string }>(
    await fetch('/api/ai/channels', { credentials: 'same-origin' }),
  )
  return { channels: body.channels ?? [], active_model_id: body.active_model_id ?? '' }
}

export async function saveChannel(input: ChannelInput): Promise<AiChannel> {
  const body = await json<{ channel: AiChannel }>(
    await fetch('/api/ai/channels', {
      method: 'PUT',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
  )
  return body.channel
}

export async function deleteChannel(id: string): Promise<void> {
  await json<{ ok: boolean }>(
    await fetch(`/api/ai/channels/${encodeURIComponent(id)}`, {
      method: 'DELETE',
      credentials: 'same-origin',
    }),
  )
}

/** List the upstream models. `id` reads the saved key; the draft form uses `key`. */
export async function fetchChannelModels(input: {
  id?: string
  kind?: string
  base_url?: string
  key?: string
}): Promise<string[]> {
  const body = await json<{ models?: string[] }>(
    await fetch('/api/ai/channels/models', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
  )
  return body.models ?? []
}

export async function addChannelModels(
  channelId: string,
  models: ChannelModelInput[],
): Promise<AiChannel> {
  const body = await json<{ channel: AiChannel }>(
    await fetch(`/api/ai/channels/${encodeURIComponent(channelId)}/models`, {
      method: 'PUT',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ models }),
    }),
  )
  return body.channel
}

export async function updateModel(id: string, patch: ModelPatch): Promise<AiModel> {
  const body = await json<{ model: AiModel }>(
    await fetch(`/api/ai/models/${encodeURIComponent(id)}`, {
      method: 'PUT',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(patch),
    }),
  )
  return body.model
}

export async function deleteModel(id: string): Promise<void> {
  await json<{ ok: boolean }>(
    await fetch(`/api/ai/models/${encodeURIComponent(id)}`, {
      method: 'DELETE',
      credentials: 'same-origin',
    }),
  )
}

async function json<T>(response: Response): Promise<T> {
  if (!response.ok) throw await failure(response)
  return (await response.json()) as T
}

export async function listProviders(): Promise<Provider[]> {
  const body = await json<{ providers?: Provider[] }>(
    await fetch('/api/ai/providers', { credentials: 'same-origin' }),
  )
  return body.providers ?? []
}

export async function saveProvider(input: ProviderInput): Promise<Provider> {
  const body = await json<{ provider: Provider }>(
    await fetch('/api/ai/providers', {
      method: 'PUT',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
  )
  return body.provider
}

export async function deleteProvider(id: string): Promise<void> {
  await json<{ ok: boolean }>(
    await fetch(`/api/ai/providers/${encodeURIComponent(id)}`, {
      method: 'DELETE',
      credentials: 'same-origin',
    }),
  )
}

/** Test one saved id, or a temporary config that is never stored. */
export interface ProviderTestInput {
  id?: string
  kind?: string
  base_url?: string
  model?: string
  key?: string
}

/** Always HTTP 200: a failed probe carries ok:false plus its code and message. */
export interface ProviderTestResult {
  ok: boolean
  latency_ms?: number
  code?: string
  msg?: string
}

export async function testProvider(input: ProviderTestInput): Promise<ProviderTestResult> {
  return json<ProviderTestResult>(
    await fetch('/api/ai/providers/test', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
  )
}

// ---------------------------------------------------------------------------
// Durable transcript history. The server stores the rendered items; this
// client never decides how a saved tool result should be interpreted.
// ---------------------------------------------------------------------------

export interface ConversationItem {
  id: number
  role: 'user' | 'assistant' | 'tool' | 'reasoning'
  startedAt?: number
  endedAt?: number
  text: string
  cardId?: string
  callId?: string
  name?: string
  args?: string
  argsBytes?: number
  argsTruncated?: boolean
  risk?: string
  status?: 'proposed' | 'running' | 'ok' | 'failed' | 'denied'
}

export interface ConversationSummary {
  id: string
  title: string
  preview: string
  model: string
  provider: string
  created_at: number
  updated_at: number
}

export interface ConversationDetail extends ConversationSummary {
  items: ConversationItem[]
  messages?: AiMessage[]
}

export interface ConversationSave {
  title?: string
  preview?: string
  model: string
  provider: string
  items: ConversationItem[]
}

export async function listConversations(limit = 30): Promise<ConversationSummary[]> {
  const body = await json<{ conversations?: ConversationSummary[] }>(
    await fetch(`/api/ai/conversations?limit=${encodeURIComponent(String(limit))}`, {
      credentials: 'same-origin',
    }),
  )
  return body.conversations ?? []
}

export async function getConversation(id: string): Promise<ConversationDetail> {
  const body = await json<{ conversation: ConversationDetail }>(
    await fetch(`/api/ai/conversations/${encodeURIComponent(id)}`, {
      credentials: 'same-origin',
    }),
  )
  return body.conversation
}

export async function saveConversation(id: string, input: ConversationSave): Promise<ConversationDetail> {
  const body = await json<{ conversation: ConversationDetail }>(
    await fetch(`/api/ai/conversations/${encodeURIComponent(id)}`, {
      method: 'PUT',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
  )
  return body.conversation
}

export async function deleteConversation(id: string): Promise<void> {
  const response = await fetch(`/api/ai/conversations/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    credentials: 'same-origin',
  })
  if (!response.ok) throw await failure(response)
}
