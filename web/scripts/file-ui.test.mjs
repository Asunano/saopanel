// Regression guard for the P9-5 file manager. The page is a Windows Explorer
// surface (tree + table + context menu + dialogs) over the v1 agent file API, so
// these checks cover two layers:
//  - the executable client/composable contracts (transpiled and evaluated with
//    stubbed transport, exactly what the browser would send)
//  - source-level layout and dialog checks for what only a rendered page proves
// The real endpoints are exercised by the Go tests; the browser E2E covers the
// running page separately.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')
const flush = () => new Promise((resolve) => setTimeout(resolve, 0))
const entry = (name, path, dir = false) => ({
  name,
  path,
  dir,
  size: dir ? 0 : 1,
  mode: '0644',
  perm: 'rw-r--r--',
  mod_time: '',
  etag: '',
  uid: 0,
  gid: 0,
})

// --- file API module ------------------------------------------------------
// The client is TypeScript, so the runner cannot import it directly. Transpile
// it with the repo's compiler, strip its two runtime imports and evaluate the
// real module against stubs: the tests below assert URLs, methods, headers and
// bodies, not formatting.
let fileApiPromise
function loadFileApi() {
  fileApiPromise ??= (async () => {
    globalThis.__fileNodeState = { nodeId: '' }
    const source = read('src/api/file.ts')
      .replace(/import\s*\{[^}]*\}\s*from\s*'\.\.\/api'/, '')
      .replace(/import\s*\{\s*nodeState\s*\}\s*from\s*'\.\.\/composables\/useNodeContext'/, '')
    const { outputText } = ts.transpileModule(source, {
      compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
    })
    assert.doesNotMatch(outputText, /^\s*import\s/m)
    const stub = `export class ApiError extends Error {
  constructor(status, code, message) {
    super(message)
    this.status = status
    this.code = code
    this.rawMessage = message
  }
}
export function notifyUnauthorized() {
  globalThis.__fileTest.unauthorized += 1
}
export function request(path, init = {}, timeoutMs = 0) {
  return globalThis.__fileTest.onRequest(path, init, timeoutMs)
}
export const nodeState = globalThis.__fileNodeState
`
    const url = `data:text/javascript;base64,${Buffer.from(stub + outputText).toString('base64')}`
    return import(url)
  })()
  return fileApiPromise
}

const envelope = (data) => ({ ok: true, data })
const failure = (code, message) => ({ ok: false, error: { code, message } })

// mockFileApi records every request() call and hands back the queued answers.
// Raw fetch is stubbed too, so a call that bypassed request() would show up in
// fetchCalls instead of being silently served by the test.
function mockFileApi(responses = []) {
  const state = {
    calls: [],
    responses: [...responses],
    fetchCalls: [],
    fetchResponses: [],
    unauthorized: 0,
  }
  state.onRequest = async (path, init = {}, timeoutMs = 0) => {
    state.calls.push({ path, method: init.method ?? 'GET', init, timeoutMs })
    if (!state.responses.length) throw new Error(`unexpected request: ${path}`)
    const next = state.responses.shift()
    if (next instanceof Error) throw next
    return next
  }
  globalThis.__fileTest = state
  globalThis.fetch = async (input, init = {}) => {
    const call = { url: String(input), init }
    state.fetchCalls.push(call)
    if (!state.fetchResponses.length) throw new Error(`unexpected fetch: ${call.url}`)
    const next = state.fetchResponses.shift()
    return typeof next === 'function' ? next(call) : next
  }
  return state
}

function queryOf(path) {
  const url = new URL(path, 'http://panel.test')
  return { pathname: url.pathname, params: url.searchParams }
}

test('file reads use the v1 agent routes and unwrap every envelope field', async () => {
  const api = await loadFileApi()
  const state = mockFileApi([
    envelope({ roots: [{ path: '/srv/www', zone: 'site', write: true }] }),
    envelope({
      path: '/srv/www',
      items: [
        { name: 'a.txt', path: '/srv/www/a.txt', dir: false, size: 3, etag: '"file:abc"' },
        { name: 'logs', path: '/srv/www/logs', dir: true, size: 0 },
      ],
      limit: 200,
      has_more: false,
    }),
    envelope({ name: 'a.txt', path: '/srv/www/a.txt', dir: false, size: 3, etag: '"file:abc"' }),
    envelope({
      root: '/srv/www',
      query: 'a',
      items: [{ name: 'a.txt', path: '/srv/www/a.txt', dir: false, size: 3, etag: '"file:abc"' }],
      truncated: false,
      limit: 50,
    }),
    envelope({
      name: 'a.txt',
      path: '/srv/www/a.txt',
      dir: false,
      size: 3,
      type: 'file',
      owner: 'root',
      group: 'root',
      readable: true,
      writable: false,
      executable: false,
    }),
  ])

  const roots = await api.getFileRoots()
  assert.deepEqual(roots.roots, [{ path: '/srv/www', zone: 'site', write: true }])
  assert.equal(state.calls[0].path, '/api/v1/files/roots')

  const list = await api.listFiles('/srv/www', { hidden: true, limit: 200 })
  const listURL = queryOf(state.calls[1].path)
  assert.equal(listURL.pathname, '/api/v1/files')
  assert.equal(listURL.params.get('path'), '/srv/www')
  assert.equal(listURL.params.get('hidden'), '1')
  assert.equal(listURL.params.get('limit'), '200')
  assert.equal(list.path, '/srv/www')
  assert.deepEqual(list.entries.map((e) => e.name), ['a.txt', 'logs'])
  assert.equal(list.entries[0].etag, '"file:abc"')
  assert.equal(list.entries[0].mode, '')
  assert.equal(list.entries[0].perm, '')
  assert.equal(list.entries[0].sensitive, false)
  assert.equal(list.entries[1].dir, true)
  assert.equal(list.hasMore, false)

  const stat = await api.statFile('/srv/www/a.txt')
  const statURL = queryOf(state.calls[2].path)
  assert.equal(statURL.pathname, '/api/v1/files/stat')
  assert.equal(statURL.params.get('path'), '/srv/www/a.txt')
  assert.equal(stat.etag, '"file:abc"')

  const search = await api.searchFiles('/srv/www', 'a', 50, true)
  const searchURL = queryOf(state.calls[3].path)
  assert.equal(searchURL.pathname, '/api/v1/files/search')
  assert.equal(searchURL.params.get('root'), '/srv/www')
  assert.equal(searchURL.params.get('q'), 'a')
  assert.equal(searchURL.params.get('limit'), '50')
  assert.equal(searchURL.params.get('hidden'), '1')
  assert.deepEqual(search.hits.map((hit) => hit.path), ['/srv/www/a.txt'])
  assert.equal(search.truncated, false)

  const props = await api.getFileProperties('/srv/www/a.txt')
  assert.equal(queryOf(state.calls[4].path).pathname, '/api/v1/files/properties')
  assert.equal(props.type, 'file')
  assert.equal(props.owner, 'root')
  assert.equal(props.readable, true)
  assert.equal(props.writable, false)
})

test('a selected node prefixes every file route through fileV1', async () => {
  const api = await loadFileApi()
  const state = mockFileApi([
    envelope({ roots: [{ path: '/', zone: 'root', write: true }] }),
    envelope({ path: '/', items: [], limit: 200, has_more: false }),
    envelope({ name: 'etc', path: '/etc', dir: true, size: 0 }),
  ])
  api.nodeState.nodeId = 'node/1'
  try {
    assert.equal(api.fileV1('/files/roots'), '/api/nodes/node%2F1/v1/files/roots')
    await api.getFileRoots()
    await api.listFiles('/')
    await api.statFile('/etc')
    for (const call of state.calls) {
      assert.equal(call.path.startsWith('/api/nodes/node%2F1/v1/files'), true, call.path)
    }
  } finally {
    api.nodeState.nodeId = ''
  }
})

