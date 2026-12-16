// Pure model for the P13 system takeover. A takeover is the one operation that
// changes the host firewall: it snapshots the involved backends, migrates the
// panel's marked rule groups, persists, enables the target, disables the
// currently active source and verifies, rolling back on the first failure.
//
// Nothing here calls the API. The target is never inferred (it comes from the
// capability probe and an explicit choice), the typed phrase is derived from
// the capability template and checked exactly, and every preview/apply field
// the page shows is a field the agent returned.
import type { StatusTone } from '../../components/ui'
import type {
  FirewallCapabilities,
  FirewallInventoryConflict,
  FirewallTakeoverCurrent,
  FirewallTakeoverForward,
  FirewallTakeoverGroup,
  FirewallTakeoverGuard,
  FirewallTakeoverPreview,
  FirewallTakeoverRequest,
  FirewallTakeoverResult,
  FirewallTakeoverRollback,
  FirewallTakeoverSnapshot,
  FirewallTakeoverStep,
  FirewallTakeoverSummary,
} from '../../api/security'

// The closed target set, in the order the agent publishes it. A build without
// takeover has no capability key and the page offers nothing.
export const TAKEOVER_TARGETS = ['ufw', 'iptables', 'ip6tables', 'firewalld', 'nftables']

const TAKEOVER_LABELS: Record<string, string> = {
  ufw: 'UFW',
  iptables: 'iptables',
  ip6tables: 'ip6tables',
  firewalld: 'firewalld',
  nftables: 'nftables',
}

// Per-target limits, copied from the takeover evidence (§4 apply order, §7
// rollback and §10 boundaries). They are shown before apply, not after.
const TARGET_LIMITS: Record<string, string> = {
  ufw: 'UFW 目标会 ufw --force enable，并停用当前活跃源后端。DNAT 转发不迁移。',
  iptables:
    'iptables 目标同时管理 IPv4（存在 ip6tables 时一并快照）。iptables 没有守护进程，接管不会停用它，也不会改默认策略；“停用 iptables”不可表达。DNAT 转发不迁移。',
  ip6tables: 'ip6tables 目标只接管 IPv6 规则，IPv4 规则保持原状。',
  firewalld:
    'firewalld 目标会 systemctl enable --now firewalld 并停用源后端；停用会丢失未写入 permanent 的 runtime 临时规则，回滚不伪造恢复。DNAT 不支持。',
  nftables:
    'nftables 目标会 enable --now nftables 并按 /etc/nftables.conf 重载；片段未 include 时会在停用源之前中止。DNAT 转发不迁移。',
}

export function takeoverLabel(target: string): string {
  const key = target.trim().toLowerCase()
  return TAKEOVER_LABELS[key] ?? (key || '未选择')
}

/** normalizeTakeoverTarget keeps only one of the five; anything else is ''. */
export function normalizeTakeoverTarget(value?: string): string {
  const key = (value ?? '').trim().toLowerCase()
  return TAKEOVER_TARGETS.includes(key) ? key : ''
}

/** takeoverTargets reads the closed set from capabilities. A build that
 * publishes none never gets a guessed target list. */
export function takeoverTargets(
  capabilities: FirewallCapabilities | null | undefined,
): string[] {
  const raw = capabilities?.takeover_targets
  if (!Array.isArray(raw)) return []
  const out: string[] = []
  for (const value of raw) {
    const target = normalizeTakeoverTarget(value)
    if (target && !out.includes(target)) out.push(target)
  }
  return out
}

export interface TakeoverTargetOption {
  value: string
  label: string
  note: string
}

export function takeoverTargetOptions(
  capabilities: FirewallCapabilities | null | undefined,
): TakeoverTargetOption[] {
  return takeoverTargets(capabilities).map((value) => ({
    value,
    label: TAKEOVER_LABELS[value] ?? value,
    note: TARGET_LIMITS[value] ?? '',
  }))
}

/** takeoverConfirmTemplate is the published phrase shape, e.g.
 * "TAKE OVER <target>". Empty means the build did not publish one. */
export function takeoverConfirmTemplate(
  capabilities: FirewallCapabilities | null | undefined,
): string {
  const value = capabilities?.confirms?.takeover
  return typeof value === 'string' ? value.trim() : ''
}

/** takeoverExpectedPhrase fills <target> into the published template. A build
 * that publishes an already-exact phrase is accepted only for that target. */
export function takeoverExpectedPhrase(
  capabilities: FirewallCapabilities | null | undefined,
  target: string,
): string {
  const template = takeoverConfirmTemplate(capabilities)
  const name = normalizeTakeoverTarget(target)
  if (!template || !name) return ''
  if (template.includes('<target>')) return template.split('<target>').join(name)
  return template === `TAKE OVER ${name}` ? template : ''
}

