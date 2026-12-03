// Durable monitoring history, threshold alerts and webhook channels.

import { ApiError, request, type NodeView } from '../api'

const READ_TIMEOUT_MS = 20_000
const WRITE_TIMEOUT_MS = 30_000

export type Metric = 'cpu' | 'mem' | 'disk' | 'load1' | 'load5' | 'load15'
export type Operator = 'gt' | 'gte' | 'lt' | 'lte'
export type Severity = 'info' | 'warning' | 'critical'
export type AlertStatus = 'firing' | 'acknowledged' | 'resolved' | 'closed'

export interface MonitorOverview {
  open_events: number
  enabled_rules: number
  latest_sample?: number
  retention_days: number
  nodes: NodeView[]
  count: number
}

export interface HistoryPoint {
  ts: number
  cpu: number
  mem_used_kb: number
  mem_total_kb: number
  mem_pct: number
  disk_used_kb: number
  disk_total_kb: number
  disk_pct: number
  load1: number
  load5: number
  load15: number
  net_rx: number
  net_tx: number
  // Client-side dashboard samples use these for disk throughput; the server
  // history feed leaves them absent.
  disk_read?: number
  disk_write?: number
}

export interface HistoryResponse {
  node: string
  range: '1h' | '24h' | '7d'
  step_sec: number
  from: number
  to: number
  points: HistoryPoint[]
  count: number
}

export interface AlertRule {
  id: string
  name: string
  node_id?: string
  metric: Metric
  operator: Operator
  threshold: number
  duration_sec: number
  severity: Severity
  channel_ids: string[]
  enabled: boolean
  created_at: number
  updated_at: number
}

export interface AlertRuleInput {
  name: string
  node_id?: string
  metric: Metric
  operator: Operator
  threshold: number
  duration_sec: number
  severity: Severity
  channel_ids?: string[]
  enabled?: boolean
}

export interface AlertEvent {
  id: string
  rule_id: string
  rule_name: string
  node_id: string
  metric: Metric
  operator: Operator
  threshold: number
  value: number
  severity: Severity
  status: AlertStatus
  message: string
  started_at: number
  updated_at: number
  acked_at?: number
  closed_at?: number
}

export interface NotificationChannel {
  id: string
  name: string
  kind: 'webhook'
  url: string
  enabled: boolean
  created_at: number
  updated_at: number
}

export interface ChannelInput {
  name: string
  kind: 'webhook'
  url: string
  enabled?: boolean
}

export function getMonitorOverview(): Promise<MonitorOverview> {
  return request<MonitorOverview>('/api/monitor/overview', {}, READ_TIMEOUT_MS)
}

export function getHistory(
  node: string,
  range: '1h' | '24h' | '7d',
  step = 'auto',
): Promise<HistoryResponse> {
  const params = new URLSearchParams({ range, step })
  if (node) params.set('node', node)
  return request<HistoryResponse>(
    `/api/monitor/history?${params.toString()}`,
    {},
    READ_TIMEOUT_MS,
  )
}

export async function listRules(): Promise<AlertRule[]> {
  const res = await request<{ rules: AlertRule[]; count: number }>(
    '/api/monitor/alerts/rules',
    {},
    READ_TIMEOUT_MS,
  )
  return res.rules
}

export function createRule(input: AlertRuleInput): Promise<AlertRule> {
  return request<AlertRule>(
    '/api/monitor/alerts/rules',
    { method: 'POST', body: JSON.stringify(input) },
    WRITE_TIMEOUT_MS,
  )
}

export function updateRule(id: string, input: AlertRuleInput): Promise<AlertRule> {
  return request<AlertRule>(
    `/api/monitor/alerts/rules/${encodeURIComponent(id)}`,
    { method: 'PUT', body: JSON.stringify(input) },
    WRITE_TIMEOUT_MS,
  )
}

export function deleteRule(id: string, confirm: string): Promise<{ deleted: boolean }> {
  const params = new URLSearchParams({ confirm })
  return request<{ deleted: boolean }>(
    `/api/monitor/alerts/rules/${encodeURIComponent(id)}?${params.toString()}`,
    { method: 'DELETE' },
    WRITE_TIMEOUT_MS,
  )
}

export async function listEvents(
  status = 'all',
  node = '',
  limit = 100,
): Promise<AlertEvent[]> {
  const params = new URLSearchParams({ status, limit: String(limit) })
  if (node) params.set('node', node)
  const res = await request<{ events: AlertEvent[]; count: number }>(
    `/api/monitor/alerts/events?${params.toString()}`,
    {},
    READ_TIMEOUT_MS,
  )
  return res.events
}

export function ackEvent(id: string): Promise<AlertEvent> {
  return request<AlertEvent>(
    `/api/monitor/alerts/events/${encodeURIComponent(id)}/ack`,
    { method: 'POST' },
    WRITE_TIMEOUT_MS,
  )
}

export function closeEvent(id: string): Promise<AlertEvent> {
  return request<AlertEvent>(
    `/api/monitor/alerts/events/${encodeURIComponent(id)}/close`,
    { method: 'POST' },
    WRITE_TIMEOUT_MS,
  )
}

export async function listChannels(): Promise<NotificationChannel[]> {
  const res = await request<{ channels: NotificationChannel[]; count: number }>(
    '/api/monitor/alerts/channels',
    {},
    READ_TIMEOUT_MS,
  )
  return res.channels
}

export function createChannel(input: ChannelInput): Promise<NotificationChannel> {
  return request<NotificationChannel>(
    '/api/monitor/alerts/channels',
    { method: 'POST', body: JSON.stringify(input) },
    WRITE_TIMEOUT_MS,
  )
}

export function updateChannel(id: string, input: ChannelInput): Promise<NotificationChannel> {
  return request<NotificationChannel>(
    `/api/monitor/alerts/channels/${encodeURIComponent(id)}`,
    { method: 'PUT', body: JSON.stringify(input) },
    WRITE_TIMEOUT_MS,
  )
}

export function deleteChannel(id: string, confirm: string): Promise<{ deleted: boolean }> {
  const params = new URLSearchParams({ confirm })
  return request<{ deleted: boolean }>(
    `/api/monitor/alerts/channels/${encodeURIComponent(id)}?${params.toString()}`,
    { method: 'DELETE' },
    WRITE_TIMEOUT_MS,
  )
}

export function testChannel(id: string): Promise<{ ok: boolean; channel: string }> {
  return request<{ ok: boolean; channel: string }>(
    `/api/monitor/alerts/channels/${encodeURIComponent(id)}/test`,
    { method: 'POST' },
    WRITE_TIMEOUT_MS,
  )
}

const HINTS: Record<string, string> = {
  monitor_unavailable: '监控存储未接线或数据库不可用。',
  monitor_rule_invalid: '告警规则参数不合法。',
  monitor_channel_invalid: '通知渠道参数不合法，HTTP 只允许 loopback。',
  monitor_confirm_invalid: '需要输入完整名称确认。',
  monitor_webhook_failed: 'Webhook 发送失败，请检查 URL、证书和连通性。',
}

export function describeMonitorError(error: unknown): string {
  if (!(error instanceof ApiError)) {
    return error instanceof Error ? error.message : '监控请求失败'
  }
  const hint = HINTS[error.code]
  return hint ? `${hint} ${error.message}` : error.message
}
