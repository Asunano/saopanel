// Pure decisions behind the restore form: which port conflicts can be rewritten
// and into what, which conflicts still block the restore, and what ownership the
// request carries. The Vue components only hold state and render; every rule
// here mirrors a backend check (port grammar, unchanged container side, range
// length, introduced duplicate, unknown owner name) so the page refuses locally
// what the agent would refuse after claiming the session — a refused restore
// ends the session, so a bad guess costs a whole re-upload.
//
// No Vue import: this module is testable by transpiling it and calling it.
import type {
  DockerBackupConflict,
  DockerBackupPathOwnership,
  DockerBackupPortMapping,
  DockerBackupPortOverride,
  DockerBackupVolumePolicy,
} from '../../api/docker'

/** An empty compose `host_ip` listens on every interface. */
export const WILDCARD_HOST = '0.0.0.0'

/** The random picker stays above the privileged range. */
const RANDOM_LOWEST = 10000
const RANDOM_ATTEMPTS = 200

/** The largest uid/gid the agent accepts (int32). */
export const MAX_OWNER_ID = 2147483647

const TOKEN = /^(\d{1,5})(?:-(\d{1,5}))?$/
const PORT_NUMBER = /^\d{1,5}(?:-\d{1,5})?$/

export interface PortRange {
  start: number
  end: number
}

/** Parses "8090" / "8000-8002" the way the agent does, or returns null. */
export function parsePortToken(raw: string): PortRange | null {
  const match = TOKEN.exec(raw.trim())
  if (!match) return null
  const start = Number(match[1])
  const end = match[2] === undefined ? start : Number(match[2])
  if (start < 1 || start > 65535 || end < 1 || end > 65535 || end < start) return null
  return { start, end }
}

/**
 * The host token to rewrite, read from the compose spelling the preflight
 * reports: "8090:80" and "127.0.0.1:8090:80/udp" keep the host in the
 * second-to-last colon field, and the long form is reported as
 * "published: 8090". Returns '' when the spelling cannot be read, so the page
 * blocks instead of guessing a token the agent would refuse.
 */
export function hostTokenOf(mapping: DockerBackupPortMapping): string {
  const raw = (mapping.raw ?? '').trim()
  if (!raw) return ''
  const published = /^published\s*:\s*(.+)$/i.exec(raw)
  let token = ''
  if (published) {
    token = published[1].trim()
  } else {
    const parts = raw.replace(/\/(?:tcp|udp)$/i, '').split(':')
    if (parts.length < 2) return ''
    token = (parts[parts.length - 2] ?? '').trim()
  }
  if (!parsePortToken(token)) return ''
  // No check against mapping.port: after a rewrite the preflight reports the
  // effective (new) port while Raw still spells the original mapping, and the
  // override has to name that original token to reach the same mapping again.
  return token
}

export interface PortConflictRow {
  /** Stable identity of the mapping inside this conflict set. */
  key: string
  file: string
  service: string
  proto: string
  container: string
  /** The bind address compose really listens on. */
  host: string
  /** The host token to rewrite; '' when it cannot be read from the report. */
  old: string
  raw: string
  /** Ports of this mapping the preflight found busy. */
  occupied: number[]
}

export interface BusyPort {
  host: string
  port: number
  proto: string
}

function mappingKey(mapping: DockerBackupPortMapping): string {
  return [mapping.file, mapping.service, mapping.proto, mapping.raw ?? '', mapping.container ?? ''].join(
    '\u0000',
  )
}

/**
 * Groups the port conflicts into one row per mapping. The agent reports a busy
 * port per number, and a range is one mapping with several numbers: editing the
 * mapping once is the only rewrite it accepts (a second one is "重复改写").
 */
export function portConflictRows(conflicts: DockerBackupConflict[]): PortConflictRow[] {
  const rows = new Map<string, PortConflictRow>()
  for (const conflict of conflicts) {
    if (conflict.kind !== 'port') continue
    for (const mapping of conflict.ports ?? []) {
      const key = mappingKey(mapping)
      const row = rows.get(key) ?? {
        key,
        file: mapping.file,
        service: mapping.service,
        proto: mapping.proto,
        container: mapping.container ?? '',
        host: mapping.host || WILDCARD_HOST,
        old: hostTokenOf(mapping),
        raw: mapping.raw ?? '',
        occupied: [],
      }
      if (!row.occupied.includes(mapping.port)) row.occupied.push(mapping.port)
      rows.set(key, row)
    }
  }
  return [...rows.values()].sort((left, right) =>
    rowLabel(left).localeCompare(rowLabel(right), 'zh-CN'),
  )
}

