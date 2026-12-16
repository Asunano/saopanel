// Toasts are one per kind, not one per call. Arco's MessageManger.add() turns
// a call that reuses a live id into an update of the message already on
// screen, and src/components/ui/toast.ts is the only place that decides the
// ids — so the rule lives in one file and is pinned here. The real module
// runs: its imports are replaced by a Message stub that mirrors Arco's add()
// (a known id updates, a new id is added) and records what it was handed.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

const KINDS = ['success', 'error', 'warning', 'info']

let loads = 0

function fakeMessage() {
  const live = new Map()
  const calls = []
  let cleared = 0
  const Message = {
    _context: null,
    clear: () => {
      cleared += 1
    },
  }
  for (const kind of KINDS) {
    Message[kind] = (config) => {
      calls.push({ kind, config })
      if (live.has(config.id)) Object.assign(live.get(config.id), config)
      else live.set(config.id, { ...config })
      return { close: () => live.delete(config.id) }
    }
  }
  return { Message, calls, live, cleared: () => cleared }
}

async function loadToast(t) {
  const fake = fakeMessage()
  globalThis.__toastMessage = fake.Message
  globalThis.__toastLocalize = (code, message) => message
  t.after(() => {
    delete globalThis.__toastMessage
    delete globalThis.__toastLocalize
  })

  // Every import is replaced by a stub, so a new one has to be stubbed here.
  const source = read('src/components/ui/toast.ts')
    .replace(/^import type \{ App \} from 'vue'\n/m, '')
    .replace(/^import Message from '@arco-design\/web-vue\/es\/message'\n/m, '')
    .replace(/^import '@arco-design\/web-vue\/es\/message\/style\/css\.js'\n/m, '')
    .replace(/^import \{ localizeApiMessage \} from '\.\.\/\.\.\/errors'\n/m, '')
  assert.doesNotMatch(source, /^import\s/m)
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m)
  // The stub reads the fake from the global when the module is evaluated, so
  // every load needs its own URL: an identical data: URL would come back from
  // the module cache still bound to the previous test's fake.
  loads += 1
  const stub = `// load ${loads}
const Message = globalThis.__toastMessage
const localizeApiMessage = (...args) => globalThis.__toastLocalize(...args)
`
  const url = `data:text/javascript;base64,${Buffer.from(stub + outputText).toString('base64')}`
  return { ...fake, ...(await import(url)) }
}

test('the id rule rests on Arco: a known id updates, and a duration restarts the timer', () => {
  // The premise of every id below, read from the installed Arco rather than
  // assumed: add() routes an id that is already on screen to update(), and
  // update() restarts the auto-close timer only when the config has a duration.
  const arco = read('node_modules/@arco-design/web-vue/es/message/index.js')
  assert.match(arco, /messageIds\.has\(id\)\) \{\s*return this\.update\(id, config2\)/)
  assert.match(arco, /const resetOnUpdate = !isUndefined\(config2\.duration\)/)
})

test('every toast kind carries one fixed id, so a repeat updates in place', async (t) => {
  const { toast, calls, live } = await loadToast(t)

  toast.error('第一次失败')
  toast.error('第二次失败')
  toast.error('第三次失败')
  toast.success('已保存')
  toast.warning('磁盘空间不足')
  toast.info('正在同步')

  const idOf = (kind) => calls.find((call) => call.kind === kind)?.config.id
  for (const kind of KINDS) assert.equal(idOf(kind), `saopanel-toast-${kind}`)
  assert.equal(new Set(KINDS.map(idOf)).size, KINDS.length, 'each kind needs its own id')

  // Six calls, four toasts: the three errors are one toast holding the newest
  // text, and the success still stands beside it.
  assert.equal(calls.length, 6)
  assert.equal(live.size, KINDS.length)
  assert.equal(live.get(idOf('error')).content, '第三次失败')
  assert.equal(live.get(idOf('success')).content, '已保存')

  // The duration is what makes the replacement restart the auto-close timer,
  // so the newest text is never shown for the older toast's remaining time.
  for (const { config } of calls) {
    assert.equal(typeof config.duration, 'number')
    assert.ok(config.duration > 0)
  }
})

test('reportError reuses the error id and nothing ever clears the screen', async (t) => {
  const { toast, reportError, bindToast, Message, calls, live, cleared } = await loadToast(t)

  toast.success('已保存')
  assert.equal(reportError(new Error('磁盘已满'), '保存'), '保存：磁盘已满')
  assert.equal(reportError({ code: 'E_DENIED', message: 'denied' }), 'E_DENIED: denied')

  const errors = calls.filter((call) => call.kind === 'error')
  assert.equal(errors.length, 2)
  const errorId = errors[0].config.id
  assert.equal(errorId, 'saopanel-toast-error')
  for (const { config } of errors) {
    assert.equal(config.id, errorId, "reportError must share toast.error's id")
    assert.equal(typeof config.duration, 'number')
  }
  assert.equal(live.size, 2, 'the success survives both failures')
  assert.equal(live.get(errorId).content, 'E_DENIED: denied')
  // Message.clear() would take the success that just appeared down with them.
  assert.equal(cleared(), 0)

  const app = { _context: { id: 'app-context' } }
  bindToast(app)
  assert.equal(Message._context, app._context)
})
