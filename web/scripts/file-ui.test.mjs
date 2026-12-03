// Regression guard for the file manager surface. These are source-level checks
// because the real endpoints only exist after a backend build is deployed; the
// browser E2E covers the running page separately.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('file API reads the policy roots and posts tool calls through invoke', () => {
  const api = read('src/api/file.ts')
  assert.match(api, /request<FileRoots>\('\/api\/file\/roots'\)/)
  assert.match(api, /request<InvokeEnvelope<T>>\(\s*'\/api\/invoke'/)
  // A stalled call must fail with a message, not spin until the browser gives up.
  assert.match(api, /const CALL_TIMEOUT_MS = 60_000/)
  assert.match(api, /timeout: '[^']*超时/)
  assert.match(api, /body: JSON\.stringify\(\{ tool, args, approval \}\)/)
  assert.match(api, /export function listFiles\(path: string\)/)
  assert.match(api, /export function readFile\(path: string, maxBytes = MAX_READ_BYTES\)/)
  assert.match(api, /export function searchFiles\(root: string, query: string, limit = 200\)/)
  assert.match(api, /export function downloadUrl\(path: string\)/)
  assert.match(api, /\/api\/file\/download\?/)
})

test('every write mints, approves and spends a single-use approval nonce', () => {
  const api = read('src/api/file.ts')
  assert.match(api, /request<Approval>\(\s*'\/api\/approvals'/)
  assert.match(api, /risk, reason: '文件管理'/)
  assert.match(api, /\/api\/approvals\/\$\{encodeURIComponent\(created\.id\)\}\/approve/)
  assert.match(api, /export async function withApproval<T>/)
  assert.match(api, /const nonce = await approveWrite\(tool, args\)/)
  assert.match(api, /return invoke<T>\(tool, args, nonce\)/)
  for (const tool of ['file.mkdir', 'file.write', 'file.rename', 'file.copy', 'file.move', 'file.delete']) {
    assert.match(api, new RegExp(`withApproval<FileWriteResult>\\('${tool}'`))
  }
  // The upload path streams a File body, but still spends an approval nonce.
  assert.match(api, /approveWrite\('file\.upload', \{ path \}\)/)
  assert.match(api, /new URLSearchParams\(\{ path, approval: nonce \}\)/)
  assert.match(api, /\/api\/file\/upload\?\$\{query\.toString\(\)\}/)
  assert.match(api, /notifyUnauthorized\(\)/)
  assert.match(api, /xhr\.upload\.onprogress/)
})

test('stable file error codes carry operator-facing Chinese hints', () => {
  const api = read('src/api/file.ts')
  for (const code of [
    'permission_denied',
    'outside_tool_roots',
    'approval_required',
    'approval_expired',
    'file_admin_required',
  ]) {
    assert.match(api, new RegExp(`${code}: '[^']*[\\u4e00-\\u9fff]`))
  }
  assert.match(api, /export function describeFileError/)
})

// The file API is TypeScript, so the runner cannot import it directly.
// Transpile it with the repo's own compiler, stub its single runtime import,
// and evaluate the real module so describeFileError is exercised, not a copy.
async function loadFileApi() {
  const source = read('src/api/file.ts').replace(
    /import\s*\{[^}]*\}\s*from\s*'\.\.\/api'/,
    '',
  )
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m)
  const stub = `export class ApiError extends Error {
  constructor(status, code, message) {
    super(message)
    this.status = status
    this.code = code
  }
}
`
  const url = `data:text/javascript;base64,${Buffer.from(stub + outputText).toString('base64')}`
  return import(url)
}

