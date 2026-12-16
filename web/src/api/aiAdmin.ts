// A4/A5 endpoints: project memory, scenario switches, observability and the
// daily inspection. Kept out of ai.ts so the chat transport stays focused and
// both files remain under the frontend size budget.

import { AiRequestError } from './ai'

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(path, { credentials: 'same-origin', ...init })
  if (!response.ok) {
    let code = `http_${response.status}`
    let message = response.statusText || '请求失败'
    try {
      const body = (await response.json()) as { error?: { code?: string; msg?: string } }
      if (body.error?.code) code = body.error.code
      if (body.error?.msg) message = body.error.msg
    } catch {
      // A proxy answered with HTML; the status is all we have.
    }
    throw new AiRequestError(response.status, code, message)
  }
  if (response.status === 204) return undefined as T
  return (await response.json()) as T
}

function jsonInit(method: string, body: unknown): RequestInit {
  return {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  }
}

export interface DocStep {
  at: number
  title: string
  result?: string
  duration_ms?: number
}

export type DocStatus = 'active' | 'blocked' | 'done'

export interface AiDoc {
  id: string
  node_id: string
  site_id: string
  title: string
  goal: string
  steps: DocStep[]
  status: DocStatus
  blockers: string
  conv_id: string
  created_at: number
  updated_at: number
}

export interface DocInput {
  node_id?: string
  site_id?: string
  title: string
  goal?: string
  status?: DocStatus
  blockers?: string
  conv_id?: string
  step?: Pick<DocStep, 'title' | 'result' | 'duration_ms'>
}

export interface DocPatch {
  node_id?: string
  site_id?: string
  title?: string
  goal?: string
  status?: DocStatus
  blockers?: string
  conv_id?: string
  step?: Pick<DocStep, 'title' | 'result' | 'duration_ms'>
}

export interface DocFilter {
  node?: string
  site?: string
  status?: DocStatus | ''
  limit?: number
}

export async function listAiDocs(filter: DocFilter = {}): Promise<AiDoc[]> {
  const params = new URLSearchParams()
  if (filter.node) params.set('node', filter.node)
  if (filter.site) params.set('site', filter.site)
  if (filter.status) params.set('status', filter.status)
  if (filter.limit) params.set('limit', String(filter.limit))
  const body = await request<{ documents?: AiDoc[] }>(`/api/ai/docs?${params.toString()}`)
  return body.documents ?? []
}

export async function createAiDoc(input: DocInput): Promise<AiDoc> {
  const body = await request<{ document: AiDoc }>(
    '/api/ai/docs', jsonInit('POST', input),
  )
  return body.document
}

export async function getAiDoc(id: string): Promise<AiDoc> {
  const body = await request<{ document: AiDoc }>(`/api/ai/docs/${encodeURIComponent(id)}`)
  return body.document
}

export async function patchAiDoc(id: string, input: DocPatch): Promise<AiDoc> {
  const body = await request<{ document: AiDoc }>(
    `/api/ai/docs/${encodeURIComponent(id)}`, jsonInit('PATCH', input),
  )
  return body.document
}

export async function deleteAiDoc(id: string): Promise<void> {
  await request<void>(`/api/ai/docs/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

export interface Skill {
  id: string
  title: string
  description: string
  enabled: boolean
  system_prompt: string
  tools: string[]
  checklist: string[]
  output_template: string
  // Runtime counters (P9-6): 最近调用/失败, written by the executable tools.
  call_count: number
  failure_count: number
  last_call_at: number
  last_ok_at: number
  last_failure_at: number
  last_error: string
}

export async function listSkills(): Promise<Skill[]> {
  const body = await request<{ skills?: Skill[] }>('/api/ai/skills')
  return body.skills ?? []
}

export async function saveSkills(
  updates: { id: string; enabled: boolean }[],
): Promise<Skill[]> {
  const body = await request<{ skills?: Skill[] }>(
    '/api/ai/skills', jsonInit('PUT', { skills: updates }),
  )
  return body.skills ?? []
}

export type StatsRange = '24h' | '7d' | '30d'

export interface StatsSummary {
  sessions: number
  turns: number
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
  estimated_cost_usd: number
  priced_turns: number
  unpriced_turns: number
  success_rate: number
  timeout_rate: number
  denied_turns: number
  avg_ttfb_ms: number
  avg_duration_ms: number
  approval_reject_rate: number
  rollbacks: number
}

export interface ToolStat {
  tool: string
  module: string
  calls: number
  ok: number
  failed: number
  avg_ms: number
  success_rate: number
}

export interface CoverageStat {
  module: string
  tools: number
  used: number
  rate: number
}

export interface AiStats {
  range: StatsRange
  from: number
  to: number
  summary: StatsSummary
  tools: ToolStat[]
  approvals: {
    total: number
    approved: number
    rejected: number
    used: number
    expired: number
    pending: number
  }
  coverage: CoverageStat[]
}

export async function getAiStats(range: StatsRange): Promise<AiStats> {
  return request<AiStats>(`/api/ai/stats?range=${range}`)
}

export interface AutomationConfig {
  enabled: boolean
  hour: number
  minute: number
  channel_ids: string[]
  last_run_at: number
  last_doc_id: string
  updated_at: number
}

export interface InspectionReport {
  generated_at: string
  health: string
  modules: { name: string; title: string; enabled: boolean; health: string }[]
  nodes: { online: number; source: string }
  security: {
    two_factor_enabled: boolean
    login_failures_24h: number
    active_alerts: number
  }
  findings: string[]
}

export interface AutomationRun {
  report: InspectionReport
  doc_id: string
  delivery: { configured: number; delivered: number; failed: number; errors?: string[] }
}

export async function getAutomation(): Promise<AutomationConfig> {
  const body = await request<{ automation: AutomationConfig }>('/api/ai/automation')
  return body.automation
}

export async function saveAutomation(input: AutomationConfig): Promise<AutomationConfig> {
  const body = await request<{ automation: AutomationConfig }>(
    '/api/ai/automation', jsonInit('PUT', input),
  )
  return body.automation
}

export async function runAutomation(): Promise<AutomationRun> {
  return request<AutomationRun>('/api/ai/automation/run', { method: 'POST' })
}