/** The ports a conflict set already knows are taken, with their addresses. */
export function busyPorts(conflicts: DockerBackupConflict[]): BusyPort[] {
  const out: BusyPort[] = []
  for (const conflict of conflicts) {
    if (conflict.kind !== 'port') continue
    const mappings = conflict.ports ?? []
    if (mappings.length) {
      for (const mapping of mappings) {
        out.push({ host: mapping.host || WILDCARD_HOST, port: mapping.port, proto: mapping.proto })
      }
      continue
    }
    // An agent that reports no structured ports still names one in the detail:
    // "0.0.0.0:8090/tcp". Keeping it means the picker never suggests it.
    const legacy = /(\S+):(\d+)\/(tcp|udp)$/i.exec(conflict.name.trim())
    if (legacy) out.push({ host: legacy[1], port: Number(legacy[2]), proto: legacy[3].toLowerCase() })
  }
  return out
}

function rowLabel(row: PortConflictRow): string {
  return `${row.service || '?'} ${row.file} ${row.old || row.raw || String(row.occupied[0] ?? '')}`
}

/** An empty host_ip overlaps every address; two concrete addresses do not. */
function hostsOverlap(left: string, right: string): boolean {
  const a = (left || WILDCARD_HOST).toLowerCase()
  const b = (right || WILDCARD_HOST).toLowerCase()
  return a === b || a === WILDCARD_HOST || b === WILDCARD_HOST
}

function sameMapping(mapping: DockerBackupPortMapping, row: PortConflictRow): boolean {
  return (
    mapping.file === row.file &&
    mapping.service === row.service &&
    mapping.proto === row.proto &&
    (mapping.raw ?? '') === row.raw &&
    (mapping.container ?? '') === row.container
  )
}

function describeMapping(mapping: DockerBackupPortMapping): string {
  const span = mapping.raw || `${mapping.host || WILDCARD_HOST}:${mapping.port}/${mapping.proto}`
  return `${mapping.service || '?'} ${span}（${mapping.file}）`
}

export interface PortPlanInput {
  rows: PortConflictRow[]
  drafts: Record<string, string>
  /** The bundle's own port set (`result.published_ports`), before rewrites. */
  published?: DockerBackupPortMapping[]
  busy?: BusyPort[]
}

/** One row's validation: '' when the value is usable, else the reason. */
export function validatePortDraft(
  row: PortConflictRow,
  value: string,
  input: PortPlanInput,
): string {
  const token = value.trim()
  if (!token) return ''
  if (!PORT_NUMBER.test(token)) {
    return '新宿主端口只能是 1-65535 的端口或端口范围，例如 18090 或 18000-18002'
  }
  const range = parsePortToken(token)
  if (!range) return '端口必须在 1-65535 之间，且范围的起点不大于终点'
  const old = parsePortToken(row.old)
  if (!old) return '报告里没有可改写的旧宿主端口，面板不能为这条映射生成 port_overrides'
  const oldLength = old.end - old.start + 1
  if (range.end - range.start + 1 !== oldLength) {
    return `旧映射是 ${row.old}，新范围长度必须一致（${oldLength} 个端口）`
  }
  if (range.start === old.start && range.end === old.end) {
    return '新端口与旧端口相同，不需要改写'
  }
  for (const mapping of input.published ?? []) {
    if (sameMapping(mapping, row)) continue
    if (mapping.proto !== row.proto || !hostsOverlap(mapping.host, row.host)) continue
    if (mapping.port >= range.start && mapping.port <= range.end) {
      return `与备份包中已发布的端口冲突：${describeMapping(mapping)}`
    }
  }
  for (const busy of input.busy ?? []) {
    if (busy.proto !== row.proto || !hostsOverlap(busy.host, row.host)) continue
    if (busy.port >= range.start && busy.port <= range.end) {
      return `端口 ${busy.host}:${busy.port}/${busy.proto} 在目标主机上已被占用`
    }
  }
  for (const other of input.rows) {
    if (other.key === row.key) continue
    const otherRange = parsePortToken((input.drafts[other.key] ?? '').trim())
    if (!otherRange) continue
    if (other.proto !== row.proto || !hostsOverlap(other.host, row.host)) continue
    if (Math.max(range.start, otherRange.start) <= Math.min(range.end, otherRange.end)) {
      return `与另一条改写（${other.host}:${input.drafts[other.key]}）重复`
    }
  }
  return ''
}

