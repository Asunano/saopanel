// File manager client. Reads (roots/list/stat/content/search) and the P2b
// mutations (mkdir/write/rename/copy/delete/chmod plus the trash) are requests
// on the agent API through the panel BFF: the browser sends its session cookie,
// the BFF attaches the node credential, and request() adds the CSRF header to
// every unsafe method.
//
// A write states the version it is replacing: an overwrite sends the etag it
// read back in If-Match, a create asserts If-None-Match: *. The agent — not the
// page — decides whether the bytes may land, so a file edited elsewhere in the
// meantime is a 409 instead of a silent overwrite.
//
// Every mutation — compress, extract, chown and upload included — is a v1
// write now: the BFF attaches the one panel-signed approval, so the browser
// neither mints nor sees a nonce.
//
// Nothing here builds a shell command: a path only ever travels as a `path`
// field of a file request, and policy decides on the server.

import { ApiError, notifyUnauthorized, request } from '../api'
import { nodeState } from '../composables/useNodeContext'

export interface FileEntry {
  name: string
  path: string
  dir: boolean
  size: number
  mode?: string
  perm?: string
  mod_time?: string
  // etag is the content hash `"file:<sha256>"` of a regular file. A stat sends
  // it so a writer can build If-Match without reading the bytes; a listing
  // never hashes its entries, and a directory has no content to hash.
  etag?: string
  // P9-5 metadata: numeric owner, the link itself and the credential marker.
  // The marker never blocks a read; it only colours the row.
  uid?: number
  gid?: number
  symlink?: boolean
  link_target?: string
  sensitive?: boolean
}

/** fileV1 prefixes an agent path with the selected node, else the home node. */
export function fileV1(path: string): string {
  const id = nodeState.nodeId
  return id ? `/api/nodes/${encodeURIComponent(id)}/v1${path}` : `/api/v1${path}`
}

export interface FileProperties extends FileEntry {
  type: string
  owner?: string
  group?: string
  readable: boolean
  writable: boolean
  executable: boolean
}

export interface FileRoot {
  path: string
  zone: string
  write: boolean
}

export interface FileRoots {
  roots: FileRoot[]
}

export interface FileList {
  path: string
  entries: FileEntry[]
  offset: number
  total: number
  hasMore: boolean
  /** Dot entries omitted because hidden files are off; 0 when shown. */
  hiddenCount: number
}

export interface FileRead {
  path: string
  content: string
  truncated: boolean
  // binary marks a file the editor must not render as text. The content
  // endpoint returns raw bytes for any regular file, so the check lives here.
  binary: boolean
}

export interface FileSearch {
  root: string
  hits: FileEntry[]
  truncated: boolean
}

export interface FileBatchItem {
  path: string
  dest?: string
  ok: boolean
  skipped?: boolean
  code?: string
  error?: string
  snapshot_id?: string
  sha256?: string
  bytes?: number
  trash_id?: string
}

export interface FileBatchResult {
  items: FileBatchItem[]
  succeeded: number
  skipped: number
  failed: number
}

export type ConflictPolicy = 'error' | 'overwrite' | 'rename' | 'skip'

// FileWriteResult is the page-facing result of a mutation. The v1 endpoints
// answer different subsets (a mkdir has no sha256, a delete has no etag), so the
// optional fields are exactly the ones an endpoint may omit.
export interface FileWriteResult {
  snapshot_id: string
  path?: string
  dest?: string
  sha256?: string
  bytes?: number
  etag?: string
  trash_id?: string
  original_path?: string
  expires_at?: string
  dir?: boolean
}

export interface FileUpload {
  path: string
  bytes: number
  sha256: string
  snapshot_id: string
}

export interface FileArchiveStats {
  files: number
  dirs: number
  bytes: number
  skipped_symlinks?: number
  entries?: number
  format?: string
}

export interface FileOpResult {
  snapshot_id?: string
  path?: string
  dest?: string
  mode?: string
  uid?: number
  gid?: number
  purged?: boolean
  removed?: number
  stats?: FileArchiveStats
}

export interface FileTrashEntry {
  id: string
  original_path: string
  deleted_at: string
  expires_at: string
  size: number
  dir: boolean
  sha256: string
  actor: string
}

export interface FileTrashList {
  entries: FileTrashEntry[]
  keep_days: number
  root: string
}

export interface Approval {
  id: string
  nonce: string
  tool: string
  status: string
  expires_at: number
}

interface InvokeEnvelope<T> {
  ok: boolean
  data: T
  error: { code: string; msg: string } | null
}

// --- P2a read API (/api/v1/files) -----------------------------------------
// Every JSON answer is one envelope; content is the only endpoint that returns
// raw bytes on success and an envelope on failure.

interface V1Error {
  code: string
  message: string
  details?: Record<string, unknown>
  request_id?: string
}

interface V1Envelope<T> {
  ok: boolean
  data: T
  error?: V1Error | null
  request_id?: string
}

interface V1FileRoots {
  roots: FileRoot[]
}

interface V1FileList {
  path: string
  items: FileEntry[]
  limit: number
  offset: number
  total: number
  has_more: boolean
  hidden_count?: number
}

interface V1FileSearch {
  root: string
  query: string
  items: FileEntry[]
  truncated: boolean
  limit: number
}