test('permission_denied tells an OS EACCES apart from a policy denial', async () => {
  const api = await loadFileApi()
  // invoke maps fs.ErrPermission to permission_denied too; the raw message is
  // the only signal that the panel account itself lacks the OS permission.
  const osDenied = api.describeFileError(
    new api.ApiError(403, 'permission_denied', 'open /opt/saopanel/www/text: permission denied'),
  )
  assert.match(osDenied, /面板进程对该路径没有写权限/)
  assert.doesNotMatch(osDenied, /路径不在面板允许的范围内/)

  // policy.DeniedError reads "policy: <path> denied (...)": a real policy
  // refusal must keep the path-scope hint even though the code is the same.
  const policyDenied = api.describeFileError(
    new api.ApiError(403, 'permission_denied', 'policy: /etc/shadow denied (path outside allowed roots, zone=unknown)'),
  )
  assert.match(policyDenied, /路径不在面板允许的范围内，已被安全策略拒绝：policy: \/etc\/shadow denied/)
  assert.doesNotMatch(policyDenied, /面板进程对该路径没有写权限/)

  // Codes without the OS words keep their own hint; the new branch must not
  // swallow them.
  const offline = api.describeFileError(new api.ApiError(503, 'node_offline', 'node offline'))
  assert.match(offline, /节点离线，无法执行文件操作：node offline/)
})

test('ModuleView resolves the file builtin component', () => {
  const view = read('src/views/ModuleView.vue')
  assert.match(view, /const FileView = defineAsyncComponent\(\(\) => import\('.\/file\/index\.vue'\)\)/)
  assert.match(view, /<FileView v-else-if="current\?\.component === 'file'" \/>/)
})

test('file page is admin-only and mounts the browser components', () => {
  const page = read('src/views/file/index.vue')
  assert.match(page, /const isAdmin = computed\(\(\) => session\.user\?\.role === 'admin'\)/)
  assert.match(page, /<PageHeader[\s\S]*title="文件"/)
  assert.match(page, /<UiAlert v-if="!isAdmin" type="warning"/)
  assert.match(page, /if \(!isAdmin\.value\) return/)
  assert.match(page, /browser\.start\(initialPath\)/)
  // "No roots" may only be said after the roots answer, never while loading.
  assert.match(page, /<FileRootsNotice/)
  const notice = read('src/views/file/components/FileRootsNotice.vue')
  assert.match(notice, /v-if="error"/)
  assert.match(notice, /error \|\| \(loaded && rootCount === 0\)/)
  for (const component of [
    'FileToolbar',
    'FileSearchBar',
    'FileTable',
    'FileSearchResults',
    'PathDialog',
    'FileDeleteModal',
    'FileEditorModal',
  ]) {
    assert.match(page, new RegExp(`import ${component} from './components/${component}.vue'`))
    assert.match(page, new RegExp(`<${component}[\\s\\n]`))
  }
})

