// The Docker live-log gap: heartbeat-aware resume uses a daemon timestamp
// cursor, the view reconnects with bounded backoff unless the operator paused,
// and the pause/resume path replays instead of restarting. The pure cursor
// rules run here; the hook is checked at the source level because it needs Vue
// and a browser fetch to execute.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

async function loadLogStream() {
  const source = read('src/views/docker/logStream.ts')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  const url = `data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`
  return import(url)
}

test('log timestamp splitting keeps the daemon cursor and strips only the prefix', async () => {
  const { splitLogTimestamp } = await loadLogStream()
  const line = splitLogTimestamp('2026-12-09T17:00:00.123456789Z hello world')
  assert.equal(line.ts, '2026-12-09T17:00:00.123456789Z')
  assert.equal(line.text, 'hello world')
  // A timestamp-shaped timestamp without a space is container text, not a
  // prefix, and must render unchanged.
  const plain = splitLogTimestamp('2026-12-09T17:00:00Z')
  assert.equal(plain.ts, '')
  assert.equal(plain.text, '2026-12-09T17:00:00Z')
  const offset = splitLogTimestamp('2026-12-09T17:00:00.5+08:00 tail')
  assert.equal(offset.ts, '2026-12-09T17:00:00.5+08:00')
  assert.equal(offset.text, 'tail')
})

test('only the inclusive since boundary line is deduplicated', async () => {
  const { isRepeatedBoundary } = await loadLogStream()
  const last = { ts: '2026-12-09T17:00:00.123456789Z', text: 'first' }
  assert.equal(
    isRepeatedBoundary(last, { ts: '2026-12-09T17:00:00.123456789Z', text: 'first' }),
    true,
  )
  // A distinct line at the same nanosecond is real output and must survive.
  assert.equal(
    isRepeatedBoundary(last, { ts: '2026-12-09T17:00:00.123456789Z', text: 'second' }),
    false,
  )
  // The same text at a later timestamp is a genuine repeat.
  assert.equal(
    isRepeatedBoundary(last, { ts: '2026-12-09T17:00:00.223456789Z', text: 'first' }),
    false,
  )
  // Without a cursor nothing is dropped: the old backend gap fallback.
  assert.equal(isRepeatedBoundary(undefined, { text: 'first' }), false)
  assert.equal(isRepeatedBoundary(last, { text: 'first' }), false)
})

test('reconnect backoff is bounded and never negative', async () => {
  const { reconnectDelay, MAX_RECONNECTS, RECONNECT_DELAYS_MS } = await loadLogStream()
  assert.deepEqual([...RECONNECT_DELAYS_MS], [1000, 2000, 4000, 8000, 15000])
  assert.equal(MAX_RECONNECTS, 5)
  assert.equal(reconnectDelay(0), 1000)
  assert.equal(reconnectDelay(2), 4000)
  assert.equal(reconnectDelay(4), 15000)
  assert.equal(reconnectDelay(99), 15000)
  assert.equal(reconnectDelay(-3), 1000)
})

test('the follow hook resumes with since and reconnects with the same cursor', () => {
  const hook = read('src/views/docker/useContainerLogs.ts')
  // The cursor needs timestamps even when the operator hides the prefix.
  assert.match(hook, /timestamps: true,/)
  assert.match(hook, /since: since \|\| undefined/)
  assert.match(hook, /since = cursor\.value/)
  assert.match(hook, /tail = 0/)
  assert.match(hook, /isRepeatedBoundary/)
  assert.match(hook, /state\.value = 'reconnecting'/)
  assert.match(hook, /async function resume\(\)/)
  assert.match(hook, /function pause\(\)/)
  // Pause and stop both cancel a scheduled retry, so a user action wins over
  // the backoff timer.
  assert.match(hook, /cancelRetry\(\)/)
  // The transport is fetch: it can tell a missing route (404/405) apart from a
  // container 404 and fall back to the snapshot, which EventSource cannot.
  assert.doesNotMatch(hook, /new EventSource/)
  const api = read('src/api/docker.ts')
  assert.match(api, /if \(options\.since\) query\.set\('since', options\.since\)/)
})