// --- P2b write payloads (/api/v1/files) -----------------------------------
// One interface per endpoint, exactly as the agent marshals it (the shared
// pkg/agentapi DTOs, plus the archive results declared in this milestone).
// Anything the page does not read is left out rather than typed loosely.

interface V1FileWriteResult {
  path: string
  sha256: string
  bytes: number
  etag: string
  snapshot_id: string
}

interface V1UploadInitResult {
  upload_id: string
  upload_url: string
  path: string
  size: number
  chunk_size: number
  chunks: number
  max_bytes: number
  expires_at: string
}

interface V1FileOpResult {
  path?: string
  dest?: string
  mode?: string
  sha256?: string
  bytes?: number
  snapshot_id?: string
}

interface V1FileCompressResult {
  path: string
  format: string
  stats: FileArchiveStats
  bytes: number
  sha256: string
  snapshot_id: string
}

interface V1FileExtractResult {
  dest: string
  format: string
  stats: FileArchiveStats
  snapshot_id: string
}

interface V1FileDeleteResult {
  trash_id: string
  original_path: string
  expires_at: string
  snapshot_id: string
  bytes: number
  sha256: string
  dir: boolean
}

interface V1TrashList {
  entries: FileTrashEntry[]
  keep_days: number
  root: string
}

interface V1TrashRestoreResult {
  path: string
  trash_id: string
  snapshot_id: string
}

interface V1TrashPurgeResult {
  purged: boolean
  removed: number
}

type Args = Record<string, unknown>

interface FileOpEnvelope<T> {
  ok: boolean
  data: T
  error?: { code?: string; msg?: string }
}

/** The editor displays at most 1MiB; the content endpoint itself allows 4MiB. */
export const MAX_READ_BYTES = 1 << 20

// The agent refuses a body over 4 MiB and the BFF buffers the whole request, so
// an oversized paste fails here with a sentence instead of a 413 the operator
// would read as "download the file instead".
const MAX_WRITE_BYTES = 4 << 20

// The server caps a tool call at 30s; a stalled request fails here with a
// clear message instead of leaving the button spinning.
const CALL_TIMEOUT_MS = 60_000

// Stable codes the page turns into an operator-facing sentence. Anything
// else is shown with its code, never swallowed.
const ERROR_HINTS: Record<string, string> = {
  permission_denied: '路径不在面板允许的范围内，已被安全策略拒绝',
  outside_tool_roots: '路径超出文件模块允许的根目录',
  approval_required: '写操作需要有效的审批凭据，请重新操作',
  approval_expired: '审批已过期（5 分钟内有效），请重新操作',
  file_admin_required: '仅管理员可以管理文件',
  file_not_wired: '文件模块未接入安全策略，无法浏览',
  args_invalid: '请求参数无效',
  timeout: '请求超时，请检查网络后重试',
  unresolvable_parent: '父目录不存在或无法解析',
  tool_not_found: '后端尚未部署文件工具，请升级面板',
  node_offline: '节点离线，无法执行文件操作',
  // P2a read API: the agent answers these instead of invoke's tool errors.
  path_denied: '路径不在面板允许的范围内，已被安全策略拒绝',
  path_not_found: '路径不存在或已被删除',
  payload_too_large: '文件超过只读接口的 4 MiB 上限，请下载后查看',
  node_required: '尚未选择默认节点，请先在节点页选择',
  agent_api_unavailable: '节点 agent 不可用，请检查节点状态与凭据',
  upstream_timeout: '节点 agent 响应超时，请稍后重试',
  proxy_failed: '节点代理请求失败，请检查节点状态',
  trash_target_exists: '原路径已有同名文件，恢复会覆盖它，已拒绝；请先移动或删除目标',
  trash_not_found: '回收站条目不存在或已被清理',
  extract_invalid: '压缩包不安全或已损坏，已拒绝解压',
  extract_target_exists: '解压目标已存在，请换一个目标目录',
  // P2b write API: every mutation answers one of these codes. They are
  // complete sentences (see COMPLETE_HINTS) because the server text explains
  // the protocol, not the fix.
  already_exists: '目标已存在，未覆盖原有内容；请换一个名称或先删除',
  dest_exists: '目标路径已存在，请换一个名称',
  path_exists: '同名文件或目录已存在',
  precondition_required: '该文件已存在，覆盖它需要先读到它的当前版本；请关闭后重新打开编辑器',
  precondition_failed: '文件已被其他操作修改，当前内容与打开时不同；请重新打开后再保存',
  confirm_required: '删除确认失败：确认名称与目标不一致，未执行删除',
  etag_unavailable: '无法获取文件的当前版本（非普通文件或超过 4 MiB），为避免覆盖未知内容已取消保存',
  write_too_large: '内容超过单次写入的 4 MiB 上限，请拆分文件或改用上传',
  // Chunked upload (/api/v1/files/uploads). The session codes are complete
  // sentences because the fix is always "start the upload again".
  upload_expired: '上传会话已过期（24 小时有效），请重新上传',
  upload_not_found: '上传会话不存在或已取消，请重新上传',
  upload_conflict: '上传正在提交或已被取消，请稍后重试或重新上传',
  upload_out_of_order: '上传分片顺序不一致，请重新上传',
  upload_chunk_conflict: '同一分片的内容与已接收的不一致，请重新上传',
  upload_incomplete: '已接收的数据不完整，请重新上传',
  upload_size_mismatch: '上传数据长度与声明的文件大小不一致，请重新上传',
  upload_hash_mismatch: '文件校验失败，内容可能在传输中损坏，请重新上传',
  upload_quota_exceeded: '节点上传临时空间或并发额度已满，请稍后重试',
  upload_unavailable: '节点未启用大文件上传，请升级 agent',
}