test('file page restores ?path without dropping unrelated query state', () => {
  const page = read('src/views/file/index.vue')
  assert.match(page, /import \{ useRoute, useRouter \} from 'vue-router'/)
  assert.match(page, /const initialPath = typeof route\.query\.path === 'string'/)
  assert.match(page, /browser\.start\(initialPath\)/)
  assert.match(page, /watch\(\s*\(\) => route\.query\.path/)
  assert.match(page, /path === currentDir\.value/)
  assert.match(page, /router\.replace\(update\) : router\.push\(update\)/)
  assert.match(page, /query: \{ \.\.\.route\.query, path: dir \}/)
})

test('directory navigation clears stale hits and ignores an older listing response', () => {
  const browser = read('src/views/file/useFileBrowser.ts')
  assert.match(browser, /const request = \+\+loadId/)
  assert.match(browser, /if \(request !== loadId\) return/)
  assert.match(browser, /searchResult\.value = null/)
  assert.match(browser, /searchError\.value = ''/)
})

test('delete needs the full path typed before the approval is minted', () => {
  const dialog = read('src/views/file/components/FileDeleteModal.vue')
  assert.match(dialog, /typed\.value === props\.entry\.path/)
  assert.match(dialog, /:disabled="!ready"/)
  assert.match(dialog, /可在回收站恢复/)
  assert.match(dialog, /默认保留 7 天/)
  assert.match(dialog, /移入回收站/)
  const page = read('src/views/file/index.vue')
  assert.match(page, /deleting\.value && \(await browser\.remove\(deleting\.value\)\)/)
  const browser = read('src/views/file/useFileBrowser.ts')
  assert.match(browser, /deletePath\(entry\.path\)/)
})

test('v2 file operations go through approval and the module JSON endpoints', () => {
  const api = read('src/api/file.ts')
  assert.match(api, /async function fileOp<T>\(action: string, tool: string, args: Args/)
  assert.match(api, /`\/api\/file\/\$\{action\}\?\$\{query\.toString\(\)\}`/)
  assert.match(api, /const query = new URLSearchParams\(\{ approval: nonce \}\)/)
  for (const [fn, action, tool] of [
    ['chmodPath', 'chmod', 'file.chmod'],
    ['chownPath', 'chown', 'file.chown'],
    ['compressPaths', 'compress', 'file.compress'],
    ['extractArchive', 'extract', 'file.extract'],
    ['restoreTrashEntry', 'trash/restore', 'file.trash_restore'],
    ['purgeTrashEntry', 'trash/purge', 'file.trash_purge'],
  ]) {
    assert.match(api, new RegExp(`export function ${fn}\\([^)]*\\): Promise<FileOpResult> \\{`))
    assert.match(api, new RegExp(`'${action}', '${tool}'`))
  }
  assert.match(api, /fileOp<FileOpResult>\('trash\/purge', 'file\.trash_purge', \{ all: true \}, 'destructive'\)/)
  assert.match(api, /export async function listTrash\(\): Promise<FileTrashList>/)
  assert.match(api, /request<\{ ok: boolean; data: FileTrashList \}>\('\/api\/file\/trash'/)
  // Owner names never become a shell string: the API only sends JSON fields.
  assert.match(api, /fileOp<FileOpResult>\('chown', 'file\.chown', \{ path, user, group \}\)/)
  for (const code of ['trash_target_exists', 'trash_not_found', 'extract_invalid', 'extract_target_exists']) {
    assert.match(api, new RegExp(`${code}: '[^']*[\\u4e00-\\u9fff]`))
  }
})

test('file page mounts permission, archive and trash surfaces', () => {
  const page = read('src/views/file/index.vue')
  for (const component of [
    'FilePermissionModal',
    'FileCompressModal',
    'FileExtractModal',
    'FileTrashModal',
  ]) {
    assert.match(page, new RegExp(`import ${component} from './components/${component}\\.vue'`))
    assert.match(page, new RegExp(`<${component}[\\s\\n]`))
  }
  assert.match(page, /useFileTrash\(\(\) => browser\.refresh\(\)\)/)
  assert.match(page, /:selected-count="selected\.length"/)
  assert.match(page, /@compress="compressOpen = true"/)
  assert.match(page, /@trash="trashOpen = true"/)
  assert.match(page, /@permission="openPermission"/)
  assert.match(page, /@extract="openExtract"/)
  const trash = read('src/views/file/useFileTrash.ts')
  assert.match(trash, /export function useFileTrash/)
  assert.match(trash, /await restoreTrashEntry\(id\)/)
  assert.match(trash, /await purgeTrashEntry\(id\)/)
  assert.match(trash, /const res = await clearTrash\(\)/)
  assert.match(trash, /if \(onRestored\) await onRestored\(\)/)
})

test('permission dialog validates octal mode and owner names before submitting', () => {
  const dialog = read('src/views/file/components/FilePermissionModal.vue')
  assert.match(dialog, /\^\[0-7\]\{1,4\}\$\//)
  assert.match(dialog, /\/\^\[A-Za-z0-9_\]\[A-Za-z0-9_\.-\]\{0,31\}\$\//)
  assert.match(dialog, /emit\('submit', \{ mode:/)
  assert.match(dialog, /entry\?\.perm \?\? '0644'/)
  const browser = read('src/views/file/useFileBrowser.ts')
  assert.match(browser, /function chmod\(entry: FileEntry, mode: string\)/)
  assert.match(browser, /function chown\(entry: FileEntry, user: string, group: string\)/)
  assert.match(browser, /chmodPath\(entry\.path, mode\)/)
  assert.match(browser, /chownPath\(entry\.path, user, group\)/)
})

test('selection drives compression and the row sheet offers permission and extract', () => {
  const table = read('src/views/file/components/FileTable.vue')
  assert.match(table, /:row-selection="rowSelection"/)
  assert.match(table, /:selected-keys="selected"/)
  assert.match(table, /@update:selected-keys="selectKeys"/)
  assert.match(table, /\(\s*e: 'update:selected', keys: \(string \| number\)\[\]\): void/)
  const toolbar = read('src/views/file/components/FileToolbar.vue')
  assert.match(toolbar, /:disabled="!selectedCount \|\| busy"/)
  assert.match(toolbar, /压缩所选/)
  assert.match(toolbar, /emit\('trash'\)/)
  const sheet = read('src/views/file/components/FileActionsModal.vue')
  assert.match(sheet, /pick\('permission'\)/)
  assert.match(sheet, /pick\('extract'\)/)
  assert.match(sheet, /isArchive/)
})

test('trash sheet restores, purges and clears with explicit confirmation', () => {
  const modal = read('src/views/file/components/FileTrashModal.vue')
  assert.match(modal, /保留 \{\{ keepDays \}\} 天/)
  assert.match(modal, /emit\('restore', record\.id\)/)
  assert.match(modal, /confirmPurge === record\.id \? '确认彻底删除' : '彻底删除'/)
  assert.match(modal, /confirmClear \? '确认清空回收站' : '清空回收站'/)
  assert.match(modal, /overflow-x: auto/)
})

test('upload accepts a batch, sends files sequentially and reports batch progress', () => {
  const browser = read('src/views/file/useFileBrowser.ts')
  assert.match(browser, /async function uploadMany\(files: File\[\]\)/)
  assert.match(browser, /for \(const \[index, file\] of picked\.entries\(\)\)/)
  assert.match(browser, /await uploadFile\(joinPath\(dir, file\.name\), file, \(pct\) =>/)
  assert.match(browser, /uploadIndex\.value = index \+ 1/)
  assert.match(browser, /if \(succeeded > 0 && currentDir\.value === dir\) await load\(dir\)/)
  assert.match(browser, /function upload\(file: File\): Promise<boolean> \{\s*return uploadMany\(\[file\]\)/)
  const toolbar = read('src/views/file/components/FileToolbar.vue')
  assert.match(toolbar, /type="file"/)
  assert.match(toolbar, /multiple/)
  assert.match(toolbar, /emit\('upload', files\)/)
  assert.match(toolbar, /正在上传 \{\{ uploadIndex \}\}\/\{\{ uploadCount \}\}/)
  assert.match(toolbar, /\{\{ uploadProgress \}\}%/)
})

test('files can be dropped onto the listing and an empty directory explains the next step', () => {
  const table = read('src/views/file/components/FileTable.vue')
  assert.match(table, /@dragenter\.prevent="onDragEnter"/)
  assert.match(table, /@dragover\.prevent="onDragOver"/)
  assert.match(table, /@drop\.prevent="onDrop"/)
  assert.match(table, /Array\.from\(event\.dataTransfer\?\.files \?\? \[\]\)/)
  assert.match(table, /emit\('drop', files\)/)
  assert.match(table, /松开鼠标，上传到当前目录/)
  assert.match(table, /拖拽文件到此区域/)
  const page = read('src/views/file/index.vue')
  assert.match(page, /@drop="dropFiles"/)
})

test('row actions stay within three visible controls and use a more sheet', () => {
  const table = read('src/views/file/components/FileTable.vue')
  assert.match(table, /import FileActionsModal from '.\/FileActionsModal\.vue'/)
  assert.match(table, /@click="openMore\(record\)"/)
  assert.match(table, />\s*更多\s*<\/UiButton>/)
  assert.doesNotMatch(table, /@click="emit\('rename'/)
  assert.doesNotMatch(table, /@click="emit\('copy'/)
  assert.doesNotMatch(table, /@click="emit\('move'/)
  assert.doesNotMatch(table, /@click="emit\('delete'/)
  const sheet = read('src/views/file/components/FileActionsModal.vue')
  for (const action of ['edit', 'rename', 'copy', 'move', 'delete']) {
    assert.match(sheet, new RegExp(`emit\\('${action}', entry\\)`))
  }
})

test('path dialogs refuse names with a separator and non-absolute targets', () => {
  const dialog = read('src/views/file/components/PathDialog.vue')
  assert.match(dialog, /text\.includes\('\/'\)/)
  assert.match(dialog, /!text\.startsWith\('\/'\)/)
  assert.match(dialog, /emit\('submit', text\)/)
})

test('preview reads through file.read and saves through the approved file.write', () => {
  const editor = read('src/views/file/components/FileEditorModal.vue')
  assert.match(editor, /await readFile\(props\.entry\.path\)/)
  assert.match(editor, /await writeText\(props\.entry\.path, content\.value\)/)
  assert.match(editor, /truncated\.value = res\.truncated/)
  assert.match(editor, /!truncated\.value/)
  assert.match(editor, /!binary\.value/)
  assert.match(editor, /二进制文件/)
  assert.match(editor, /writable: boolean/)
  assert.match(editor, /:readonly="truncated \|\| !writable"/)
  assert.match(editor, /v-if="writable && !binary && !truncated"/)
  assert.match(read('src/views/file/index.vue'), /:writable="editingWritable"/)
  assert.match(editor, /const discardOpen = ref\(false\)/)
  assert.match(editor, /放弃未保存的修改/)
  assert.match(editor, /!!content \|\| !!original/)
})

test('table scrolls inside its card on narrow screens', () => {
  const table = read('src/views/file/components/FileTable.vue')
  assert.match(table, /class="file-drop"/)
  assert.match(table, /class="file-table-scroll"/)
  assert.match(table, /:scroll="\{ x: '100%', minWidth: 1060 \}"/)
  // The column floor is the table's own scroll prop: Arco writes it inline on
  // the <table>, so a scoped :deep(table) min-width could only restate it.
  assert.doesNotMatch(table, /:deep\(table\)/)
  assert.match(table, /overflow-x: auto/)
  assert.match(table, /overflow-wrap: anywhere/)
  assert.match(table, /white-space: normal/)
  assert.match(table, /:href="downloadUrl\(record\.path\)"/)
})

test('file toolbar constrains the root picker and hides a redundant root crumb', () => {
  const toolbar =
    read('src/views/file/components/FileToolbar.vue') +
    read('src/views/file/components/FileToolbar.css')
  assert.match(toolbar, /class="roots-wrap"/)
  assert.match(toolbar, /<nav v-if="breadcrumbs\.length > 1"/)
  assert.match(toolbar, /\.roots-wrap \{\s*width: var\(--size-280\);/)
})

test('file workbench is one surface with a collapsible phone tree', () => {
  const page = read('src/views/file/index.vue')
  assert.match(page, /class="file-workbench"/)
  assert.match(page, /<FileTreePane/)
  assert.match(page, /:open="treeOpen"/)
  assert.match(page, /<FileRootsNotice/)
  assert.match(page, /<h2 class="file-list-title">搜索结果<\/h2>/)
  assert.doesNotMatch(page, /currentDir \|\| '目录'/)

  const tree = read('src/views/file/components/FileTreePane.vue')
  assert.match(tree, /class="file-tree-pane"/)
  assert.match(tree, /:class="\{ 'is-open': open \}"/)
  assert.match(tree, /@media \(max-width: 900px\)/)
  assert.match(tree, /\.file-tree-pane\.is-open/)

  const toolbar = read('src/views/file/components/FileToolbar.vue')
  assert.match(toolbar, /class="tree-toggle"/)
  assert.match(toolbar, /treeOpen: boolean/)
  assert.match(toolbar, /emit\('toggle-tree'\)/)
})

test('trash sheet scrolls on narrow screens and warns that purge is permanent', () => {
  const modal = read('src/views/file/components/FileTrashModal.vue')
  assert.match(modal, /:scroll="\{ x: '100%', minWidth: 1030 \}"/)
  assert.doesNotMatch(modal, /:deep\(table\)/)
  assert.match(modal, /彻底删除不可恢复/)
  assert.match(modal, /都会永久移除数据/)
  assert.match(modal, /slotName: 'path'/)
})
