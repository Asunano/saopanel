import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { terminalWSPath } from '../src/views/terminal/paths.ts'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('agent ws_path is mounted under /api and legacy panel paths stay untouched', () => {
  // The agent contract publishes /v1/terminal; the panel mounts it under /api.
  assert.equal(terminalWSPath('/v1/terminal'), '/api/v1/terminal')
  // A ws_path that already carries the ticket must not double the query.
  assert.equal(terminalWSPath('/v1/terminal?ticket=tk'), '/api/v1/terminal')
  assert.equal(terminalWSPath(''), '/api/v1/terminal')
  assert.equal(terminalWSPath(undefined), '/api/v1/terminal')
  // The legacy container terminal already returns a panel path.
  assert.equal(terminalWSPath('/api/terminal/ws'), '/api/terminal/ws')
})

test('ticket request uses the BFF v1 route and the socket is same-origin', () => {
  const api = read('src/api.ts')
  assert.match(api, /\/api\/v1\/terminal\/tickets/)
  assert.doesNotMatch(api, /\/api\/terminal\/sessions/)
  assert.match(api, /TERMINAL_WS_PATH = '\/api\/v1\/terminal'/)
  // The agent answers an envelope; the client tolerates it and the BFF's flat ticket.
  assert.match(api, /envelope\.data \?\?/)
  assert.match(api, /ws_path: TERMINAL_WS_PATH/)

  const session = read('src/views/terminal/session.ts')
  assert.match(session, /terminalWSPath\(ticket\.ws_path\)/)
  assert.match(session, /new WebSocket/)
  assert.match(session, /scheme\}\/\/\$\{window\.location\.host\}\$\{path\}\?ticket=\$\{encodeURIComponent\(ticket\)\}/)
  assert.match(session, /window\.location\.protocol === 'https:' \? 'wss:' : 'ws:'/)
})

test('container terminal shares the v1 ticket route', () => {
  // Container exec and the host shell both spend a ticket on the terminal
  // module; the docker module still gates the container allowlist.
  const docker = read('src/api/docker.ts')
  assert.match(docker, /'\/api\/v1\/terminal\/tickets'/)
  assert.match(docker, /JSON\.stringify\(\{ target: id, shell \}\)/)
  assert.doesNotMatch(docker, /\/api\/docker\/containers\/.*\/terminal/)
  const modal = read('src/views/docker/components/ContainerTerminalModal.vue')
  assert.match(modal, /containerTerminalTicket/)
})
