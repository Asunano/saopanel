// File manager client. Reads are ordinary tool calls; every write mints a
// single-use approval bound to the exact tool + arguments, approves it, and
// sends the same arguments again with the nonce. The server re-checks the
// hash, so an approval minted for one path cannot be spent on another.
// Nothing here builds a shell command: a path only ever travels as the
// `path` argument of a file.* tool, and policy decides on the server.

import { ApiError, notifyUnauthorized, request } from '../api'

export interface FileEntry {
  name: string
  path: string
  dir: boolean
  size: number
  mode?: string
  perm?: string
  mod_time?: string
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
}

export interface FileRead {
  path: string
  content: string
  truncated: boolean
}

export interface FileSearch {
  root: string
  hits: FileEntry[]
  truncated: boolean
}

export interface FileWriteResult {
  snapshot_id: string
  sha256: string
  bytes: number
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

export interface FileOpResult {
  snapshot_id?: string
  path?: string
  dest?: string
  mode?: string
  uid?: number
  gid?: number
  purged?: boolean
  removed?: number
  stats?: { files: number; dirs: number; bytes: number; skipped_symlinks?: number }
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

type Args = Record<string, unknown>

interface UploadBody {
  ok: boolean
  data: FileUpload
  error?: { code?: string; msg?: string }
}

interface FileOpEnvelope<T> {
  ok: boolean
  data: T
  error?: { code?: string; msg?: string }
}

/** invoke body cap on the server is 1MB; larger files go through download. */
export const MAX_READ_BYTES = 1 << 20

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
  trash_target_exists: '原路径已有同名文件，恢复会覆盖它，已拒绝；请先移动或删除目标',
  trash_not_found: '回收站条目不存在或已被清理',
  extract_invalid: '压缩包不安全或已损坏，已拒绝解压',
  extract_target_exists: '解压目标已存在，请换一个目标目录',
}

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
    if (hint) return `${hint}：${error.message}`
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

export async function withApproval<T>(tool: string, args: Args): Promise<T> {
  const nonce = await approveWrite(tool, args)
  return invoke<T>(tool, args, nonce)
}

export function getFileRoots(): Promise<FileRoots> {
  return request<FileRoots>('/api/file/roots')
}

export function listFiles(path: string): Promise<FileList> {
  return invoke<FileList>('file.list', { path })
}

export function statFile(path: string): Promise<FileEntry> {
  return invoke<FileEntry>('file.stat', { path })
}

export function readFile(path: string, maxBytes = MAX_READ_BYTES): Promise<FileRead> {
  return invoke<FileRead>('file.read', { path, max_bytes: maxBytes })
}

export function searchFiles(root: string, query: string, limit = 200): Promise<FileSearch> {
  return invoke<FileSearch>('file.search', { root, query, limit })
}

export function createDir(path: string): Promise<FileWriteResult> {
  return withApproval<FileWriteResult>('file.mkdir', { path })
}

export function writeText(path: string, content: string): Promise<FileWriteResult> {
  return withApproval<FileWriteResult>('file.write', { path, content })
}

export function renamePath(path: string, dest: string): Promise<FileWriteResult> {
  return withApproval<FileWriteResult>('file.rename', { path, dest })
}

export function copyPath(path: string, dest: string): Promise<FileWriteResult> {
  return withApproval<FileWriteResult>('file.copy', { path, dest })
}

export function movePath(path: string, dest: string): Promise<FileWriteResult> {
  return withApproval<FileWriteResult>('file.move', { path, dest })
}

export function deletePath(path: string): Promise<FileWriteResult> {
  return withApproval<FileWriteResult>('file.delete', { path })
}

// v2 operations use the module's JSON endpoints so a multi-path argument is
// not limited by the invoke body contract. The body is exactly the tool
// argument object, which keeps the approval hash identical to the one minted
// for the same `args`.
async function fileOp<T>(action: string, tool: string, args: Args, risk = 'write'): Promise<T> {
  const nonce = await approveWrite(tool, args, risk)
  const query = new URLSearchParams({ approval: nonce })
  const res = await request<FileOpEnvelope<T>>(
    `/api/file/${action}?${query.toString()}`,
    { method: 'POST', body: JSON.stringify(args) },
    CALL_TIMEOUT_MS,
  )
  if (!res.ok) {
    throw new ApiError(200, res.error?.code ?? 'internal', res.error?.msg ?? '操作失败')
  }
  return res.data
}

export function chmodPath(path: string, mode: string): Promise<FileOpResult> {
  return fileOp<FileOpResult>('chmod', 'file.chmod', { path, mode })
}

export function chownPath(path: string, user: string, group: string): Promise<FileOpResult> {
  return fileOp<FileOpResult>('chown', 'file.chown', { path, user, group })
}

export function compressPaths(
  paths: string[],
  dest: string,
  format: string,
): Promise<FileOpResult> {
  return fileOp<FileOpResult>('compress', 'file.compress', { paths, dest, format })
}

export function extractArchive(path: string, dest: string): Promise<FileOpResult> {
  return fileOp<FileOpResult>('extract', 'file.extract', { path, dest })
}

export async function listTrash(): Promise<FileTrashList> {
  const res = await request<{ ok: boolean; data: FileTrashList }>('/api/file/trash', {}, CALL_TIMEOUT_MS)
  return res.data
}

export function restoreTrashEntry(id: string): Promise<FileOpResult> {
  return fileOp<FileOpResult>('trash/restore', 'file.trash_restore', { id })
}

export function purgeTrashEntry(id: string): Promise<FileOpResult> {
  return fileOp<FileOpResult>('trash/purge', 'file.trash_purge', { id }, 'destructive')
}

export function clearTrash(): Promise<FileOpResult> {
  return fileOp<FileOpResult>('trash/purge', 'file.trash_purge', { all: true }, 'destructive')
}

// uploadFile streams the body (no base64, no JSON), so it cannot go through
// request(); XHR is the only browser API that reports upload progress.
export function uploadFile(
  path: string,
  file: File,
  onProgress?: (percent: number) => void,
): Promise<FileUpload> {
  return approveWrite('file.upload', { path }).then(
    (nonce) =>
      new Promise<FileUpload>((resolve, reject) => {
        const xhr = new XMLHttpRequest()
        const query = new URLSearchParams({ path, approval: nonce })
        xhr.open('POST', `/api/file/upload?${query.toString()}`)
        xhr.withCredentials = true
        xhr.upload.onprogress = (event) => {
          if (event.lengthComputable && onProgress) {
            onProgress(Math.round((event.loaded / event.total) * 100))
          }
        }
        xhr.onerror = () => reject(new ApiError(0, 'network_error', '上传连接中断'))
        xhr.onload = () => {
          if (xhr.status === 401) notifyUnauthorized()
          let body: UploadBody | null = null
          try {
            body = JSON.parse(xhr.responseText) as UploadBody
          } catch {
            body = null
          }
          if (xhr.status < 200 || xhr.status >= 300 || !body?.ok) {
            reject(
              new ApiError(
                xhr.status,
                body?.error?.code ?? 'internal',
                body?.error?.msg ?? `上传失败（HTTP ${xhr.status}）`,
              ),
            )
            return
          }
          resolve(body.data)
        }
        xhr.send(file)
      }),
  )
}

export function downloadUrl(path: string): string {
  return `/api/file/download?${new URLSearchParams({ path }).toString()}`
}