/** takeoverConfirmMatches is the agent's own rule: an exact, trimmed match. */
export function takeoverConfirmMatches(expected: string, typed: string): boolean {
  return expected !== '' && typed.trim() === expected
}

// ---- requests -----------------------------------------------------------

/** takeoverPreviewPayload is the read-shaped preview body: no confirm (the
 * route ignores it) and no guard_ports (the BFF injects the panel port + 22). */
export function takeoverPreviewPayload(target: string, includeAll: boolean): FirewallTakeoverRequest {
  const body: FirewallTakeoverRequest = { target: normalizeTakeoverTarget(target) }
  if (includeAll) body.include_all = true
  return body
}

/** takeoverApplyPayload is the destructive body. confirm is the exact phrase;
 * guard_ports stays out because the BFF's injected list is what the agent
 * verifies and what the approval hash covers. */
export function takeoverApplyPayload(
  capabilities: FirewallCapabilities | null | undefined,
  target: string,
  includeAll: boolean,
): FirewallTakeoverRequest {
  const body: FirewallTakeoverRequest = { target: normalizeTakeoverTarget(target) }
  const expected = takeoverExpectedPhrase(capabilities, target)
  if (expected) body.confirm = expected
  if (includeAll) body.include_all = true
  return body
}

// ---- capability gating --------------------------------------------------

export interface FirewallTakeoverView {
  options: TakeoverTargetOption[]
  target: string
  expected: string
  template: string
  previewReason: string
  applyReason: string
  canPreview: boolean
  limit: string
  destructive: string
  guardNote: string
}

/** firewallTakeoverView gates the two separate controls. Preview is a read;
 * apply needs the write capability plus a resolvable typed phrase and an
 * explicitly chosen target. Neither ever runs on open. */
export function firewallTakeoverView(
  capabilities: FirewallCapabilities | null | undefined,
  capError: string,
  target: string,
): FirewallTakeoverView {
  const options = takeoverTargetOptions(capabilities)
  const chosen = normalizeTakeoverTarget(target)
  const template = takeoverConfirmTemplate(capabilities)
  const expected = takeoverExpectedPhrase(capabilities, chosen)
  let previewReason = ''
  if (capError) previewReason = capError
  else if (!capabilities) previewReason = '后端能力未加载'
  else if (capabilities.reads?.['takeover.preview'] !== true) {
    previewReason = '后端没有声明 takeover.preview 读能力（P13 接管之前的部署）'
  } else if (options.length === 0) {
    previewReason = '后端能力没有 takeover_targets；不会推断接管目标'
  } else if (!chosen) {
    previewReason = '先选择接管目标；系统接管不会自动推断目标'
  }
  let applyReason = previewReason
  if (!applyReason) {
    if (capabilities?.writes?.takeover !== true) {
      applyReason = '后端能力没有声明 takeover 写操作'
    } else if (!template) {
      applyReason = '后端能力没有公布系统接管 typed confirm 模板，不能提交'
    } else if (!expected) {
      applyReason = `确认短语模板 ${template} 无法确定 ${takeoverLabel(chosen)} 的精确短语`
    }
  }
  return {
    options,
    target: chosen,
    expected,
    template,
    previewReason,
    applyReason,
    canPreview: previewReason === '',
    limit: TARGET_LIMITS[chosen] ?? '',
    destructive:
      '接管会写入主机防火墙：快照涉及的后端 → 迁移面板标记规则 → 持久化 → 启用目标 → 停用当前活跃源后端 → 验证；失败时按记录回滚。没有标记的系统规则默认不迁移（include_all 只复制，不删除源规则）。',
    guardNote:
      '应用前服务端会对保留端口做 SSH/面板 guard（BFF 注入面板端口与 22，参与审批 hash）；不通过返回 firewall_guard_failed，在任何主机写命令之前。',
  }
}

// ---- preview rendering --------------------------------------------------

export function takeoverBlockerLabel(blocker: string): string {
  const text = (blocker ?? '').trim()
  if (!text) return ''
  if (text === 'target_required') return '需要显式选择接管目标'
  if (text === 'guard_failed') return 'SSH/面板 guard 未通过，应用会在写主机前被拒绝'
  if (text.startsWith('target_unavailable:')) {
    return `目标后端不可用：${text.slice('target_unavailable:'.length).trim()}`
  }
  return text
}

export interface TakeoverChip {
  key: string
  label: string
  value: number
  tone: StatusTone
}