// COMPLETE_HINTS are the codes whose hint replaces the server message instead of
// prefixing it. Appending "file etag does not match If-Match" to a sentence that
// already says what to do only adds noise.
const COMPLETE_HINTS = new Set([
  'already_exists',
  'dest_exists',
  'path_exists',
  'precondition_required',
  'precondition_failed',
  'confirm_required',
  'etag_unavailable',
  'write_too_large',
])

export function describeFileError(error: unknown): string {
  if (error instanceof ApiError) {
    // The OS, not policy, refuses these: the panel runs as its own account, and
    // the layout keeps some trees root-owned (www itself, apps, data). invoke
    // maps that EACCES to the same permission_denied code as a policy denial,
    // so the message must be checked before the code hint; a policy denial
    // reads "policy: <path> denied (...)" and never carries these words.
    const raw = error.rawMessage ?? error.message
    if (/permission denied/i.test(raw)) {
      const path = raw.match(/^open (.+?): permission denied$/i)?.[1]
      return path
        ? `面板进程对该路径没有写权限（目录由 root 或服务账号持有）：${path}`
        : '面板进程对该路径没有写权限（目录由 root 或服务账号持有，请改用站点/应用功能）'
    }
    const hint = ERROR_HINTS[error.code]
    if (hint) return COMPLETE_HINTS.has(error.code) ? hint : `${hint}：${error.message}`
    if (/no such file|not a directory/i.test(raw)) {
      // message already carries the path after localization.
      return error.message
    }
    return `${error.code}: ${error.message}`
  }
  return error instanceof Error ? error.message : String(error)
}

// invoke posts one tool call and unwraps the uniform envelope. request()
// already turns 401 into the shared logout, so this path shares that contract.
export async function invoke<T>(tool: string, args: Args, approval?: string): Promise<T> {
  const res = await request<InvokeEnvelope<T>>(
    '/api/invoke',
    { method: 'POST', body: JSON.stringify({ tool, args, approval }) },
    CALL_TIMEOUT_MS,
  )
  if (!res.ok) {
    throw new ApiError(200, res.error?.code ?? 'internal', res.error?.msg ?? '调用失败')
  }
  return res.data
}

// approveWrite runs create → approve and returns the nonce. The same `args`
// object is serialised for both this request and the later invoke, so the
// server-side hash matches; the nonce is single-use and bound to the tool.
async function approveWrite(tool: string, args: Args, risk = 'write'): Promise<string> {
  const created = await request<Approval>(
    '/api/approvals',
    { method: 'POST', body: JSON.stringify({ tool, args, risk, reason: '文件管理' }) },
    CALL_TIMEOUT_MS,
  )
  await request<Approval>(
    `/api/approvals/${encodeURIComponent(created.id)}/approve`,
    { method: 'POST', body: '{}' },
    CALL_TIMEOUT_MS,
  )
  return created.nonce
}

// withApproval stays exported for a future tool call that still needs a nonce;
// the file manager itself no longer uses it — a v1 write names the version it
// replaces instead of spending an approval.
export async function withApproval<T>(tool: string, args: Args): Promise<T> {
  const nonce = await approveWrite(tool, args)
  return invoke<T>(tool, args, nonce)
}

// unwrapV1 keeps the failure path identical to request(): a 200 that still
// carries ok:false is an error, and the agent's code/message reach the page.
function unwrapV1<T>(res: V1Envelope<T>, fallback: string): T {
  if (!res?.ok) {
    throw new ApiError(200, res?.error?.code ?? 'internal', res?.error?.message ?? fallback)
  }
  return res.data
}

// mapFileEntry pins the wire entry to FileEntry. The agent already uses these
// field names; the defaults only cover a field it left out.
function mapFileEntry(raw: FileEntry): FileEntry {
  return {
    name: raw.name,
    path: raw.path,
    dir: !!raw.dir,
    size: raw.size,
    mode: raw.mode ?? '',
    perm: raw.perm ?? '',
    mod_time: raw.mod_time ?? '',
    etag: raw.etag ?? '',
    uid: raw.uid ?? 0,
    gid: raw.gid ?? 0,
    symlink: !!raw.symlink,
    link_target: raw.link_target ?? '',
    sensitive: !!raw.sensitive,
  }
}

// contentError turns the byte endpoint's JSON failure envelope into the same
// ApiError every page already knows how to describe.
async function contentError(res: Response): Promise<ApiError> {
  let body: V1Envelope<unknown> | null = null
  try {
    body = (await res.json()) as V1Envelope<unknown>
  } catch {
    body = null
  }
  return new ApiError(
    res.status,
    body?.error?.code ?? 'internal',
    body?.error?.message ?? (res.statusText || '读取文件失败'),
  )
}