test('readFile fetches raw bytes, caps them by byte count and keeps the 401 contract', async () => {
  const api = await loadFileApi()
  const state = mockFileApi()
  state.fetchResponses.push(new Response('abcdef', { status: 200 }))

  const read = await api.readFile('/srv/www/a.txt', 3)
  assert.equal(state.fetchCalls.length, 1)
  const contentURL = queryOf(state.fetchCalls[0].url)
  assert.equal(contentURL.pathname, '/api/v1/files/content')
  assert.equal(contentURL.params.get('path'), '/srv/www/a.txt')
  assert.equal(state.fetchCalls[0].init.credentials, 'same-origin')
  assert.deepEqual(read, { path: '/srv/www/a.txt', content: 'abc', truncated: true, binary: false })
  assert.equal(api.MAX_READ_BYTES, 1 << 20)

  // The cap is bytes, not UTF-16 code units: 3 bytes of "中文" is one character,
  // and the partial second character must not leak through.
  state.fetchResponses.push(new Response(new TextEncoder().encode('中文'), { status: 200 }))
  const multibyte = await api.readFile('/srv/www/zh.txt', 3)
  assert.equal(multibyte.content, '中')
  assert.equal(multibyte.truncated, true)
  assert.equal(multibyte.binary, false)

  // A raw content endpoint returns any regular file verbatim; the editor must
  // be told that it cannot be edited as text.
  state.fetchResponses.push(new Response(new Uint8Array([0x00, 0x01, 0xff]), { status: 200 }))
  const binary = await api.readFile('/srv/www/blob.bin')
  assert.deepEqual(binary, { path: '/srv/www/blob.bin', content: '', truncated: false, binary: true })

  state.fetchResponses.push(
    new Response(JSON.stringify(failure('path_not_found', 'gone')), { status: 404 }),
  )
  await assert.rejects(api.readFile('/srv/www/missing.txt'), (err) => {
    assert.equal(err instanceof api.ApiError, true)
    assert.equal(err.status, 404)
    assert.equal(err.code, 'path_not_found')
    return true
  })

  state.fetchResponses.push(new Response('', { status: 401 }))
  await assert.rejects(api.readFile('/srv/www/a.txt'), (err) => err.code === 'unauthenticated')
  assert.equal(state.unauthorized, 1)

  const download = queryOf(api.downloadUrl('/srv/www/a b.txt'))
  assert.equal(download.pathname, '/api/v1/files/download')
  assert.equal(download.params.get('path'), '/srv/www/a b.txt')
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

test('permission_denied tells an OS EACCES apart from a policy denial', async () => {
  const api = await loadFileApi()
  // The agent maps fs.ErrPermission to permission_denied too; the raw message
  // is the only signal that the panel account itself lacks the OS permission.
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

// --- Explorer composable --------------------------------------------------
// useFileExplorer imports Vue, the API and the toast helper. Strip the imports,
// supply tiny ref/computed and recording API stubs, and evaluate the real
// composable: navigation, clipboard and batch behavior become executable tests
// instead of string matches.
async function loadExplorer(overrides = {}) {
  const calls = []
  const toasts = []
  const defaults = {
    getFileRoots: async () => ({ roots: [{ path: '/', zone: 'root', write: true }] }),
    listFiles: async (path) => ({ path, entries: [], offset: 0, total: 0, hasMore: false }),
    statFile: async (path) => ({
      name: path.split('/').pop() ?? '',
      path,
      dir: false,
      size: 0,
    }),
    getFileProperties: async (path) => ({
      name: path.split('/').pop() ?? '',
      path,
      dir: false,
      size: 0,
      type: 'file',
      readable: true,
      writable: true,
      executable: false,
    }),
    searchFiles: async (root) => ({ root, hits: [], truncated: false }),
    createDir: async (path) => ({ path, snapshot_id: 's' }),
    createFile: async (path) => ({ path, snapshot_id: 's' }),
    renamePath: async (path, dest) => ({ path, dest, snapshot_id: 's' }),
    copyPaths: async (paths, dest) => ({
      items: [],
      succeeded: paths.length,
      skipped: 0,
      failed: 0,
    }),
    movePaths: async (paths) => ({ items: [], succeeded: paths.length, skipped: 0, failed: 0 }),
    deletePaths: async (paths) => ({ items: [], succeeded: paths.length, skipped: 0, failed: 0 }),
    compressPaths: async (paths, dest) => ({ path: dest, snapshot_id: 's' }),
    extractArchive: async (path, dest) => ({ path, dest, snapshot_id: 's' }),
    chmodPath: async (path, mode) => ({ path, mode, snapshot_id: 's' }),
    chownPath: async (path) => ({ path, snapshot_id: 's' }),
    uploadFile: async (path, file, onProgress) => {
      onProgress?.(50)
      return { path, bytes: file.size, sha256: 'sha', snapshot_id: 's' }
    },
    downloadUrl: (path) => `/api/v1/files/download?path=${encodeURIComponent(path)}`,
    describeFileError: (error) => error?.message ?? String(error),
  }
  const impls = { ...defaults, ...overrides }
  const api = {}
  for (const [name, fn] of Object.entries(impls)) {
    api[name] = (...args) => {
      calls.push({ name, args })
      return fn(...args)
    }
  }
  globalThis.__explorerApi = api
  globalThis.__explorerToast = {
    info: (message) => toasts.push({ level: 'info', message }),
    success: (message) => toasts.push({ level: 'success', message }),
    error: (message) => toasts.push({ level: 'error', message }),
  }
  const source = read('src/views/file/useFileExplorer.ts')
    .replace(/^import \{[\s\S]*?\} from 'vue'\n/m, '')
    .replace(/^import \{[\s\S]*?\} from '\.\.\/\.\.\/api\/file'\n/m, '')
    .replace(/^import \{[\s\S]*?\} from '\.\.\/\.\.\/components\/ui'\n/m, '')
  assert.doesNotMatch(source, /^import\s/m)
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m)
  const stub = `const ref = (value) => ({ value })
const computed = (fn) => ({ get value() { return fn() } })
const toast = {
  info: (...args) => globalThis.__explorerToast.info(...args),
  success: (...args) => globalThis.__explorerToast.success(...args),
  error: (...args) => globalThis.__explorerToast.error(...args),
}
${Object.keys(impls)
  .map((name) => `const ${name} = (...args) => globalThis.__explorerApi.${name}(...args)`)
  .join('\n')}
`
  const url = `data:text/javascript;base64,${Buffer.from(stub + outputText).toString('base64')}`
  const mod = await import(url)
  return { browser: mod.useFileExplorer(), helpers: mod, calls, toasts }
}

test('path helpers keep filesystem arithmetic component-safe', async () => {
  const { helpers } = await loadExplorer()
  assert.equal(helpers.joinPath('/', 'a'), '/a')
  assert.equal(helpers.joinPath('/d', 'a'), '/d/a')
  assert.equal(helpers.joinPath('/d/', 'a'), '/d/a')
  assert.equal(helpers.parentDir('/d/a'), '/d')
  assert.equal(helpers.parentDir('/d/a/'), '/d')
  assert.equal(helpers.parentDir('/a'), '/')
  assert.equal(helpers.parentDir('/'), '/')
  assert.equal(helpers.baseName('/d/a/'), 'a')
  assert.equal(helpers.insideRoot('/srv/www/x', '/srv/www'), true)
  assert.equal(helpers.insideRoot('/srv/www', '/srv/www'), true)
  assert.equal(helpers.insideRoot('/srv/wwwx', '/srv/www'), false)
  assert.equal(helpers.formatSize(0), '0 B')
  assert.equal(helpers.formatSize(1024), '1.0 KB')
  assert.equal(helpers.formatSize(10 * 1024 * 1024), '10 MB')
  assert.equal(helpers.formatTime(''), '—')
})

test('directory navigation clears stale hits and ignores an older listing response', async () => {
  const pending = []
  const { browser } = await loadExplorer({
    listFiles: (path) =>
      new Promise((resolve) => {
        pending.push({ path, resolve })
      }),
  })
  browser.searchResult.value = { root: '/a', hits: [], truncated: false }
  browser.searchError.value = 'old error'
  browser.searchQuery.value = 'old query'

  const first = browser.load('/a')
  const second = browser.load('/b')
  assert.equal(browser.loading.value, true)
  assert.equal(browser.searchResult.value, null)
  assert.equal(browser.searchError.value, '')
  assert.equal(browser.searchQuery.value, '')

  // The newer listing answers first; the older one lands late and is dropped.
  pending[1].resolve({ path: '/b', entries: [entry('b.txt', '/b/b.txt')], total: 1, hasMore: false })
  await second
  pending[0].resolve({ path: '/a', entries: [entry('a.txt', '/a/a.txt')], total: 1, hasMore: false })
  await first
  assert.deepEqual(browser.entries.value.map((e) => e.name), ['b.txt'])
  assert.equal(browser.currentDir.value, '/b')
  assert.equal(browser.loading.value, false)

  // A relative path never reaches the network and is explained instead.
  const before = pending.length
  await browser.load('relative')
  assert.equal(pending.length, before)
  assert.match(browser.error.value, /绝对路径/)
})

test('copy, cut and paste follow the clipboard and send one conflict answer', async () => {
  const { browser, calls, toasts } = await loadExplorer()
  browser.currentDir.value = '/dest'
  browser.entries.value = [entry('a.txt', '/dest/a.txt')]
  browser.selection.value = ['/src/a.txt']

  assert.equal(browser.setClipboard('copy'), true)
  assert.equal(browser.clipboard.value.mode, 'copy')
  assert.deepEqual(browser.pasteConflicts(), ['a.txt'])

  // One answer for the whole batch: overwrite is forwarded, not re-asked.
  await browser.paste('overwrite')
  const copied = calls.find((call) => call.name === 'copyPaths')
  assert.deepEqual(copied.args, [['/src/a.txt'], '/dest', 'overwrite'])
  assert.equal(browser.clipboard.value?.mode, 'copy')

  // Cutting a path that already lives in the destination is a no-op, not a
  // conflict, and the clipboard is spent.
  const noop = await loadExplorer()
  noop.browser.currentDir.value = '/dest'
  noop.browser.entries.value = []
  noop.browser.selection.value = ['/dest/a.txt']
  noop.browser.setClipboard('cut')
  assert.deepEqual(noop.browser.pasteConflicts(), [])
  assert.equal(await noop.browser.paste(), true)
  assert.equal(noop.calls.some((call) => call.name === 'movePaths'), false)
  assert.equal(noop.browser.clipboard.value, null)
  assert.match(noop.toasts.at(-1).message, /已经在这个目录中/)

  // A successful cut clears after the batch; a failed one keeps the clipboard
  // so the operator can retry without selecting again.
  const moving = await loadExplorer()
  moving.browser.currentDir.value = '/dest'
  moving.browser.selection.value = ['/src/b.txt']
  moving.browser.setClipboard('cut')
  await moving.browser.paste('skip')
  assert.deepEqual(moving.calls.find((call) => call.name === 'movePaths').args, [
    ['/src/b.txt'],
    '/dest',
    'skip',
  ])
  assert.equal(moving.browser.clipboard.value, null)

  const failing = await loadExplorer({
    movePaths: async (paths) => ({
      items: [{ path: paths[0], ok: false, error: 'path_denied' }],
      succeeded: 0,
      skipped: 0,
      failed: 1,
    }),
  })
  failing.browser.currentDir.value = '/dest'
  failing.browser.selection.value = ['/src/c.txt']
  failing.browser.setClipboard('cut')
  await failing.browser.paste()
  assert.equal(failing.browser.clipboard.value?.mode, 'cut')
  assert.match(failing.toasts.find((t) => t.level === 'error').message, /失败 1 项/)

  assert.equal(toasts.some((t) => t.level === 'error'), false)
})

test('create, rename, move, delete, compress, extract, chmod and chown use the v1 client', async () => {
  const { browser, calls } = await loadExplorer()
  browser.currentDir.value = '/d'
  browser.selection.value = ['/d/a']

  assert.equal(await browser.createFolder('new'), true)
  assert.deepEqual(calls.find((c) => c.name === 'createDir').args, ['/d/new'])

  const created = await browser.createEmptyFile('empty.txt')
  assert.equal(created.path, '/d/empty.txt')
  assert.deepEqual(calls.find((c) => c.name === 'createFile').args, ['/d/empty.txt'])

  await browser.rename(entry('a', '/d/a'), 'b')
  assert.deepEqual(calls.find((c) => c.name === 'renamePath').args, ['/d/a', '/d/b'])

  await browser.moveInto(['/x/y'], '/x/sub')
  assert.deepEqual(calls.find((c) => c.name === 'movePaths').args, [['/x/y'], '/x/sub', 'error'])

  await browser.removePaths(['/d/a'])
  assert.deepEqual(calls.find((c) => c.name === 'deletePaths').args, [['/d/a'], false, ''])
  await browser.removePaths(['/d/a'], true)
  assert.deepEqual(calls.filter((c) => c.name === 'deletePaths').at(-1).args, [
    ['/d/a'],
    true,
    'DELETE',
  ])

  // refresh() prunes a selection that no longer exists in the listing, so the
  // compression selection is made after the last navigation.
  browser.selection.value = ['/d/a']
  browser.entries.value = [entry('a', '/d/a')]
  await browser.compressSelection('/d/a.zip', 'zip')
  assert.deepEqual(calls.find((c) => c.name === 'compressPaths').args, [['/d/a'], '/d/a.zip', 'zip'])

  await browser.extract(entry('a.zip', '/d/a.zip'), '/d/out')
  assert.deepEqual(calls.find((c) => c.name === 'extractArchive').args, ['/d/a.zip', '/d/out'])

  await browser.chmod(entry('a', '/d/a'), '0640')
  assert.deepEqual(calls.find((c) => c.name === 'chmodPath').args, ['/d/a', '0640'])

  await browser.chown(entry('a', '/d/a'), 'www-data', 'www-data')
  assert.deepEqual(calls.find((c) => c.name === 'chownPath').args, [
    '/d/a',
    'www-data',
    'www-data',
  ])

  await browser.openProperties(entry('a', '/d/a'))
  assert.equal(browser.properties.value.path, '/d/a')

  browser.searchQuery.value = 'a'
  await browser.search()
  assert.equal(browser.searchResult.value.root, '/d')
  assert.deepEqual(calls.find((c) => c.name === 'searchFiles').args, ['/d', 'a', 300, false])
  browser.searchQuery.value = ''
  await browser.search()
  assert.match(browser.searchError.value, /请输入搜索关键词/)
})

test('upload sends a batch sequentially, reports byte-weighted progress and can be cancelled', async () => {
  const uploads = []
  const { browser, toasts, calls } = await loadExplorer({
    uploadFile: (path, file, onProgress, signal) =>
      new Promise((resolve) => {
        uploads.push({ path, file, onProgress, signal, resolve })
      }),
  })
  browser.currentDir.value = '/d'
  const f1 = { name: 'a.bin', size: 2 }
  const f2 = { name: 'b.bin', size: 8 }

  const pending = browser.uploadFiles([f1, f2], '/d')
  await flush()
  assert.equal(uploads.length, 1, 'the second file waits for the first')
  assert.deepEqual(uploads[0].path, '/d/a.bin')
  assert.equal(uploads[0].signal instanceof AbortSignal, true)
  uploads[0].onProgress(50)
  assert.equal(browser.transfer.value.percent, 10) // 1 of 10 bytes sent
  uploads[0].resolve({ path: '/d/a.bin', bytes: 2, sha256: '', snapshot_id: 's' })

  await flush()
  assert.equal(uploads.length, 2)
  uploads[1].onProgress(50)
  assert.equal(browser.transfer.value.percent, 60) // 2 + 4 of 10 bytes sent
  uploads[1].resolve({ path: '/d/b.bin', bytes: 8, sha256: '', snapshot_id: 's' })
  assert.equal(await pending, true)
  assert.equal(browser.transfer.value, null)
  assert.match(toasts.at(-1).message, /已上传 2 个文件/)
  assert.equal(calls.filter((c) => c.name === 'listFiles').length, 1)

  // One failing file does not stop the rest; the operator sees which one.
  let attempt = 0
  const mixed = await loadExplorer({
    uploadFile: async (path) => {
      attempt += 1
      if (attempt === 2) throw new Error('quota exceeded')
      return { path, bytes: 1, sha256: '', snapshot_id: 's' }
    },
  })
  mixed.browser.currentDir.value = '/d'
  assert.equal(await mixed.browser.uploadFiles([f1, f2], '/d'), true)
  assert.match(mixed.toasts.find((t) => t.level === 'error').message, /b\.bin.*quota exceeded/)

  // Cancel aborts the in-flight upload; the API deletes the staged session.
  const started = []
  const cancellable = await loadExplorer({
    uploadFile: (path, file, onProgress, signal) =>
      new Promise((resolve, reject) => {
        started.push({ path, signal })
        signal?.addEventListener('abort', () => reject(new Error('upload canceled')))
      }),
  })
  cancellable.browser.currentDir.value = '/d'
  const batch = cancellable.browser.uploadFiles([f1, f2], '/d')
  await flush()
  assert.equal(started.length, 1)
  cancellable.browser.cancelUpload()
  assert.equal(started[0].signal.aborted, true)
  assert.equal(await batch, false)
  await flush()
  assert.equal(started.length, 1, 'the next file never starts after cancel')
  assert.equal(cancellable.browser.transfer.value, null)
  assert.match(cancellable.toasts.at(-1).message, /已取消上传/)
  assert.equal(cancellable.toasts.some((t) => t.level === 'error'), false)
})

// --- file API mutations ---------------------------------------------------

test('file mutations are request() calls on the v1 routes, never invoke or approvals', async () => {
  const api = await loadFileApi()
  const state = mockFileApi([
    envelope({ path: '/srv/www/new', snapshot_id: 'snap-mkdir' }),
    envelope({ path: '/srv/www/a.txt', dest: '/srv/www/b.txt', snapshot_id: 'snap-rename' }),
    envelope({ path: '/srv/www/a.txt', dest: '/srv/www/c.txt', snapshot_id: 'snap-copy' }),
    envelope({ path: '/srv/www/a.txt', dest: '/srv/www/d.txt', snapshot_id: 'snap-move' }),
    envelope({ path: '/srv/www/a.txt', mode: '0640', snapshot_id: 'snap-chmod' }),
    envelope({ path: '/srv/www/a.txt', user: 'www-data', group: 'www-data', snapshot_id: 'snap-chown' }),
    envelope({
      path: '/srv/www/bundle.tar.gz',
      format: 'tar.gz',
      snapshot_id: 'snap-compress',
      stats: { files: 2, dirs: 1, bytes: 10 },
    }),
    envelope({
      dest: '/srv/www/unpacked',
      format: 'zip',
      snapshot_id: 'snap-extract',
      stats: { files: 2, dirs: 1, bytes: 10 },
    }),
    envelope({
      entries: [
        {
          id: 't1',
          original_path: '/srv/www/gone.txt',
          deleted_at: '2026-12-01T00:00:00Z',
          expires_at: '2026-12-08T00:00:00Z',
          size: 3,
          dir: false,
          sha256: 'sha-g',
          actor: 'admin',
        },
      ],
      keep_days: 7,
      root: '/srv/www',
    }),
    envelope({ path: '/srv/www/gone.txt', trash_id: 't1', snapshot_id: 'snap-restore' }),
    envelope({ purged: true, removed: 1 }),
    envelope({ purged: true, removed: 3 }),
    envelope({
      trash_id: 't2',
      original_path: '/srv/www/old.txt',
      expires_at: '2026-12-08T00:00:00Z',
      snapshot_id: 'snap-delete',
      bytes: 3,
      sha256: 'sha-d',
      dir: false,
    }),
    envelope({ items: [], succeeded: 2, skipped: 0, failed: 0 }),
    envelope({ items: [], succeeded: 1, skipped: 1, failed: 0 }),
    envelope({ items: [], succeeded: 2, skipped: 0, failed: 0 }),
    envelope({ items: [], succeeded: 2, skipped: 0, failed: 0 }),
  ])

  assert.deepEqual(await api.createDir('/srv/www/new'), {
    path: '/srv/www/new',
    snapshot_id: 'snap-mkdir',
  })
  await api.renamePath('/srv/www/a.txt', '/srv/www/b.txt')
  await api.copyPath('/srv/www/a.txt', '/srv/www/c.txt')
  await api.movePath('/srv/www/a.txt', '/srv/www/d.txt')
  assert.equal((await api.chmodPath('/srv/www/a.txt', '0640')).mode, '0640')
  await api.chownPath('/srv/www/a.txt', 'www-data', 'www-data')
  const compressed = await api.compressPaths(
    ['/srv/www/a.txt', '/srv/www/logs'],
    '/srv/www/bundle.tar.gz',
  )
  assert.deepEqual(compressed.stats, { files: 2, dirs: 1, bytes: 10 })
  await api.extractArchive('/srv/www/bundle.tar.gz', '/srv/www/unpacked')
  const trash = await api.listTrash()
  assert.equal(trash.keep_days, 7)
  assert.deepEqual(trash.entries.map((item) => item.id), ['t1'])
  await api.restoreTrashEntry('t1')
  assert.deepEqual(await api.purgeTrashEntry('t1'), { purged: true, removed: 1 })
  assert.deepEqual(await api.clearTrash(), { purged: true, removed: 3 })
  const deleted = await api.deletePath('/srv/www/old.txt')
  assert.equal(deleted.trash_id, 't2')
  assert.equal(deleted.original_path, '/srv/www/old.txt')

  // P9-5 batch shapes: the Explorer's multi-selection paste and delete.
  const copied = await api.copyPaths(['/a', '/b'], '/dest', 'rename')
  assert.equal(copied.succeeded, 2)
  const moved = await api.movePaths(['/a'], '/dest', 'skip')
  assert.equal(moved.skipped, 1)
  await api.renameBatch([{ path: '/a', name: 'b' }, { path: '/c', name: 'd' }])
  await api.deletePaths(['/a', '/b'], true, 'DELETE')

  assert.equal(state.calls.length, 17)
  const [
    mkdir, rename, copy, movePair, chmod, chown, compress, extract, trashList, restore,
    purge, clear, remove, copyMany, moveMany, renameMany, removeMany,
  ] = state.calls

  assert.equal(mkdir.path, '/api/v1/files/directories')
  assert.equal(mkdir.method, 'POST')
  assert.deepEqual(JSON.parse(mkdir.init.body), { path: '/srv/www/new' })

  assert.equal(rename.path, '/api/v1/files/rename')
  assert.deepEqual(JSON.parse(rename.init.body), { path: '/srv/www/a.txt', dest: '/srv/www/b.txt' })

  assert.equal(copy.path, '/api/v1/files/copy')
  assert.deepEqual(JSON.parse(copy.init.body), { path: '/srv/www/a.txt', dest: '/srv/www/c.txt' })

  // A single move is /move, not a rename: the agent may copy across devices.
  assert.equal(movePair.path, '/api/v1/files/move')
  assert.deepEqual(JSON.parse(movePair.init.body), {
    path: '/srv/www/a.txt',
    dest: '/srv/www/d.txt',
  })

  assert.equal(chmod.path, '/api/v1/files/chmod')
  assert.deepEqual(JSON.parse(chmod.init.body), { path: '/srv/www/a.txt', mode: '0640' })

  assert.equal(chown.path, '/api/v1/files/chown')
  assert.deepEqual(JSON.parse(chown.init.body), {
    path: '/srv/www/a.txt',
    user: 'www-data',
    group: 'www-data',
  })

  assert.equal(compress.path, '/api/v1/files/compress')
  assert.deepEqual(JSON.parse(compress.init.body), {
    paths: ['/srv/www/a.txt', '/srv/www/logs'],
    dest: '/srv/www/bundle.tar.gz',
    format: '',
  })

  assert.equal(extract.path, '/api/v1/files/extract')
  assert.deepEqual(JSON.parse(extract.init.body), {
    path: '/srv/www/bundle.tar.gz',
    dest: '/srv/www/unpacked',
  })

  assert.equal(trashList.path, '/api/v1/files/trash')
  assert.equal(trashList.method, 'GET')
  assert.equal(restore.path, '/api/v1/files/trash/restore')
  assert.deepEqual(JSON.parse(restore.init.body), { id: 't1' })
  assert.equal(purge.path, '/api/v1/files/trash/purge')
  assert.deepEqual(JSON.parse(purge.init.body), { id: 't1' })
  assert.equal(clear.path, '/api/v1/files/trash/purge')
  assert.deepEqual(JSON.parse(clear.init.body), {})

  const removeURL = queryOf(remove.path)
  assert.equal(removeURL.pathname, '/api/v1/files')
  assert.equal(removeURL.params.get('path'), '/srv/www/old.txt')
  // The single delete guard echoes the base name, never the whole path.
  assert.equal(removeURL.params.get('confirm'), 'old.txt')
  assert.equal(remove.method, 'DELETE')
  assert.equal(remove.init.body, undefined)

  assert.equal(copyMany.path, '/api/v1/files/copy')
  assert.deepEqual(JSON.parse(copyMany.init.body), {
    paths: ['/a', '/b'],
    dest: '/dest',
    conflict: 'rename',
  })
  assert.equal(moveMany.path, '/api/v1/files/move')
  assert.deepEqual(JSON.parse(moveMany.init.body), {
    paths: ['/a'],
    dest: '/dest',
    conflict: 'skip',
  })
  assert.equal(renameMany.path, '/api/v1/files/rename')
  assert.deepEqual(JSON.parse(renameMany.init.body), {
    items: [{ path: '/a', name: 'b' }, { path: '/c', name: 'd' }],
  })
  assert.equal(removeMany.path, '/api/v1/files/delete')
  assert.deepEqual(JSON.parse(removeMany.init.body), {
    paths: ['/a', '/b'],
    permanent: true,
    confirm: 'DELETE',
  })

  // No mutation mints an approval in the browser, and none may escape
  // request(): it is the one place that adds CSRF and turns 401 into logout.
  assert.equal(state.calls.every((call) => call.path.startsWith('/api/v1/files')), true)
  assert.equal(
    state.calls.some(
      (call) => call.path.startsWith('/api/invoke') || call.path.startsWith('/api/approvals'),
    ),
    false,
  )
  assert.equal(state.fetchCalls.length, 0)
  assert.match(read('src/api.ts'), /CSRF_HEADER = 'X-CSRF-Token'/)
  assert.match(read('src/api.ts'), /addCsrf\(/)
})

test('writeText states the version it replaces and refuses an unverifiable overwrite', async () => {
  const api = await loadFileApi()
  const state = mockFileApi([
    envelope({ name: 'a.txt', path: '/srv/a.txt', dir: false, size: 3, etag: '"file:abc"' }),
    envelope({
      path: '/srv/a.txt',
      sha256: 'sha',
      bytes: 3,
      etag: '"file:def"',
      snapshot_id: 'snap',
    }),
  ])

  const saved = await api.writeText('/srv/a.txt', 'hey')
  assert.equal(state.calls.length, 2)
  const [stat, put] = state.calls
  assert.equal(queryOf(stat.path).pathname, '/api/v1/files/stat')
  assert.equal(queryOf(stat.path).params.get('path'), '/srv/a.txt')
  assert.equal(queryOf(put.path).pathname, '/api/v1/files/content')
  assert.equal(put.method, 'PUT')
  const headers = new Headers(put.init.headers)
  assert.equal(headers.get('If-Match'), '"file:abc"')
  assert.equal(headers.get('If-None-Match'), null)
  assert.equal(new TextDecoder().decode(put.init.body), 'hey')
  assert.deepEqual(saved, {
    path: '/srv/a.txt',
    snapshot_id: 'snap',
    sha256: 'sha',
    bytes: 3,
    etag: '"file:def"',
  })

  // A create asserts If-None-Match: * and sends no If-Match.
  state.responses.push(new api.ApiError(404, 'path_not_found', 'missing'))
  state.responses.push(
    envelope({
      path: '/srv/new.txt',
      sha256: 'sha2',
      bytes: 1,
      etag: '"file:1"',
      snapshot_id: 'snap2',
    }),
  )
  await api.writeText('/srv/new.txt', 'x')
  const createHeaders = new Headers(state.calls.at(-1).init.headers)
  assert.equal(createHeaders.get('If-None-Match'), '*')
  assert.equal(createHeaders.get('If-Match'), null)

  // A regular file whose etag cannot be read must not be overwritten blindly.
  const beforeUnverifiable = state.calls.length
  state.responses.push(
    envelope({ name: 'big.bin', path: '/srv/big.bin', dir: false, size: 5, etag: '' }),
  )
  await assert.rejects(api.writeText('/srv/big.bin', 'x'), (err) => err.code === 'etag_unavailable')
  assert.equal(state.calls.length, beforeUnverifiable + 1)
  assert.equal(queryOf(state.calls.at(-1).path).pathname, '/api/v1/files/stat')

  // The size guard runs before the stat, so an oversized paste never reaches
  // the network.
  const beforeOversize = state.calls.length
  await assert.rejects(
    api.writeText('/srv/huge.txt', 'x'.repeat((4 << 20) + 1)),
    (err) => err.code === 'write_too_large',
  )
  assert.equal(state.calls.length, beforeOversize)
})

class FakeXHR {
  constructor(instances) {
    this.headers = {}
    this.upload = {}
    this.status = 0
    this.responseText = ''
    this.withCredentials = false
    instances.push(this)
  }
  open(method, url) {
    this.method = method
    this.url = url
  }
  setRequestHeader(name, value) {
    this.headers[name] = value
  }
  send(body) {
    this.body = body
  }
  abort() {
    this.aborted = true
    this.onabort?.()
  }
}

test('upload streams a create-only body to /api/v1/files/upload without an approval', async () => {
  const api = await loadFileApi()
  const state = mockFileApi()
  const instances = []
  const previous = globalThis.XMLHttpRequest
  globalThis.XMLHttpRequest = class extends FakeXHR {
    constructor() {
      super(instances)
    }
  }
  try {
    const file = { name: 'a.bin', size: 3 }
    const progress = []
    const pending = api.uploadFile('/srv/a.bin', file, (pct) => progress.push(pct))
    const xhr = instances[0]
    xhr.upload.onprogress({ lengthComputable: true, loaded: 1, total: 4 })
    assert.deepEqual(progress, [25])
    xhr.status = 200
    xhr.responseText = JSON.stringify(
      envelope({ path: '/srv/a.bin', bytes: 3, sha256: 'sha', snapshot_id: 'snap' }),
    )
    xhr.onload()

    assert.deepEqual(await pending, {
      path: '/srv/a.bin',
      bytes: 3,
      sha256: 'sha',
      snapshot_id: 'snap',
    })
    const target = queryOf(xhr.url)
    assert.equal(target.pathname, '/api/v1/files/upload')
    assert.equal(target.params.get('path'), '/srv/a.bin')
    assert.equal(xhr.method, 'POST')
    assert.equal(xhr.withCredentials, true)
    assert.equal(xhr.headers['If-None-Match'], '*')
    assert.equal(xhr.body, file)
    assert.equal(state.calls.length, 0)
    assert.equal(state.unauthorized, 0)

    // The raw transport still follows the shared 401 contract.
    const denied = api.uploadFile('/srv/b.bin', { name: 'b.bin', size: 1 })
    instances[1].status = 401
    instances[1].onload()
    await assert.rejects(denied, (err) => err.code === 'unauthenticated')
    assert.equal(state.unauthorized, 1)

    // A failed envelope keeps the agent's code instead of a generic error.
    const rejected = api.uploadFile('/srv/c.bin', { name: 'c.bin', size: 1 })
    instances[2].status = 409
    instances[2].responseText = JSON.stringify(failure('already_exists', 'exists'))
    instances[2].onload()
    await assert.rejects(rejected, (err) => err.code === 'already_exists')
  } finally {
    globalThis.XMLHttpRequest = previous
  }
  // The upload is XHR-only because it reports progress; api.ts patches XHR so
  // that same-origin writes still carry the double-submit header.
  assert.match(read('src/api.ts'), /installCsrfXhr\(\)/)
})

test('files over 64 MiB use the chunked protocol with progress, retry and cancel', async () => {
  const api = await loadFileApi()
  const source = read('src/api/file.ts')
  assert.match(source, /export const MAX_SYNC_UPLOAD_BYTES = 64 << 20/)
  assert.match(source, /if \(file\.size > MAX_SYNC_UPLOAD_BYTES\)/)
  assert.match(source, /return uploadFileChunked\(path, file, onProgress, signal\)/)
  // Init, ordered chunks, complete and cancel are the agent routes, prefixed
  // by fileV1 so a selected node is addressed too.
  assert.match(source, /fileV1\('\/files\/uploads'\)/)
  assert.match(source, /\/chunks\/\$\{index\}/)
  assert.match(source, /\/complete/)
  assert.match(source, /Idempotency-Key/)
  assert.match(source, /file\.slice\(start, end\)/)
  assert.match(source, /onProgress\(Math\.min\(99/)
  assert.match(source, /function cancelUploadSession/)
  assert.match(source, /\{ method: 'DELETE' \}/)

  const file = {
    name: 'big.bin',
    size: (64 << 20) + 1,
    slice(start, end) {
      return { start, end, size: end - start }
    },
  }
  const uploadID = '0123456789abcdef0123456789abcdef'
  const init = envelope({
    upload_id: uploadID,
    upload_url: '/v1/files/uploads',
    path: '/srv/big.bin',
    size: file.size,
    chunk_size: 64,
    chunks: 2,
    max_bytes: 2 << 30,
    expires_at: '2026-12-08T00:00:00Z',
  })
  const done = envelope({
    path: '/srv/big.bin',
    sha256: 'sha',
    bytes: file.size,
    etag: '"file:big"',
    snapshot_id: 'snap',
  })

  const state = mockFileApi([init, done])
  const instances = []
  const previous = globalThis.XMLHttpRequest
  globalThis.XMLHttpRequest = class extends FakeXHR {
    constructor() {
      super(instances)
    }
  }
  const respond = (xhr, loaded) => {
    xhr.upload.onprogress?.({ lengthComputable: true, loaded, total: 64 })
    xhr.status = 200
    xhr.responseText = JSON.stringify(envelope({}))
    xhr.onload()
  }
  try {
    const progress = []
    const pending = api.uploadFile('/srv/big.bin', file, (pct) => progress.push(pct))
    const settle = async () => {
      for (let i = 0; i < 5; i += 1) await flush()
    }
    await settle()
    assert.equal(state.calls[0].path, '/api/v1/files/uploads')
    assert.equal(state.calls[0].method, 'POST')
    assert.deepEqual(JSON.parse(state.calls[0].init.body), {
      path: '/srv/big.bin',
      size: file.size,
    })
    const initHeaders = new Headers(state.calls[0].init.headers)
    assert.equal(initHeaders.get('If-None-Match'), '*')
    assert.match(initHeaders.get('Idempotency-Key'), /^[\w-]{8,}$/)

    assert.equal(instances.length, 1)
    assert.equal(queryOf(instances[0].url).pathname, `/api/v1/files/uploads/${uploadID}/chunks/0`)
    assert.equal(instances[0].method, 'PUT')
    assert.equal(instances[0].headers['Content-Type'], 'application/octet-stream')
    assert.equal(instances[0].body.start, 0)
    assert.equal(instances[0].body.end, 64)
    respond(instances[0], 64)

    await settle()
    assert.equal(instances.length, 2)
    assert.equal(queryOf(instances[1].url).pathname, `/api/v1/files/uploads/${uploadID}/chunks/1`)
    respond(instances[1], 0)

    const result = await pending
    assert.deepEqual(result, {
      path: '/srv/big.bin',
      bytes: file.size,
      sha256: 'sha',
      snapshot_id: 'snap',
    })
    assert.equal(state.calls[1].path, `/api/v1/files/uploads/${uploadID}/complete`)
    assert.equal(state.calls[1].method, 'POST')
    assert.equal(progress.at(-1), 100)
    assert.equal(progress.slice(0, -1).every((pct) => pct <= 99), true)

    // Aborting mid-chunk deletes the agent session instead of leaving the
    // staged bytes to expire a day later.
    const cancelState = mockFileApi([init])
    const cancelInstances = []
    globalThis.XMLHttpRequest = class extends FakeXHR {
      constructor() {
        super(cancelInstances)
      }
    }
    const controller = new AbortController()
    const cancelled = api.uploadFile('/srv/big.bin', file, undefined, controller.signal)
    for (let i = 0; i < 5; i += 1) await flush()
    assert.equal(cancelInstances.length, 1)
    controller.abort()
    await assert.rejects(cancelled, (err) => err.code === 'upload_canceled')
    for (let i = 0; i < 5; i += 1) await flush()
    assert.equal(
      cancelState.calls.some(
        (call) => call.method === 'DELETE' && call.path === `/api/v1/files/uploads/${uploadID}`,
      ),
      true,
    )
  } finally {
    globalThis.XMLHttpRequest = previous
  }
})

test('chown is a v1 write with node-resolved owners, never a browser approval', async () => {
  const api = await loadFileApi()
  const state = mockFileApi([
    envelope({
      path: '/srv/www/a.txt',
      user: 'www-data',
      group: 'www-data',
      snapshot_id: 'snap-chown',
    }),
  ])

  const result = await api.chownPath('/srv/www/a.txt', 'www-data', 'www-data')
  assert.deepEqual(result, { path: '/srv/www/a.txt', snapshot_id: 'snap-chown' })
  assert.equal(state.calls.length, 1)

  const [chown] = state.calls
  assert.equal(chown.path, '/api/v1/files/chown')
  assert.equal(chown.method, 'POST')
  // Owner names stay a JSON body so they never become a shell string; the node
  // resolves them against its own account database.
  assert.deepEqual(JSON.parse(chown.init.body), {
    path: '/srv/www/a.txt',
    user: 'www-data',
    group: 'www-data',
  })
  assert.equal(state.calls.some((call) => call.path.startsWith('/api/approvals')), false)
  assert.equal(state.calls.some((call) => call.path.startsWith('/api/file/')), false)
})

// --- P9-5 Explorer page/component contracts -------------------------------

test('file page is admin-only and mounts the Explorer workbench', () => {
  const page = read('src/views/file/index.vue')
  const controller = read('src/views/file/useExplorerPage.ts')
  assert.match(controller, /const isAdmin = computed\(\(\) => session\.user\?\.role === 'admin'\)/)
  assert.match(controller, /if \(!isAdmin\.value\) return/)
  assert.match(controller, /browser\.start\(initialPath\)/)
  assert.match(page, /<PageShell fill>/)
  assert.match(page, /<UiAlert v-if="!isAdmin" type="warning"/)
  assert.match(page, /文件管理是完整 root 能力，只对管理员开放；当前账号不会发起任何文件请求/)
  // The explorer surfaces render only for an admin; nothing else can reach the
  // agent with a non-admin session.
  assert.match(page, /<template v-else>/)
  for (const component of [
    'ExplorerTree',
    'ExplorerToolbar',
    'ExplorerList',
    'ExplorerNameDialog',
    'ExplorerDeleteDialog',
    'ExplorerPropertiesDialog',
    'ExplorerConflictDialog',
    'ExplorerContextMenu',
  ]) {
    assert.match(page, new RegExp(`import ${component} from './components/${component}\\.vue'`))
    assert.match(page, new RegExp(`<${component}[\\s\\n]`))
  }
  assert.doesNotMatch(page, /useFileBrowser|FileRootsNotice|FileToolbar|FileTable/)
})

test('file page restores ?path and keeps unrelated query state', () => {
  const controller = read('src/views/file/useExplorerPage.ts')
  assert.match(controller, /import \{ useRoute, useRouter \} from 'vue-router'/)
  assert.match(controller, /const initialPath = typeof route\.query\.path === 'string'/)
  assert.match(controller, /browser\.start\(initialPath\)/)
  assert.match(controller, /watch\(\s*\(\) => route\.query\.path/)
  assert.match(controller, /if \(path && path !== browser\.currentDir\.value\) void browser\.load\(path\)/)
  assert.match(controller, /watch\(browser\.currentDir, \(dir\) =>/)
  assert.match(controller, /if \(route\.query\.path === dir\) return/)
  assert.match(controller, /query: \{ \.\.\.route\.query, path: dir \}/)
  assert.match(controller, /router\.replace\(update\) : router\.push\(update\)/)
})

test('delete defaults to the trash and permanent delete requires the literal DELETE', () => {
  const dialog = read('src/views/file/components/ExplorerDeleteDialog.vue')
  assert.match(dialog, /默认移入回收站，可恢复；永久删除不可恢复/)
  assert.match(dialog, /永久删除（不进入回收站）/)
  assert.match(dialog, /typed\.value\.trim\(\) === 'DELETE'/)
  assert.match(dialog, /:disabled="!canSubmit"/)
  assert.match(dialog, /emit\('confirm', \{ permanent: permanent\.value \}\)/)
  assert.match(dialog, /entry\.sensitive/)
  const controller = read('src/views/file/useExplorerPage.ts')
  assert.match(controller, /browser\.removePaths\(deleteTargets\.value\.map\(\(entry\) => entry\.path\), value\.permanent\)/)
  assert.match(controller, /deleteTargets\.value = targets/)
})

test('copy, cut, paste, rename and delete are wired to one context menu and toolbar', () => {
  const toolbar = read('src/views/file/components/ExplorerToolbar.vue')
  for (const label of ['复制', '剪切', '粘贴', '重命名', '删除', '下载', '压缩', '解压']) {
    assert.match(toolbar, new RegExp(`>\\s*${label}[^<]*<`))
  }
  assert.match(toolbar, /emit\('copy'\)/)
  assert.match(toolbar, /emit\('cut'\)/)
  assert.match(toolbar, /emit\('paste'\)/)
  assert.match(toolbar, /emit\('rename'\)/)
  assert.match(toolbar, /emit\('delete'\)/)

  const menu = read('src/views/file/components/ExplorerContextMenu.vue')
  for (const action of [
    'open', 'edit', 'download', 'rename', 'copy', 'cut', 'paste', 'delete',
    'permanent-delete', 'properties', 'permissions', 'compress', 'extract',
  ]) {
    assert.match(menu, new RegExp(`emit\\('${action}'\\)`))
  }
  assert.match(menu, /emit\('paste'\)[\s\S]*clipboardMode === 'cut' \? '（移动）'/)

  const controller = read('src/views/file/useExplorerPage.ts')
  assert.match(controller, /function askPaste\(\)/)
  assert.match(controller, /const conflicts = browser\.pasteConflicts\(\)/)
  assert.match(controller, /await browser\.paste\(choice\)/)
  assert.match(controller, /function copySelection\(mode: 'copy' \| 'cut'\)/)
  assert.match(controller, /browser\.setClipboard\(mode\)/)
  assert.match(controller, /function onContext\(entry: FileEntry \| null, event: MouseEvent\)/)
  assert.match(controller, /if \(entry && !browser\.selection\.value\.includes\(entry\.path\)\) browser\.select\(entry\)/)

  const conflict = read('src/views/file/components/ExplorerConflictDialog.vue')
  for (const choice of ['overwrite', 'skip', 'rename', 'cancel']) {
    assert.match(conflict, new RegExp(`choose\\('${choice}'\\)`))
  }
  assert.match(conflict, /对全部冲突项生效/)
})

test('permission dialog validates octal mode and a complete owner pair', () => {
  const dialog = read('src/views/file/components/FilePermissionModal.vue')
  assert.match(dialog, /\^\[0-7\]\{1,4\}\$\//)
  assert.match(dialog, /\/\^\[A-Za-z0-9_\]\[A-Za-z0-9_\.-\]\{0,31\}\$\//)
  assert.match(dialog, /const halfOwner = computed/)
  assert.match(dialog, /属主与属组必须同时填写，或同时留空/)
  assert.match(dialog, /emit\('submit', \{ mode:/)
  assert.match(dialog, /entry\?\.perm \?\? '0644'/)
  const browser = read('src/views/file/useFileExplorer.ts')
  assert.match(browser, /function chmod\(entry: FileEntry, mode: string\)/)
  assert.match(browser, /function chown\(entry: FileEntry, user: string, group: string\)/)
  assert.match(browser, /chmodPath\(entry\.path, mode\)/)
  assert.match(browser, /chownPath\(entry\.path, user, group\)/)
  const controller = read('src/views/file/useExplorerPage.ts')
  assert.match(controller, /if \(value\.user && value\.group && !\(await browser\.chown\(entry, value\.user, value\.group\)\)\) return/)
})

test('file page mounts permission, archive, preview and trash surfaces', () => {
  const page = read('src/views/file/index.vue')
  for (const component of [
    'FilePermissionModal',
    'FileCompressModal',
    'FileExtractModal',
    'FileTrashModal',
    'FileEditorModal',
    'FileSearchResults',
  ]) {
    assert.match(page, new RegExp(`import ${component} from './components/${component}\\.vue'`))
    assert.match(page, new RegExp(`<${component}[\\s\\n]`))
  }
  const controller = read('src/views/file/useExplorerPage.ts')
  assert.match(controller, /useFileTrash\(\(\) => browser\.refresh\(\)\)/)
  assert.match(page, /:count="browser\.selectedCount\.value"/)
  assert.match(page, /@submit="submitCompress"/)
  assert.match(page, /@submit="submitExtract"/)
  assert.match(page, /@submit="submitPermission"/)
  assert.match(page, /@confirm="submitDelete"/)
  const trash = read('src/views/file/useFileTrash.ts')
  assert.match(trash, /export function useFileTrash/)
  assert.match(trash, /await restoreTrashEntry\(id\)/)
  assert.match(trash, /await purgeTrashEntry\(id\)/)
  assert.match(trash, /const res = await clearTrash\(\)/)
  assert.match(trash, /if \(onRestored\) await onRestored\(\)/)
})

test('selection drives compression and the context menu offers permission and extract', () => {
  const list = read('src/views/file/components/ExplorerList.vue')
  assert.match(list, /:checked="selectedSet\.has\(entry\.path\)"/)
  assert.match(list, /@change="emit\('toggle', entry\)"/)
  assert.match(list, /emit\('select-all'\)/)
  assert.match(list, /props\.entries\.every\(\(entry\) => selectedSet\.value\.has\(entry\.path\)\)/)

  const toolbar = read('src/views/file/components/ExplorerToolbar.vue')
  assert.match(toolbar, /@click="emit\('compress'\)"/)
  assert.match(toolbar, />压缩/)

  const menu = read('src/views/file/components/ExplorerContextMenu.vue')
  assert.match(menu, /emit\('permissions'\)/)
  assert.match(menu, /emit\('extract'\)/)
  assert.match(menu, /emit\('compress'\)/)

  const controller = read('src/views/file/useExplorerPage.ts')
  assert.match(controller, /function requestCompress\(\)/)
  assert.match(controller, /browser\.compressSelection\(value\.dest, value\.format\)/)
  assert.match(controller, /if \(!target \|\| target\.dir \|\| !\/\\\.\(zip\|tar\\\.gz\|tgz\)\$\/i\.test\(target\.name\)\)/)
  assert.match(controller, /browser\.extract\(extractTarget\.value, dest\)/)
})

test('upload accepts a batch from the picker and exposes transfer progress plus cancel', () => {
  const page = read('src/views/file/index.vue')
  assert.match(page, /<input ref="uploadInput" type="file" multiple[^>]*@change="onUploadChange"/)
  assert.match(page, /class="transfer"/)
  // Arco's progress `percent` is a 0–1 ratio, so the transfer percentage is converted.
  assert.match(page, /<UiProgress\s+:percent="[^"]*browser\.transfer\.value\.percent \/ 100[^"]*"/)
  assert.match(page, /@click="browser\.cancelUpload">取消<\/UiButton>/)
  const controller = read('src/views/file/useExplorerPage.ts')
  assert.match(controller, /function requestUpload\(\)/)
  assert.match(controller, /uploadInput\.value\?\.click\(\)/)
  assert.match(controller, /function onUploadChange\(event: Event\)/)
  assert.match(controller, /Array\.from\(input\.files \?\? \[\]\)/)
  assert.match(controller, /input\.value = ''/)
  const browser = read('src/views/file/useFileExplorer.ts')
  assert.match(browser, /async function uploadFiles\(files: File\[\], destDir = currentDir\.value\)/)
  assert.match(browser, /for \(const file of picked\)/)
  assert.match(browser, /await uploadFile\(\s*joinPath\(destDir, file\.name\),\s*file,/)
  assert.match(browser, /const transfer\.value|transfer\.value = \{ label: `上传 \$\{file\.name\}`/)
  assert.match(browser, /finally \{\s*if \(uploadController\.value === controller\) uploadController\.value = null/)
})

test('files can be dropped onto the listing or a folder row and an empty directory explains the next step', () => {
  const list = read('src/views/file/components/ExplorerList.vue')
  assert.match(list, /@dragover="onDragOver"/)
  assert.match(list, /@drop="onDrop"/)
  assert.match(list, /function onDrop\(event: DragEvent\)/)
  assert.match(list, /Array\.from\(event\.dataTransfer\?\.files \?\? \[\]\)/)
  assert.match(list, /emit\('upload-files', files\)/)
  // External files dropped on a folder row go into that folder.
  assert.match(list, /emit\('upload-files', files, entry\.path\)/)
  assert.match(list, /application\/x-saopanel-paths/)
  assert.match(list, /emit\('move-paths', entry\.path, paths\.filter\(\(path\) => path !== entry\.path\)\)/)
  assert.match(list, /这个文件夹是空的/)
  assert.match(list, /也可以把文件拖到这里上传/)

  // The tree accepts the same two drops through UiTree's delegated events.
  const tree = read('src/views/file/components/ExplorerTree.vue')
  assert.match(tree, /emit\('drop-files', dest, files\)/)
  assert.match(tree, /emit\('drop-paths', dest, paths\.filter\(\(path\) => path !== dest\)\)/)

  const page = read('src/views/file/index.vue')
  assert.match(page, /@upload-files="upload"/)
  assert.match(page, /@move-paths="onDropPaths"/)
  assert.match(page, /@drop-files="onDropFiles"/)
  const controller = read('src/views/file/useExplorerPage.ts')
  assert.match(controller, /function onDropFiles\(dest: string, files: File\[\]\)/)
  assert.match(controller, /upload\(files, dest\)/)
  assert.match(controller, /function onDropPaths\(dest: string, paths: string\[\]\)/)
  assert.match(controller, /browser\.moveInto\(paths, dest\)/)
})

test('a row menu button opens the same entry menu as right-click', () => {
  const list = read('src/views/file/components/ExplorerList.vue')
  assert.match(list, /@contextmenu\.prevent="emit\('context', entry, \$event\)"/)
  assert.match(list, /emit\('menu', entry, target\.getBoundingClientRect\(\)\)/)
  assert.match(list, /aria-haspopup="menu"/)
  assert.doesNotMatch(list, /emit\('rename'/)
  assert.doesNotMatch(list, /emit\('copy'/)
  assert.doesNotMatch(list, /emit\('cut'/)
  assert.doesNotMatch(list, /emit\('delete'/)
  assert.doesNotMatch(list, /FileActionsModal/)

  const menu = read('src/views/file/components/ExplorerContextMenu.vue')
  assert.match(menu, /role="menu"/)
  assert.match(menu, /left: `\$\{x\}px`/)
  assert.match(menu, /sheet\?: boolean/)
  assert.match(menu, /function run\(action: \(\) => void\)/)
  for (const label of ['编辑', '下载', '复制', '剪切', '粘贴', '重命名 (F2)', '属性', '权限与所有者', '压缩所选', '解压到…', '永久删除…']) {
    assert.match(menu, new RegExp(label.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')))
  }
})

test('name dialogs refuse separators and path dialogs require absolute targets', () => {
  const name = read('src/views/file/components/ExplorerNameDialog.vue')
  assert.match(name, /text\.includes\('\/'\)/)
  assert.match(name, /text === '\.\.'/)
  assert.match(name, /名称不能为空，不能包含 \//)
  assert.match(name, /emit\('submit', text\)/)
  const toolbar = read('src/views/file/components/ExplorerToolbar.vue')
  assert.match(toolbar, /function submitAddress\(\)/)
  assert.match(toolbar, /if \(text\.startsWith\('\/'\)\) emit\('navigate', text\)/)
  assert.match(toolbar, /@press-enter="submitAddress"/)
  assert.match(toolbar, /@blur="submitAddress"/)
  const compress = read('src/views/file/components/FileCompressModal.vue')
  assert.match(compress, /!target\.startsWith\('\/'\)/)
  assert.match(compress, /目标必须是绝对路径/)
  const extract = read('src/views/file/components/FileExtractModal.vue')
  assert.match(extract, /!target\.startsWith\('\/'\)/)
  assert.match(extract, /目标目录必须是绝对路径/)
})

test('preview reads through readFile and saves through writeText with binary and truncation guards', () => {
  const editor = read('src/views/file/components/FileEditorModal.vue')
  assert.match(editor, /await readFile\(props\.entry\.path\)/)
  assert.match(editor, /await writeText\(props\.entry\.path, content\.value\)/)
  assert.match(editor, /truncated\.value = res\.truncated/)
  assert.match(editor, /binary\.value = res\.binary/)
  assert.match(editor, /!truncated\.value/)
  assert.match(editor, /!binary\.value/)
  assert.match(editor, /二进制文件/)
  assert.match(editor, /writable: boolean/)
  assert.match(editor, /:readonly="truncated \|\| !writable"/)
  assert.match(editor, /v-if="writable && !binary && !truncated"/)
  assert.doesNotMatch(editor, /需审批/)
  assert.match(read('src/views/file/index.vue'), /:writable="editWritable"/)
  assert.match(editor, /const discardOpen = ref\(false\)/)
  assert.match(editor, /放弃未保存的修改/)
  assert.match(editor, /!!content \|\| !!original/)
  // The client detects binary bytes; the editor never shows them as text.
  assert.match(read('src/api/file.ts'), /function looksBinary\(bytes: Uint8Array\)/)
  assert.match(read('src/api/file.ts'), /bytes\.includes\(0\)/)
})

test('table and workbench stay usable on a phone and a large directory', () => {
  const page = read('src/views/file/index.vue')
  assert.match(page, /class="explorer"/)
  assert.match(page, /@media \(max-width: 900px\) \{\s*\/\*[\s\S]*?\*\/\s*\.explorer \{ flex-direction: column; \}/)
  assert.match(page, /class="status"/)
  const tree = read('src/views/file/components/ExplorerTree.vue')
  assert.match(tree, /@media \(max-width: 900px\)/)
  assert.match(tree, /width: 100%;\s*max-height: 38vh;/)
  const list = read('src/views/file/components/ExplorerList.vue')
  assert.match(list, /class="scroll"/)
  assert.match(list, /\.scroll \{ min-height: 0; flex: 1; overflow: auto; \}/)
  assert.match(list, /\.table \{ width: 100%; border-collapse: collapse; table-layout: fixed; \}/)
  assert.match(list, /text-overflow: ellipsis; white-space: nowrap;/)
  assert.doesNotMatch(list, /:deep\(table\)/)
  // A directory over the agent's 1000-item page grows by an explicit button.
  assert.match(list, /加载更多（已显示 \{\{ entries\.length \}\}\/\{\{ total \}\}）/)
  assert.match(read('src/views/file/useFileExplorer.ts'), /limit: 1000/)
  assert.match(read('src/views/file/useFileExplorer.ts'), /async function loadMore\(\)/)
})

test('file toolbar owns address, history and actions; the page picks the node', () => {
  const toolbar = read('src/views/file/components/ExplorerToolbar.vue')
  assert.match(toolbar, /class="crumbs"/)
  assert.match(toolbar, /v-for="crumb in breadcrumbs"/)
  assert.match(toolbar, /emit\('navigate', crumb\.path\)/)
  assert.match(toolbar, /class="address"/)
  assert.match(toolbar, /placeholder="\/绝对路径"/)
  assert.match(toolbar, /emit\('back'\)/)
  assert.match(toolbar, /emit\('forward'\)/)
  assert.match(toolbar, /emit\('up'\)/)
  assert.match(toolbar, /emit\('refresh'\)/)
  assert.match(toolbar, /type="file"|emit\('upload'\)/)
  assert.doesNotMatch(toolbar, /roots-wrap/)

  const page = read('src/views/file/index.vue')
  assert.match(page, /<UiSelect[\s\S]*:model-value="nodeState\.nodeId"[\s\S]*:options="nodeOptions"/)
  assert.match(page, /@change="onNodeChange"/)
  assert.match(page, /class="nodebar"/)
  const controller = read('src/views/file/useExplorerPage.ts')
  assert.match(controller, /const nodeOptions = computed/)
  assert.match(controller, /selectNode\(String\(value \?\? ''\)\)/)
  assert.match(controller, /watch\(\(\) => nodeState\.epoch/)

  const tree = read('src/views/file/components/ExplorerTree.vue')
  assert.match(tree, /key: '\/', title: '根目录'/)
  assert.match(tree, /回收站/)
})

test('file tree is Arco tree through UiTree, with the a11y Arco does not ship', () => {
  const tree = read('src/views/file/components/ExplorerTree.vue')
  const wrapper = read('src/components/ui/UiTree.vue')
  // A node is data now: the hand-written node component is gone, and Arco's
  // load-more fills the folder's children when it is opened.
  assert.doesNotMatch(tree, /ExplorerTreeNode/)
  assert.match(tree, /import \{ UiButton, UiTree \} from '\.\.\/\.\.\/\.\.\/components\/ui'/)
  assert.match(tree, /<UiTree[\s\S]*:load-more="loadMore"/)
  assert.match(tree, /:expanded-keys="expanded"/)
  assert.match(tree, /:selected-keys="\[currentDir\]"/)
  assert.match(tree, /@update:expanded-keys="onExpanded"/)
  assert.match(tree, /@select="onSelect"/)
  assert.match(tree, /listFiles\(dir\.key, \{ hidden: props\.hidden, limit: 500 \}\)/)
  // A folder with no subfolders becomes a leaf; a failed read stays a row that
  // says so instead of a rejected promise Arco would log.
  assert.match(tree, /dir\.isLeaf = true/)
  assert.match(tree, /dir\.failed = '无法展开'/)
  assert.match(tree, /@node-dragover="onNodeDragOver"/)
  assert.match(tree, /@node-drop="onNodeDrop"/)
  assert.match(tree, /aria-label="服务器目录"/)
  // The wrapper owns the tree contract: roles, state, one tab stop, the keys.
  assert.match(wrapper, /attr\(el, 'role', 'tree'\)/)
  assert.match(wrapper, /attr\(node, 'role', 'treeitem'\)/)
  for (const name of ['aria-level', 'aria-expanded', 'aria-selected', 'aria-busy', 'aria-setsize', 'aria-posinset']) {
    assert.match(wrapper, new RegExp(`'${name}'`))
  }
  assert.match(wrapper, /key === focusKey\.value \? '0' : '-1'/)
  for (const key of ['ArrowDown', 'ArrowUp', 'Home', 'End', 'ArrowRight', 'ArrowLeft', 'Enter']) {
    assert.match(wrapper, new RegExp(`'${key}'`))
  }
  // Lazy loading is reached from the switcher and from the keyboard through
  // Arco's own load-more, never by a second loader.
  assert.match(wrapper, /loadNode: \(key: TreeKey\)/)
  assert.match(wrapper, /c\.onLoadMore\(key\)/)
})

test('address bar crumbs are Arco breadcrumb and the pencil is an Arco button', () => {
  const toolbar = read('src/views/file/components/ExplorerToolbar.vue')
  const crumb = read('src/components/ui/UiBreadcrumb.vue')
  assert.match(toolbar, /UiBreadcrumb, UiBreadcrumbItem/)
  assert.match(toolbar, /<UiBreadcrumb label="当前路径">/)
  assert.match(toolbar, /v-for="crumb in breadcrumbs"/)
  // The crumbs are links: they take the focus, and Enter navigates.
  assert.match(toolbar, /@click\.prevent\.stop="emit\('navigate', crumb\.path\)"/)
  assert.doesNotMatch(toolbar, /class="crumb"/)
  assert.match(toolbar, /<UiButton[\s\S]*class="edit-hint"[\s\S]*type="text"/)
  // The trail names its current page and is a landmark.
  assert.match(crumb, /<nav ref="root" :aria-label="label">/)
  assert.match(crumb, /'aria-current'/)
  assert.match(crumb, /'page'/)
})

test('trash sheet restores, purges and clears with explicit confirmation', () => {
  const modal = read('src/views/file/components/FileTrashModal.vue')
  assert.match(modal, /保留 \{\{ keepDays \}\} 天/)
  assert.match(modal, /emit\('restore', record\.id\)/)
  assert.match(modal, /confirmPurge === record\.id \? '确认彻底删除' : '彻底删除'/)
  assert.match(modal, /confirmClear \? '确认清空回收站' : '清空回收站'/)
  assert.match(modal, /overflow-x: auto/)
})

test('trash sheet drops to path + actions on a phone and warns that purge is permanent', () => {
  const modal = read('src/views/file/components/FileTrashModal.vue')
  assert.match(modal, /minWidth: narrow\.value \? 0 : 1030/)
  assert.match(modal, /mobileColumns/)
  assert.doesNotMatch(modal, /:deep\(table\)/)
  assert.match(modal, /彻底删除不可恢复/)
  assert.match(modal, /都会永久移除数据/)
  assert.match(modal, /slotName: 'path'/)
})

// --- C1 safety regressions -------------------------------------------------

test('search start and clear drop the old directory selection and hide the bulk bar', async () => {
  const pending = []
  const { browser, calls } = await loadExplorer({
    searchFiles: (root, query) =>
      new Promise((resolve) => {
        pending.push({ root, query, resolve })
      }),
  })
  browser.currentDir.value = '/d'
  browser.entries.value = [entry('a.txt', '/d/a.txt'), entry('b.txt', '/d/b.txt')]
  browser.selection.value = ['/d/a.txt', '/d/b.txt']
  browser.searchQuery.value = 'a'
  const searching = browser.search()
  assert.deepEqual(browser.selection.value, [])
  assert.equal(browser.searchLoading.value, true)

  // Clearing while the request is still in flight invalidates it; the old
  // answer must not reopen a result surface after the operator cleared it.
  browser.selection.value = ['/d/a.txt']
  browser.clearSearch()
  assert.deepEqual(browser.selection.value, [])
  assert.equal(browser.searchLoading.value, false)
  pending[0].resolve({ root: '/d', hits: [entry('a.txt', '/d/a.txt')], truncated: false })
  await searching
  assert.equal(browser.searchResult.value, null)

  // A fresh search starts from no selection again and keeps only its own answer.
  browser.selection.value = ['/d/b.txt']
  browser.searchQuery.value = 'a'
  const second = browser.search()
  assert.deepEqual(browser.selection.value, [])
  await flush()
  pending[1].resolve({ root: '/d', hits: [], truncated: false })
  await second
  assert.ok(browser.searchResult.value)
  assert.equal(calls.filter((call) => call.name === 'searchFiles').length, 2)

  const toolbar = read('src/views/file/components/ExplorerToolbar.vue')
  assert.match(toolbar, /v-if="selectedCount > 1 && !searchActive"/)
  const page = read('src/views/file/index.vue')
  assert.match(
    page,
    /:search-active="browser\.searchResult\.value !== null \|\| browser\.searchLoading\.value"/,
  )
})

test('the listing header checkbox toggles select-all off and marks a partial selection', () => {
  const list = read('src/views/file/components/ExplorerList.vue')
  assert.match(list, /const someSelected = computed/)
  assert.match(list, /function toggleAll\(\)/)
  assert.match(list, /if \(allSelected\.value\) emit\('clear-selection'\)/)
  assert.match(list, /else emit\('select-all'\)/)
  assert.match(list, /:indeterminate="someSelected && !allSelected"/)
  assert.match(list, /:aria-label="allSelected \? '取消全选' : '全选'"/)
  assert.match(list, /@change="toggleAll"/)
  const page = read('src/views/file/index.vue')
  assert.match(page, /@clear-selection="browser\.clearSelection"/)
})

test('the explorer global shortcuts stay inert behind any dialog or menu', () => {
  const controller = read('src/views/file/useExplorerPage.ts')
  assert.match(controller, /function dialogOpen\(\): boolean/)
  assert.match(controller, /function overlayOpen\(\): boolean/)
  assert.match(controller, /if \(overlayOpen\(\)\) \{/)
  assert.match(controller, /editorOpen\.value \|\|/)
  assert.match(controller, /trashOpen\.value/)
  assert.match(
    controller,
    /\[data-ui-modal\], \[aria-modal="true"\], \[role="dialog"\], \[role="menu"\], \[role="listbox"\]/,
  )
  assert.match(controller, /event\.key === 'Escape' && contextOpen\.value && !dialogOpen\(\)/)
  assert.match(controller, /function onKey\(event: KeyboardEvent\)[\s\S]*?if \(overlayOpen\(\)\)/)
})

test('the file editor validates absolute paths and ignores stale loads and saves', () => {
  const editor = read('src/views/file/components/FileEditorModal.vue')
  assert.match(editor, /let loadToken = 0/)
  assert.match(editor, /const validPath = computed/)
  assert.match(editor, /path\.startsWith\('\/'\) && !path\.includes\('\\u0000'\)/)
  assert.match(editor, /const token = \+\+loadToken/)
  assert.match(editor, /if \(token !== loadToken\) return/)
  assert.match(editor, /watch\(\s*\(\) => props\.entry\?\.path,/)
  assert.match(editor, /await readFile\(props\.entry\.path\)/)
  assert.match(editor, /const path = props\.entry\.path/)
  assert.match(editor, /if \(token !== loadToken \|\| props\.entry\?\.path !== path\) return/)
  assert.match(editor, /if \(!validPath\.value\) \{\s*error\.value = '文件路径无效/)
  assert.match(editor, /:busy="saving"/)
})

test('file mutation dialogs block accidental close while busy', () => {
  const deleteDialog = read('src/views/file/components/ExplorerDeleteDialog.vue')
  assert.match(deleteDialog, /:busy="busy"/)
  assert.match(deleteDialog, /if \(!canSubmit\.value \|\| props\.busy\) return/)
  for (const file of [
    'ExplorerNameDialog.vue',
    'ExplorerConflictDialog.vue',
    'FileCompressModal.vue',
    'FileExtractModal.vue',
    'FilePermissionModal.vue',
    'FileTrashModal.vue',
  ]) {
    assert.match(read(`src/views/file/components/${file}`), /:busy="busy"/)
  }
})


test('an empty directory with only hidden entries explains itself and offers to show them', () => {
  const api = read('src/api/file.ts')
  assert.match(api, /hidden_count\?: number/)
  assert.match(api, /hiddenCount: data\.hidden_count \?\? 0/)
  const browser = read('src/views/file/useFileExplorer.ts')
  assert.match(browser, /const hiddenCount = ref\(0\)/)
  assert.match(browser, /hiddenCount\.value = res\.hiddenCount/)
  assert.match(browser, /另有 \$\{hiddenCount\.value\} 个隐藏项/)
  const list = read('src/views/file/components/ExplorerList.vue')
  assert.match(list, /hiddenCount: number/)
  assert.match(list, /没有可见文件/)
  assert.match(list, /终端 ls 也默认不显示它们/)
  assert.match(list, /显示 \{\{ hiddenCount \}\} 个隐藏项/)
  assert.match(list, /emit\('toggle-hidden'\)/)
  const page = read('src/views/file/index.vue')
  assert.match(page, /:hidden-count="browser\.hiddenCount\.value"/)
  assert.match(page, /@toggle-hidden="browser\.toggleHidden"/)
  const toolbar = read('src/views/file/components/ExplorerToolbar.vue')
  assert.match(toolbar, /\.hidden-toggle-mobile \{ display: inline-flex; order: -1; \}/)
})