export function takeoverChips(summary: FirewallTakeoverSummary): TakeoverChip[] {
  return [
    { key: 'migrate', label: '迁移组', value: summary.migrate, tone: 'success' },
    { key: 'skip_exists', label: '目标已存在', value: summary.skip_exists, tone: 'info' },
    { key: 'unsupported', label: '不支持', value: summary.unsupported, tone: 'warning' },
    { key: 'invalid', label: '无效', value: summary.invalid, tone: 'danger' },
    { key: 'unmanaged', label: '未标记规则', value: summary.unmanaged, tone: 'warning' },
    { key: 'forwards', label: 'DNAT 未迁移', value: summary.forwards_unsupported, tone: 'warning' },
  ]
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`
}

/** takeoverCurrentText names the detection verdict a takeover starts from.
 * Nothing is rewritten: a conflict is reported as a conflict. */
export function takeoverCurrentText(current: FirewallTakeoverCurrent | undefined): string {
  if (!current) return '未返回检测结论'
  const parts = [`检测模式 ${current.mode || 'unknown'}`]
  if (current.selected_backend) parts.push(`当前生效 ${takeoverLabel(current.selected_backend)}`)
  else if (current.conflict) parts.push('检测冲突，未选定后端')
  else parts.push('无活跃后端')
  const active = current.active_backends ?? []
  if (active.length) {
    parts.push(`活跃后端 ${active.map(takeoverLabel).join(' / ')}`)
  }
  if (current.configured_mode && current.configured_mode !== current.mode) {
    parts.push(`管理选择 ${current.configured_mode}`)
  }
  return parts.join(' · ')
}

export function takeoverConflictText(conflict: FirewallInventoryConflict): string {
  const backends = conflict.backends.length
    ? `（${conflict.backends.map(takeoverLabel).join(' / ')}）`
    : ''
  return `${conflict.code}: ${conflict.message}${backends}`
}

export function takeoverGuardText(guard: FirewallTakeoverGuard | undefined): string {
  if (!guard) return '未返回 guard'
  const ports = guard.ports.length ? guard.ports.join(', ') : '无'
  const basis = guard.source ? `依据 ${guard.source}` : ''
  if (guard.ok) return `保留端口 ${ports} 已满足${basis ? `；${basis}` : ''}`
  const missing = guard.missing.length ? `缺少放行端口 ${guard.missing.join(', ')}` : '未满足'
  return `保留端口 ${ports} ${missing}${basis ? `；${basis}` : ''}${guard.detail ? `；${guard.detail}` : ''}`
}

export function takeoverSnapshotTotal(
  snapshots: FirewallTakeoverSnapshot[],
  totalBytes: number,
): string {
  const ok = snapshots.filter((snapshot) => snapshot.ok).length
  return `${snapshots.length} 份快照（${ok} 可读）· ${formatBytes(totalBytes)}`
}

export function takeoverOutcomeLabel(outcome: string): string {
  switch (outcome) {
    case 'migrate':
      return '将迁移'
    case 'skip_exists':
      return '目标已存在'
    case 'unsupported':
      return '不支持'
    case 'invalid':
      return '无效'
    default:
      return outcome || '未知'
  }
}

export function takeoverOutcomeTone(outcome: string): StatusTone {
  switch (outcome) {
    case 'migrate':
      return 'success'
    case 'skip_exists':
      return 'info'
    case 'unsupported':
      return 'warning'
    case 'invalid':
      return 'danger'
    default:
      return 'neutral'
  }
}

export function takeoverGroupLabel(group: FirewallTakeoverGroup): string {
  const ports = group.ports || 'any'
  const sources = group.sources.length ? group.sources.join(', ') : '所有来源'
  const direction = group.direction === 'out' ? '出站' : group.direction === 'in' ? '入站' : group.direction
  return `${group.protocol}/${ports} · ${direction} · ${group.action} · ${sources}`
}

export interface TakeoverPreviewView {
  tone: StatusTone
  text: string
  blockers: string[]
  notes: string[]
  current: string
  target: string
  targetActive: string
  snapshotTotal: string
  persistence: string
  guard: string
  chips: TakeoverChip[]
  markerGroups: number
  migrateRules: number
  unsupportedGroups: FirewallTakeoverGroup[]
  forwards: FirewallTakeoverForward[]
  canApply: boolean
}

/** takeoverPreviewView turns one real response into the copy the dialog
 * paints. valid=false with no blocker still says the preview did not pass. */
export function takeoverPreviewView(
  preview: FirewallTakeoverPreview | null | undefined,
): TakeoverPreviewView {
  if (!preview) {
    return {
      tone: 'neutral',
      text: '尚未预览',
      blockers: [],
      notes: [],
      current: '',
      target: '',
      targetActive: '',
      snapshotTotal: '',
      persistence: '',
      guard: '',
      chips: [],
      markerGroups: 0,
      migrateRules: 0,
      unsupportedGroups: [],
      forwards: [],
      canApply: false,
    }
  }
  const blockers = (preview.blockers ?? []).map(takeoverBlockerLabel)
  const unsupportedGroups = (preview.groups ?? []).filter(
    (group) => group.outcome === 'unsupported' || group.outcome === 'invalid',
  )
  let tone: StatusTone = 'success'
  let text = '预览通过'
  if (!preview.supported) {
    tone = 'danger'
    text = '目标后端不支持接管'
  } else if (!preview.valid || blockers.length > 0) {
    tone = 'danger'
    text = '预览未通过，应用会被拒绝'
  } else if (preview.summary.migrate === 0) {
    tone = 'warning'
    text = '预览通过，但没有需要迁移的标记组'
  }
  return {
    tone,
    text,
    blockers,
    notes: preview.warnings ?? [],
    current: takeoverCurrentText(preview.current),
    target: preview.target_backend
      ? `${takeoverLabel(preview.target_backend)} · ${preview.persistence || '持久化方式未知'}`
      : '未指定目标',
    targetActive: preview.target_backend
      ? preview.target_active
        ? '目标当前已活跃'
        : '目标当前未活跃；应用会启用它'
      : '',
    snapshotTotal: takeoverSnapshotTotal(preview.snapshots, preview.snapshot_total_bytes),
    persistence: preview.persistence || '未知',
    guard: takeoverGuardText(preview.guard),
    chips: takeoverChips(preview.summary),
    markerGroups: preview.summary.groups,
    migrateRules: preview.summary.rules,
    unsupportedGroups,
    forwards: preview.forwards ?? [],
    canApply: preview.valid && preview.supported && blockers.length === 0,
  }
}

/** takeoverApplyBlocked is the one reason the apply control stays disabled. */
export function takeoverApplyBlocked(
  view: FirewallTakeoverView,
  preview: TakeoverPreviewView,
  typed: string,
): string {
  if (view.applyReason) return view.applyReason
  if (!preview.text || preview.text === '尚未预览') return '请先生成预览'
  if (!preview.canApply) return '预览未通过或目标不支持接管'
  if (!takeoverConfirmMatches(view.expected, typed)) return `确认短语必须是 ${view.expected}`
  return ''
}

// ---- apply result -------------------------------------------------------

export function takeoverStepTone(step: FirewallTakeoverStep): StatusTone {
  return step.ok ? 'success' : 'danger'
}

export function takeoverRollbackText(rollback: FirewallTakeoverRollback | undefined): string {
  if (!rollback || !rollback.attempted) return ''
  if (rollback.ok && !rollback.partial) return '已回滚主机改动'
  const detail = rollback.detail ? `：${rollback.detail}` : ''
  return rollback.partial ? `回滚不完整${detail}` : `回滚失败${detail}`
}

export interface TakeoverOutcome {
  tone: StatusTone
  text: string
  notes: string[]
}

/** takeoverOutcome never softens a failed or partial takeover. The result has
 * no invented host-change field: the agent's mode and changed flag are the
 * answer. */
export function takeoverOutcome(result: FirewallTakeoverResult): TakeoverOutcome {
  const notes: string[] = []
  if (result.previous_mode && result.previous_mode !== result.mode) {
    notes.push(`管理后端 ${result.previous_mode} → ${result.mode}`)
  }
  if (result.created.length) notes.push(`新建标记组 ${result.created.length} 个`)
  if (result.skipped) notes.push(`跳过已存在 ${result.skipped} 组`)
  if (result.snapshot_total_bytes > 0) {
    notes.push(`快照 ${formatBytes(result.snapshot_total_bytes)}`)
  }
  if (result.persist.attempted && !result.persist.saved) {
    notes.push(`未持久化：${result.persist.detail || '保存失败'}；重启后可能丢失`)
  }
  const rollback = takeoverRollbackText(result.rollback)
  if (rollback) notes.push(rollback)
  notes.push(...(result.warnings ?? []))
  let tone: StatusTone = 'success'
  let text = `系统接管完成：主机防火墙已切换到 ${takeoverLabel(result.target)}`
  if (!result.changed) {
    tone = 'neutral'
    text = `系统接管未改变主机状态（目标 ${takeoverLabel(result.target)} 已是当前后端）`
  }
  if (result.persist.attempted && !result.persist.saved) tone = 'danger'
  if (result.rollback.attempted && (!result.rollback.ok || result.rollback.partial)) {
    tone = 'danger'
    text = `系统接管失败并回滚（${takeoverLabel(result.target)}）`
  }
  return { tone, text, notes }
}