export async function getFileRoots(): Promise<FileRoots> {
  const res = await request<V1Envelope<V1FileRoots>>(
    fileV1('/files/roots'),
    {},
    CALL_TIMEOUT_MS,
  )
  const data = unwrapV1(res, '读取文件根目录失败')
  return { roots: data.roots ?? [] }
}

export interface ListOptions {
  hidden?: boolean
  offset?: number
  limit?: number
}

export async function listFiles(path: string, options: ListOptions = {}): Promise<FileList> {
  const query = new URLSearchParams({ path })
  if (options.hidden) query.set('hidden', '1')
  if (options.offset) query.set('offset', String(options.offset))
  if (options.limit) query.set('limit', String(options.limit))
  const res = await request<V1Envelope<V1FileList>>(
    `${fileV1('/files')}?${query.toString()}`,
    {},
    CALL_TIMEOUT_MS,
  )
  const data = unwrapV1(res, '读取目录失败')
  return {
    path: data.path,
    entries: (data.items ?? []).map(mapFileEntry),
    offset: data.offset ?? options.offset ?? 0,
    total: data.total ?? 0,
    hasMore: !!data.has_more,
    hiddenCount: data.hidden_count ?? 0,
  }
}

export async function getFileProperties(path: string): Promise<FileProperties> {
  const query = new URLSearchParams({ path })
  const res = await request<V1Envelope<FileProperties>>(
    `${fileV1('/files/properties')}?${query.toString()}`,
    {},
    CALL_TIMEOUT_MS,
  )
  const data = unwrapV1(res, '读取文件属性失败')
  return { ...mapFileEntry(data), type: data.type, owner: data.owner, group: data.group,
    readable: !!data.readable, writable: !!data.writable, executable: !!data.executable }
}

export async function statFile(path: string): Promise<FileEntry> {
  const query = new URLSearchParams({ path })
  const res = await request<V1Envelope<FileEntry>>(
    `${fileV1('/files/stat')}?${query.toString()}`,
    {},
    CALL_TIMEOUT_MS,
  )
  return mapFileEntry(unwrapV1(res, '读取文件属性失败'))
}

// readFile reads the raw byte endpoint. /api/v1/files/content is capped at
// 4 MiB by the agent, while the editor only ever displays MAX_READ_BYTES, so
// the caller-side cap stays here. A truncated result is never saved back: the
// editor disables save and the operator downloads the file instead.
//
// The cap counts bytes, not UTF-16 code units: slicing a string at 1M chars
// would let a multi-byte file display several megabytes. The whole body is
// decoded once with a fatal decoder to tell text from binary; a binary body is
// never handed to the editor, because saving it back as text would corrupt it.
export async function readFile(path: string, maxBytes = MAX_READ_BYTES): Promise<FileRead> {
  const query = new URLSearchParams({ path })
  const signal = AbortSignal.timeout(CALL_TIMEOUT_MS)
  let res: Response
  try {
    res = await fetch(`${fileV1('/files/content')}?${query.toString()}`, {
      credentials: 'same-origin',
      signal,
    })
  } catch (e) {
    if (signal.aborted) {
      throw new ApiError(0, 'timeout', `请求超时（${Math.round(CALL_TIMEOUT_MS / 1000)} 秒无响应）`)
    }
    throw e
  }
  // A raw fetch bypasses request(), so it must run the same 401 contract.
  if (res.status === 401) {
    notifyUnauthorized()
    throw new ApiError(401, 'unauthenticated', 'login required')
  }
  if (!res.ok) throw await contentError(res)
  const bytes = new Uint8Array(await res.arrayBuffer())
  const cap = Math.max(0, maxBytes)
  const truncated = bytes.length > cap
  const binary = looksBinary(bytes)
  if (binary) return { path, content: '', truncated, binary: true }
  const view = truncated ? bytes.subarray(0, cap) : bytes
  let content = new TextDecoder().decode(view)
  // A byte-boundary slice can end in the middle of a UTF-8 sequence; drop the
  // replacement character instead of showing it as file content.
  if (truncated && content.endsWith('\uFFFD')) content = content.slice(0, -1)
  return { path, content, truncated, binary: false }
}

// looksBinary refuses what TextDecoder cannot map to UTF-8 and any file with a
// NUL byte. Empty and ASCII files stay text, which is what the editor expects.
function looksBinary(bytes: Uint8Array): boolean {
  if (bytes.includes(0)) return true
  try {
    new TextDecoder('utf-8', { fatal: true }).decode(bytes)
    return false
  } catch {
    return true
  }
}

export async function searchFiles(
  root: string,
  query: string,
  limit = 200,
  hidden = false,
): Promise<FileSearch> {
  const params = new URLSearchParams({ root, q: query, limit: String(limit) })
  if (hidden) params.set('hidden', '1')
  const res = await request<V1Envelope<V1FileSearch>>(
    `${fileV1('/files/search')}?${params.toString()}`,
    {},
    CALL_TIMEOUT_MS,
  )
  const data = unwrapV1(res, '搜索失败')
  return {
    root: data.root,
    hits: (data.items ?? []).map(mapFileEntry),
    truncated: !!data.truncated,
  }
}