export interface PortPlan {
  /** Only the rows with a usable new value. */
  overrides: DockerBackupPortOverride[]
  /** Row key to the reason its value is refused. */
  errors: Record<string, string>
  /** Row keys with no new value yet. */
  missing: string[]
}

export function planPortOverrides(input: PortPlanInput): PortPlan {
  const plan: PortPlan = { overrides: [], errors: {}, missing: [] }
  for (const row of input.rows) {
    const draft = (input.drafts[row.key] ?? '').trim()
    if (!row.old) {
      plan.errors[row.key] = '报告里没有可改写的旧宿主端口，面板不能为这条映射生成 port_overrides'
      continue
    }
    if (!draft) {
      plan.missing.push(row.key)
      continue
    }
    const error = validatePortDraft(row, draft, input)
    if (error) {
      plan.errors[row.key] = error
      continue
    }
    const override: DockerBackupPortOverride = { old: row.old, new: draft }
    if (row.file) override.file = row.file
    if (row.service) override.service = row.service
    plan.overrides.push(override)
  }
  return plan
}

/**
 * A random host token for one row: same width as the old one, above 1024, and
 * not one of the ports this page already knows are taken. It is a suggestion,
 * not a reservation — only the node's preflight can bind a port, so a value it
 * refuses costs a re-upload and the page says so.
 */
export function randomPortToken(
  row: PortConflictRow,
  input: PortPlanInput,
  random: () => number = Math.random,
): string {
  const old = parsePortToken(row.old)
  if (!old) return ''
  const length = old.end - old.start + 1
  const highest = 65535 - length + 1
  if (highest < RANDOM_LOWEST) return ''
  const span = highest - RANDOM_LOWEST + 1
  for (let attempt = 0; attempt < RANDOM_ATTEMPTS; attempt += 1) {
    const start = RANDOM_LOWEST + Math.floor(random() * span)
    const token = length === 1 ? String(start) : `${start}-${start + length - 1}`
    if (!validatePortDraft(row, token, input)) return token
  }
  return ''
}

/** Seeds the editors from the overrides a retried restore already sent. */
export function seedPortDrafts(
  rows: PortConflictRow[],
  applied?: DockerBackupPortOverride[],
): Record<string, string> {
  const drafts: Record<string, string> = {}
  for (const row of rows) {
    const match = (applied ?? []).find(
      (item) =>
        item.old === row.old &&
        (!item.service || item.service === row.service) &&
        (!item.file || item.file === row.file),
    )
    if (match) drafts[row.key] = match.new
  }
  return drafts
}

// --- ownership -------------------------------------------------------------

export interface OwnerDraft {
  uid: string
  gid: string
}

export interface OwnershipDrafts {
  global: OwnerDraft
  /** Keyed by the manifest bind source ("./data"). */
  binds: Record<string, OwnerDraft>
  /** Keyed by the manifest volume name ("demo_dbdata"). */
  volumes: Record<string, OwnerDraft>
}

export function ownerIdError(value: string): string {
  const text = value.trim()
  if (!text) return ''
  if (!/^\d+$/.test(text)) return '只能填 0-2147483647 的整数'
  const number = Number(text)
  if (number > MAX_OWNER_ID) return '只能填 0-2147483647 的整数'
  return ''
}

export interface OwnershipPayload {
  uid?: number
  gid?: number
  bind_ownership?: DockerBackupPathOwnership[]
  volume_ownership?: DockerBackupPathOwnership[]
  errors: string[]
}

/**
 * Builds the ownership half of the restore request. An empty field is absent,
 * not 0: 0 is a real owner (root) and must not be confused with "按归档原样".
 * A per-target row is sent only when it names an owner, because an all-empty
 * row is the same as inheriting the global value.
 */