test('the modal pauses and resumes the same session instead of restarting it', () => {
  const modal = read('src/views/docker/components/ContainerLogsModal.vue')
  assert.match(modal, /if \(state\.value === 'paused'\) \{\s*void log\.resume\(\)/)
  assert.match(modal, /state\.value === 'reconnecting'/)
  // Turning follow back on resumes from the buffer's cursor; an empty view
  // starts with the chosen tail and accepts the documented gap.
  assert.match(modal, /startFollow\(lines\.value\.length > 0, lines\.value\.length \? cursor\.value : undefined\)/)
})

// The display cap keeps `lines.length` constant while the buffer turns over, so
// the modal must hang its auto-scroll off a monotonic counter. The hook runs
// here against stubs of vue and the API module with a fake SSE response.
const VUE_STUB = `export function ref(value) { return { value } }
export function computed(read) { return { get value() { return read() } } }
export function onBeforeUnmount() {}
`

const LOG_API_STUB = `export function containerLogsStreamUrl(id, options) {
  return '/stream?tail=' + options.tail + '&since=' + (options.since || '')
}
export function describeDockerError(error) { return String((error && error.message) || error) }
export function getContainerLogs() { throw new Error('snapshot not used') }
`

async function loadLogHook() {
  const compile = (code) =>
    ts.transpileModule(code, {
      compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
    }).outputText
  const stream = compile(read('src/views/docker/logStream.ts'))
  let source = read('src/views/docker/useContainerLogs.ts')
  source = source.replace(/^import[\s\S]*?from\s*'vue'\s*$/m, '')
  source = source.replace(/^import[\s\S]*?from\s*'\.\.\/\.\.\/api\/docker'\s*$/m, '')
  source = source.replace(/^import[\s\S]*?from\s*'\.\/logStream'\s*$/m, '')
  const hook = compile(source)
  assert.doesNotMatch(hook, /^\s*import\s/m)
  const code = VUE_STUB + LOG_API_STUB + stream + hook
  return import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
}

// One SSE frame per line; every line carries the daemon cursor the view needs.
function logFrame(index) {
  const seconds = String(Math.floor(index / 1000) % 60).padStart(2, '0')
  const millis = String(index % 1000).padStart(3, '0')
  const ts = `2026-12-13T10:00:${seconds}.${millis}000000Z`
  return `event: log\ndata: ${JSON.stringify({ stream: 'stdout', line: `${ts} line-${index}`, ts })}\n\n`
}

function logResponse(from, to) {
  const encoder = new TextEncoder()
  const body = new ReadableStream({
    start(controller) {
      for (let index = from; index < to; index += 1) controller.enqueue(encoder.encode(logFrame(index)))
      // A clean container exit ends the follow session without a retry.
      controller.enqueue(encoder.encode('event: end\ndata: {"reason":"container_exit"}\n\n'))
      controller.close()
    },
  })
  return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
}

test('the follow view keeps counting lines after the display cap', async () => {
  const { useContainerLogs } = await loadLogHook()
  const log = useContainerLogs()
  const originalFetch = globalThis.fetch
  try {
    globalThis.fetch = async () => logResponse(0, 2600)
    await log.start('c1', { tail: 200, timestamps: false })
    assert.equal(log.lines.value.length, 2000, 'the display cap holds 2000 lines')
    assert.equal(log.received.value, 2600, 'every rendered line is counted, dropped ones included')
    assert.equal(log.dropped.value, 600)

    // New lines keep arriving while the length stays pinned at the cap: a
    // length watcher cannot fire again, a counter watcher can.
    globalThis.fetch = async () => logResponse(2600, 2610)
    await log.resume()
    assert.equal(log.lines.value.length, 2000, 'the length stays at the cap')
    assert.equal(log.received.value, 2610, 'the counter follows the new lines')
    assert.equal(log.dropped.value, 610)
    assert.match(log.lines.value[log.lines.value.length - 1].text, /line-2609$/)
  } finally {
    globalThis.fetch = originalFetch
  }
  const modal = read('src/views/docker/components/ContainerLogsModal.vue')
  assert.match(modal, /watch\(received, scrollIfFollowing\)/)
  assert.doesNotMatch(modal, /watch\(\(\) => lines\.value\.length, scrollIfFollowing\)/)
})