// v1WriteJSON posts one mutation to the /api/v1/files BFF and unwraps the
// envelope. A non-2xx answer already arrived as an ApiError from request(), so a
// 409/428 keeps its code instead of turning into a generic "操作失败".
async function v1WriteJSON<T>(path: string, method: string, body: unknown): Promise<T> {
  const res = await request<V1Envelope<T>>(
    path,
    { method, body: JSON.stringify(body) },
    CALL_TIMEOUT_MS,
  )
  return unwrapV1(res, '操作失败')
}

// baseName mirrors path.basename for the delete guard: the agent wants the file
// name echoed back, so the operator's confirmation cannot be replayed onto a
// different path. A trailing slash is not part of the name.
function baseName(path: string): string {
  const trimmed = path.replace(/\/+$/, '')
  const index = trimmed.lastIndexOf('/')
  return index < 0 ? trimmed : trimmed.slice(index + 1)
}

// currentETag returns the etag of an existing file, or null when the path does
// not exist yet. Any other stat failure is rethrown: guessing "new file" would
// turn a permission problem into a confusing 409. A 200 without an etag is a
// regular-but-unhashable file (over 4 MiB, or unreadable), and overwriting it
// without a validator is exactly what this check exists to prevent.
async function currentETag(path: string): Promise<string | null> {
  let entry: FileEntry
  try {
    entry = await statFile(path)
  } catch (e) {
    if (e instanceof ApiError && (e.status === 404 || e.code === 'path_not_found')) return null
    throw e
  }
  const etag = (entry.etag ?? '').trim()
  if (!etag) {
    throw new ApiError(0, 'etag_unavailable', `cannot read the current version of ${path}`)
  }
  return etag
}

export async function createDir(path: string): Promise<FileWriteResult> {
  const data = await v1WriteJSON<V1FileOpResult>(fileV1('/files/directories'), 'POST', { path })
  return { path: data.path ?? path, snapshot_id: data.snapshot_id ?? '' }
}

// writeText PUTs the raw bytes of `content`. The precondition decides create vs
// overwrite: the agent requires a strong If-Match for an existing file (428
// otherwise) and a 409 when the file it has differs from the one we read.
//
// TextEncoder is not optional here: a JSON body would carry UTF-16 code units
// and the agent would store different bytes than the byte count it verifies.
export async function writeText(path: string, content: string): Promise<FileWriteResult> {
  const body = new TextEncoder().encode(content)
  if (body.length > MAX_WRITE_BYTES) {
    throw new ApiError(413, 'write_too_large', 'content exceeds the 4 MiB write limit')
  }
  // The precondition is read before the body is sent, so a conflict does not
  // upload the payload first.
  const etag = await currentETag(path)
  const headers = new Headers({ 'Content-Type': 'text/plain; charset=utf-8' })
  if (etag) headers.set('If-Match', etag)
  else headers.set('If-None-Match', '*')
  const query = new URLSearchParams({ path })
  const res = await request<V1Envelope<V1FileWriteResult>>(
    `${fileV1('/files/content')}?${query.toString()}`,
    { method: 'PUT', headers, body },
    CALL_TIMEOUT_MS,
  )
  const data = unwrapV1(res, '保存文件失败')
  return {
    path: data.path ?? path,
    snapshot_id: data.snapshot_id,
    sha256: data.sha256,
    bytes: data.bytes,
    etag: data.etag,
  }
}

// renamePath and copyPath share one body shape: the agent answers the resolved
// pair plus the snapshot the operation ran under.
async function pathPairOp(
  endpoint: string,
  path: string,
  dest: string,
): Promise<FileWriteResult> {
  const data = await v1WriteJSON<V1FileOpResult>(endpoint, 'POST', { path, dest })
  return {
    path: data.path ?? path,
    dest: data.dest ?? dest,
    snapshot_id: data.snapshot_id ?? '',
    sha256: data.sha256,
    bytes: data.bytes,
  }
}

export function renamePath(path: string, dest: string): Promise<FileWriteResult> {
  return pathPairOp(fileV1('/files/rename'), path, dest)
}

export function copyPath(path: string, dest: string): Promise<FileWriteResult> {
  return pathPairOp(fileV1('/files/copy'), path, dest)
}

// movePath is the single-pair move. The agent's /move endpoint handles the
// cross-device copy fallback that rename cannot.
export async function movePath(path: string, dest: string): Promise<FileWriteResult> {
  const data = await v1WriteJSON<V1FileOpResult>(fileV1('/files/move'), 'POST', { path, dest })
  return { path: data.path ?? path, dest: data.dest ?? dest, snapshot_id: data.snapshot_id ?? '' }
}

export async function createFile(path: string, mode = '0644'): Promise<FileWriteResult> {
  const data = await v1WriteJSON<V1FileOpResult>(fileV1('/files/touch'), 'POST', { path, mode })
  return { path: data.path ?? path, snapshot_id: data.snapshot_id ?? '' }
}

interface V1BatchItem {
  path: string
  dest?: string
  ok: boolean
  skipped?: boolean
  code?: string
  error?: string
  snapshot_id?: string
  sha256?: string
  bytes?: number
  trash_id?: string
}

interface V1BatchResult {
  items: V1BatchItem[]
  succeeded: number
  skipped: number
  failed: number
}