export function ownershipPayload(drafts: OwnershipDrafts): OwnershipPayload {
  const errors: string[] = []
  const payload: OwnershipPayload = { errors }
  const read = (value: string, label: string): number | undefined => {
    const text = value.trim()
    if (!text) return undefined
    const problem = ownerIdError(text)
    if (problem) {
      errors.push(`${label}：${problem}`)
      return undefined
    }
    return Number(text)
  }
  const uid = read(drafts.global.uid, '全局 UID')
  const gid = read(drafts.global.gid, '全局 GID')
  if (uid !== undefined) payload.uid = uid
  if (gid !== undefined) payload.gid = gid

  const list = (
    entries: Record<string, OwnerDraft>,
    kind: string,
  ): DockerBackupPathOwnership[] => {
    const out: DockerBackupPathOwnership[] = []
    for (const [name, draft] of Object.entries(entries)) {
      const itemUid = read(draft.uid, `${kind} ${name} 的 UID`)
      const itemGid = read(draft.gid, `${kind} ${name} 的 GID`)
      if (itemUid === undefined && itemGid === undefined) continue
      const entry: DockerBackupPathOwnership = { name }
      if (itemUid !== undefined) entry.uid = itemUid
      if (itemGid !== undefined) entry.gid = itemGid
      out.push(entry)
    }
    return out
  }
  const binds = list(drafts.binds, 'bind')
  if (binds.length) payload.bind_ownership = binds
  const volumes = list(drafts.volumes, '卷')
  if (volumes.length) payload.volume_ownership = volumes
  return payload
}

// --- gating ----------------------------------------------------------------

export interface RestoreGateInput extends PortPlanInput {
  conflicts?: DockerBackupConflict[]
  /** Target project name: the rename, or the manifest's when empty. */
  project: string
  volumePolicy: DockerBackupVolumePolicy
  /** The form's own project-name problem, when it has one. */
  nameProblem?: string
  /** Ownership field problems from `ownershipPayload().errors`. */
  ownershipErrors?: string[]
}

const KIND_LABEL: Record<string, string> = {
  project: '项目',
  volume: '卷',
  bind: 'bind 目录',
  image: '镜像',
  port: '端口',
  arch: '架构',
}

/**
 * Everything that still blocks a restore. The backend refuses to write while
 * any preflight conflict exists, so the button stays disabled until every
 * conflict is either resolved by a request field (port override, project
 * rename, volume skip) or explicitly acknowledged as a host-side fix that needs
 * a fresh upload anyway.
 */
export function restoreBlockers(input: RestoreGateInput): string[] {
  const blockers: string[] = []
  if (input.nameProblem) blockers.push(input.nameProblem)
  for (const error of input.ownershipErrors ?? []) blockers.push(error)

  const plan = planPortOverrides(input)
  for (const conflict of input.conflicts ?? []) {
    const label = KIND_LABEL[conflict.kind] ?? `未知类型（${conflict.kind}）`
    if (conflict.kind === 'project') {
      if (input.project.trim() === conflict.name.trim()) {
        blockers.push(
          `目标项目名 ${conflict.name} 已被占用：在「导入为项目」换一个名字（后端会创建新目录）`,
        )
      }
      continue
    }
    if (conflict.kind === 'volume') {
      if (input.volumePolicy !== 'skip') {
        blockers.push(
          `卷 ${conflict.name} 已存在：改选「跳过已存在的卷」保留原数据，或先在目标主机删除该卷`,
        )
      }
      continue
    }
    if (conflict.kind === 'port') {
      if (!conflict.ports?.length) {
        blockers.push(
          `端口冲突 ${conflict.name} 没有给出可改写的映射：请先在目标主机释放这个端口，然后重新上传归档`,
        )
      }
      continue
    }
    blockers.push(`${label}冲突 ${conflict.name} 需要在目标主机手工处理，然后重新上传归档`)
  }

  for (const row of input.rows) {
    const error = plan.errors[row.key]
    if (error) blockers.push(`${rowLabel(row)}：${error}`)
    else if (plan.missing.includes(row.key)) {
      blockers.push(`${rowLabel(row)}：需要填一个新宿主端口（或点「随机可用端口」）`)
    }
  }
  return blockers
}

/** The empty per-target drafts for one manifest, keyed by its own names. */
export function ownershipDraftsFor(manifest: {
  binds?: { source: string }[]
  volumes?: { name: string }[]
}): OwnershipDrafts {
  const drafts: OwnershipDrafts = { global: { uid: '', gid: '' }, binds: {}, volumes: {} }
  for (const bind of manifest.binds ?? []) drafts.binds[bind.source] = { uid: '', gid: '' }
  for (const volume of manifest.volumes ?? []) drafts.volumes[volume.name] = { uid: '', gid: '' }
  return drafts
}