function mapBatch(data: V1BatchResult): FileBatchResult {
  return {
    items: (data.items ?? []).map((item) => ({ ...item })),
    succeeded: data.succeeded ?? 0,
    skipped: data.skipped ?? 0,
    failed: data.failed ?? 0,
  }
}

// batchOp is the shared paste transport. The conflict answer controls what the
// agent does with a target that already exists; the page asks once, before the
// call, and sends the operator's answer.
async function batchOp(
  agentPath: string,
  paths: string[],
  dest: string,
  conflict: ConflictPolicy = 'error',
): Promise<FileBatchResult> {
  const data = await v1WriteJSON<V1BatchResult>(fileV1(agentPath), 'POST', { paths, dest, conflict })
  return mapBatch(data)
}

export function copyPaths(
  paths: string[],
  dest: string,
  conflict: ConflictPolicy = 'error',
): Promise<FileBatchResult> {
  return batchOp('/files/copy', paths, dest, conflict)
}

export function movePaths(
  paths: string[],
  dest: string,
  conflict: ConflictPolicy = 'error',
): Promise<FileBatchResult> {
  return batchOp('/files/move', paths, dest, conflict)
}

export async function renameBatch(
  items: { path: string; name: string }[],
): Promise<FileBatchResult> {
  const data = await v1WriteJSON<V1BatchResult>(fileV1('/files/rename'), 'POST', { items })
  return mapBatch(data)
}

// deletePaths is the multi-selection delete. Trash is the default; permanent
// needs the literal confirmation and is the only irreversible file action.
export async function deletePaths(
  paths: string[],
  permanent = false,
  confirm = '',
): Promise<FileBatchResult> {
  const data = await v1WriteJSON<V1BatchResult>(fileV1('/files/delete'), 'POST', {
    paths,
    permanent,
    confirm,
  })
  return mapBatch(data)
}

// deletePath moves the path into the trash; nothing is unlinked. `confirm` must
// echo the base name, which is the agent's guard against a replayed path.
export async function deletePath(path: string): Promise<FileWriteResult> {
  const query = new URLSearchParams({ path, confirm: baseName(path) })
  const res = await request<V1Envelope<V1FileDeleteResult>>(
    `${fileV1('/files')}?${query.toString()}`,
    { method: 'DELETE' },
    CALL_TIMEOUT_MS,
  )
  const data = unwrapV1(res, '删除失败')
  return {
    path: data.original_path ?? path,
    snapshot_id: data.snapshot_id,
    sha256: data.sha256,
    bytes: data.bytes,
    trash_id: data.trash_id,
    original_path: data.original_path,
    expires_at: data.expires_at,
    dir: data.dir,
  }
}

// chmodPath answers 422 unless mode is 1-4 octal digits; the page sends the
// same "0644" string the field shows.
export async function chmodPath(path: string, mode: string): Promise<FileOpResult> {
  const data = await v1WriteJSON<V1FileOpResult>(fileV1('/files/chmod'), 'POST', { path, mode })
  return { path: data.path ?? path, mode: data.mode ?? mode, snapshot_id: data.snapshot_id }
}

// chown resolves the account names on the node; the panel never touches the
// host account database itself.
export async function chownPath(path: string, user: string, group: string): Promise<FileOpResult> {
  const data = await v1WriteJSON<V1FileOpResult>(fileV1('/files/chown'), 'POST', { path, user, group })
  return { path: data.path ?? path, snapshot_id: data.snapshot_id }
}

// compressPaths and extractArchive are v1 writes: the BFF owns the approval,
// the agent owns the archive, and the result carries the pipeline snapshot the
// page needs for its undo/audit line. An empty format is inferred from dest.
export async function compressPaths(
  paths: string[],
  dest: string,
  format?: string,
): Promise<FileOpResult> {
  const data = await v1WriteJSON<V1FileCompressResult>(fileV1('/files/compress'), 'POST', {
    paths,
    dest,
    format: format ?? '',
  })
  return {
    path: data.path ?? dest,
    snapshot_id: data.snapshot_id ?? '',
    stats: data.stats,
  }
}

export async function extractArchive(path: string, dest: string): Promise<FileOpResult> {
  const data = await v1WriteJSON<V1FileExtractResult>(fileV1('/files/extract'), 'POST', {
    path,
    dest,
  })
  return {
    dest: data.dest ?? dest,
    snapshot_id: data.snapshot_id ?? '',
    stats: data.stats,
  }
}

// --- trash (/api/v1/files/trash) ------------------------------------------
// The shapes are unchanged from the module endpoint, so the trash sheet keeps
// rendering the same fields; only the transport moved.

export async function listTrash(): Promise<FileTrashList> {
  const res = await request<V1Envelope<V1TrashList>>(fileV1('/files/trash'), {}, CALL_TIMEOUT_MS)
  const data = unwrapV1(res, '读取回收站失败')
  return {
    entries: (data.entries ?? []).map((entry) => ({
      id: entry.id,
      original_path: entry.original_path,
      deleted_at: entry.deleted_at ?? '',
      expires_at: entry.expires_at ?? '',
      size: entry.size ?? 0,
      dir: !!entry.dir,
      sha256: entry.sha256 ?? '',
      actor: entry.actor ?? '',
    })),
    keep_days: data.keep_days ?? 0,
    root: data.root ?? '',
  }
}

export async function restoreTrashEntry(id: string): Promise<FileOpResult> {
  const data = await v1WriteJSON<V1TrashRestoreResult>(fileV1('/files/trash/restore'), 'POST', {
    id,
  })
  return { path: data.path, snapshot_id: data.snapshot_id }
}

// purge is the only irreversible call; an empty body clears the whole store.
export async function purgeTrashEntry(id: string): Promise<FileOpResult> {
  const data = await v1WriteJSON<V1TrashPurgeResult>(fileV1('/files/trash/purge'), 'POST', { id })
  return { purged: !!data.purged, removed: data.removed ?? 0 }
}

export async function clearTrash(): Promise<FileOpResult> {
  const data = await v1WriteJSON<V1TrashPurgeResult>(fileV1('/files/trash/purge'), 'POST', {})
  return { purged: !!data.purged, removed: data.removed ?? 0 }
}

// uploadFile picks the transport by size. A body up to 64 MiB uses the
// synchronous endpoint (one request, one approval, no session); a larger file
// uses the three-phase chunked protocol, which never buffers the file in the
// browser or the panel.
//
// The BFF mints the agent approval for both; the browser sends no nonce.
// If-None-Match: * keeps an upload create-only: the agent answers 409 instead
// of overwriting a file this page never read.
export function uploadFile(
  path: string,
  file: File,
  onProgress?: (percent: number) => void,
  signal?: AbortSignal,
): Promise<FileUpload> {
  if (file.size > MAX_SYNC_UPLOAD_BYTES) {
    return uploadFileChunked(path, file, onProgress, signal)
  }
  return uploadFileSync(path, file, onProgress, signal)
}

// MAX_SYNC_UPLOAD_BYTES is the agent's synchronous upload bound. A file at the
// bound still fits one request; one byte more must use a session.
export const MAX_SYNC_UPLOAD_BYTES = 64 << 20

// uploadFileSync is the original one-request upload. XHR is the only browser
// API that reports upload progress, so it cannot go through request().
function uploadFileSync(
  path: string,
  file: File,
  onProgress?: (percent: number) => void,
  signal?: AbortSignal,
): Promise<FileUpload> {
  return new Promise<FileUpload>((resolve, reject) => {
    if (signal?.aborted) {
      reject(cancelledError())
      return
    }
    const xhr = new XMLHttpRequest()
    const query = new URLSearchParams({ path })
    xhr.open('POST', `${fileV1('/files/upload')}?${query.toString()}`)
    xhr.withCredentials = true
    xhr.setRequestHeader('If-None-Match', '*')
    const onAbort = () => xhr.abort()
    signal?.addEventListener('abort', onAbort, { once: true })
    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable && onProgress) {
        onProgress(Math.round((event.loaded / event.total) * 100))
      }
    }
    xhr.onabort = () => {
      signal?.removeEventListener('abort', onAbort)
      reject(cancelledError())
    }
    xhr.onerror = () => {
      signal?.removeEventListener('abort', onAbort)
      reject(new ApiError(0, 'network_error', '上传连接中断'))
    }
    xhr.onload = () => {
      signal?.removeEventListener('abort', onAbort)
      if (xhr.status === 401) {
        notifyUnauthorized()
        reject(new ApiError(401, 'unauthenticated', 'login required'))
        return
      }
      let body: V1Envelope<FileUpload> | null = null
      try {
        body = JSON.parse(xhr.responseText) as V1Envelope<FileUpload>
      } catch {
        body = null
      }
      if (xhr.status < 200 || xhr.status >= 300 || !body?.ok) {
        reject(
          new ApiError(
            xhr.status,
            body?.error?.code ?? 'internal',
            body?.error?.message ?? `上传失败（HTTP ${xhr.status}）`,
          ),
        )
        return
      }
      resolve({
        path: body.data.path ?? path,
        bytes: body.data.bytes ?? file.size,
        sha256: body.data.sha256 ?? '',
        snapshot_id: body.data.snapshot_id ?? '',
      })
    }
    xhr.send(file)
  })
}

// uploadFileChunked runs init → ordered chunks → complete. The file is sliced
// on demand; a slice is handed to XHR, never an ArrayBuffer of the whole file.
// Each chunk is retried twice on a network or 5xx failure: the agent accepts a
// retry of the last committed index when the bytes are identical, so a lost
// answer is not a lost upload.
async function uploadFileChunked(
  path: string,
  file: File,
  onProgress?: (percent: number) => void,
  signal?: AbortSignal,
): Promise<FileUpload> {
  let init: V1Envelope<V1UploadInitResult>
  try {
    init = await request<V1Envelope<V1UploadInitResult>>(
      fileV1('/files/uploads'),
      {
        method: 'POST',
        headers: {
          'If-None-Match': '*',
          'Idempotency-Key': uploadIdempotencyKey(),
          'Content-Type': 'application/json',
        },
        body: JSON.stringify({ path, size: file.size }),
        signal,
      },
    )
  } catch (error) {
    if (signal?.aborted) throw cancelledError()
    throw error
  }
  const session = unwrapV1(init, '开始上传失败')
  try {
    for (let index = 0; index < session.chunks; index += 1) {
      if (signal?.aborted) throw cancelledError()
      const start = index * session.chunk_size
      const end = Math.min(start + session.chunk_size, file.size)
      await putChunk(
        session.upload_id,
        index,
        file.slice(start, end),
        (loaded) => {
          if (!onProgress || file.size <= 0) return
          const sent = start + loaded
          // Keep 100 for the agent's verified answer, not for the last byte.
          onProgress(Math.min(99, Math.round((sent / file.size) * 100)))
        },
        signal,
      )
    }
    const done = await request<V1Envelope<V1FileWriteResult>>(
      `${fileV1('/files/uploads')}/${encodeURIComponent(session.upload_id)}/complete`,
      { method: 'POST', signal },
    )
    const data = unwrapV1(done, '提交上传失败')
    onProgress?.(100)
    return {
      path: data.path ?? path,
      bytes: data.bytes ?? file.size,
      sha256: data.sha256 ?? '',
      snapshot_id: data.snapshot_id ?? '',
    }
  } catch (error) {
    // A session whose transfer stopped would hold staging space until the 24h
    // expiry. Cancel it on every terminal path; a cancel of a committed
    // session is a harmless 404/409 the page ignores.
    void cancelUploadSession(session.upload_id)
    if (signal?.aborted) throw cancelledError()
    throw error
  }
}

// putChunk sends one index and retries a transient failure. The retry is safe
// because the agent's duplicate check compares the bytes, not just the index.
async function putChunk(
  uploadID: string,
  index: number,
  blob: Blob,
  onProgress: (loaded: number) => void,
  signal?: AbortSignal,
): Promise<void> {
  const url = `${fileV1('/files/uploads')}/${encodeURIComponent(uploadID)}/chunks/${index}`
  for (let attempt = 0; ; attempt += 1) {
    try {
      await putChunkOnce(url, blob, onProgress, signal)
      return
    } catch (error) {
      if (signal?.aborted || attempt >= 2 || !retryableUploadError(error)) throw error
      await sleep(300 * (attempt + 1))
    }
  }
}

function putChunkOnce(
  url: string,
  blob: Blob,
  onProgress: (loaded: number) => void,
  signal?: AbortSignal,
): Promise<void> {
  return new Promise<void>((resolve, reject) => {
    if (signal?.aborted) {
      reject(cancelledError())
      return
    }
    const xhr = new XMLHttpRequest()
    xhr.open('PUT', url)
    xhr.withCredentials = true
    xhr.setRequestHeader('Content-Type', 'application/octet-stream')
    const onAbort = () => xhr.abort()
    signal?.addEventListener('abort', onAbort, { once: true })
    const cleanup = () => signal?.removeEventListener('abort', onAbort)
    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable) onProgress(event.loaded)
    }
    xhr.onabort = () => {
      cleanup()
      reject(cancelledError())
    }
    xhr.onerror = () => {
      cleanup()
      reject(new ApiError(0, 'network_error', '上传连接中断'))
    }
    xhr.onload = () => {
      cleanup()
      if (xhr.status === 401) {
        notifyUnauthorized()
        reject(new ApiError(401, 'unauthenticated', 'login required'))
        return
      }
      let body: V1Envelope<unknown> | null = null
      try {
        body = JSON.parse(xhr.responseText) as V1Envelope<unknown>
      } catch {
        body = null
      }
      if (xhr.status >= 200 && xhr.status < 300 && body?.ok) {
        resolve()
        return
      }
      reject(
        new ApiError(
          xhr.status,
          body?.error?.code ?? 'internal',
          body?.error?.message ?? `上传分片失败（HTTP ${xhr.status}）`,
        ),
      )
    }
    xhr.send(blob)
  })
}

// cancelUploadSession removes a session and its staging file. A page that is
// navigating away does not wait for it.
function cancelUploadSession(uploadID: string): Promise<void> {
  return request<V1Envelope<unknown>>(
    `${fileV1('/files/uploads')}/${encodeURIComponent(uploadID)}`,
    { method: 'DELETE' },
    CALL_TIMEOUT_MS,
  )
    .then(() => undefined)
    .catch(() => undefined)
}

// uploadIdempotencyKey makes an init retry replay the session the agent
// already created instead of leaking a second one. crypto.randomUUID is only
// available in a secure context; the fallback is still a stable per-call key.
function uploadIdempotencyKey(): string {
  const cryptoObj = globalThis.crypto as Crypto | undefined
  if (cryptoObj && typeof cryptoObj.randomUUID === 'function') {
    return cryptoObj.randomUUID()
  }
  return `up-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`
}

function retryableUploadError(error: unknown): boolean {
  if (!(error instanceof ApiError)) return false
  return error.status === 0 || error.status >= 500
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

function cancelledError(): ApiError {
  return new ApiError(0, 'upload_canceled', '上传已取消')
}

// downloadUrl is the one file call that is not an XHR: the anchor lets the
// browser stream the body and keep the agent's Content-Disposition filename.
// The BFF proxies /api/v1/files/download to the home node's agent, exactly like
// the reads above, so a download needs no approval and never passes through
// request().
export function downloadUrl(path: string): string {
  return `${fileV1('/files/download')}?${new URLSearchParams({ path }).toString()}`
}
