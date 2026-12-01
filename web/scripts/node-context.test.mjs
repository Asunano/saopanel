// Node context: one selector shared by the shell, Dashboard, Monitor and AI.
// These are structural checks; the runtime behaviour is exercised by the Go
// handler tests and by the browser review after the final build.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')
const readRepo = (path) => readFileSync(join(root, '..', path), 'utf8')

test('node context persists to localStorage and mirrors ?node', () => {
  const store = read('src/composables/useNodeContext.ts')
  assert.match(store, /STORAGE_KEY = 'saopanel\.node_id'/)
  assert.match(store, /localStorage\.setItem\(STORAGE_KEY/)
  assert.match(store, /route\.query\.node/)
  assert.match(store, /query\.node = next/)
  assert.match(store, /delete query\.node/)
  assert.match(store, /epoch \+= 1/)
})

test('an unknown or offline node is reported, not silently replaced', () => {
  const store = read('src/composables/useNodeContext.ts')
  assert.match(store, /节点 \$\{nodeState\.nodeId\} 尚未接入当前面板/)
  assert.match(store, /当前离线，工具调用会失败/)
  assert.match(store, /toast\.error\(`节点 \$\{next\} 不存在或尚未接入/)
  // No fallback assignment on validation failure.
  const validate = store.slice(store.indexOf('function validateSelection'))
  assert.doesNotMatch(validate.slice(0, 1200), /nodeState\.nodeId = /)
})

test('the shell owns one node chip and loads the roster once', () => {
  const shell = read('src/components/AppShell.vue')
  assert.match(shell, /import NodeChip from '\.\/NodeChip\.vue'/)
  assert.match(shell, /useNodeContext\(\)/)
  assert.match(shell, /<NodeChip \/>/)
})

test('the node chip has a listbox, a mobile dialog and status labels', () => {
  const chip = read('src/components/NodeChip.vue')
  assert.match(chip, /role="listbox"/)
  assert.match(chip, /role="option"/)
  assert.match(chip, /:aria-selected="node\.id === nodeState\.nodeId"/)
  assert.match(chip, /自动（最近活跃）/)
  assert.match(chip, /<UiModal/)
  assert.match(chip, /max-width: 720px/)
  assert.match(chip, /<StatusTag/)
  assert.match(chip, /:tone="status === 'online' \? 'success' : 'neutral'"/)
  assert.match(chip, /:text="status === 'online' \? '在线' : '离线'"/)
})

test('dashboard node table selects, highlights and keeps fan-out disabled', () => {
  const nodes = read('src/views/dashboard/DashboardNodes.vue')
  assert.match(nodes, /selectedId\?: string/)
  assert.match(nodes, /@row-click="onRowClick"/)
  assert.match(nodes, /:row-class="rowClass"/)
  assert.match(nodes, /node-row-active/)
  assert.match(nodes, /批量操作/)
  assert.match(nodes, /disabled\s+title="v1\.x 开放：v1 不提供跨节点批量扇出"/)

  const view = read('src/views/dashboard/DashboardView.vue')
  assert.match(view, /watch\(\(\) => nodeState\.epoch/)
  assert.match(view, /:selected-id="nodeState\.nodeId"/)
  assert.match(view, /@select="selectNode"/)
})

test('monitor history reuses the shared node context', () => {
  const tab = read('src/views/monitor/components/MonitorHistoryTab.vue')
  assert.match(tab, /from '\.\.\/\.\.\/\.\.\/composables\/useNodeContext'/)
  assert.match(tab, /selectNode/)
  assert.match(tab, /nodeState\.error/)
  assert.match(tab, /自动（最近活跃）/)
  assert.doesNotMatch(tab, /getMonitorOverview/)
  assert.match(tab, /watch\(node, loadHistory\)/)
})

test('AI chat sends node_id and pins retries to the same node', () => {
  const api = read('src/api/ai.ts')
  assert.match(api, /node_id: nodeId/)
  assert.match(api, /startChat\([\s\S]*?nodeId = ''/)

  const stream = read('src/composables/useChatStream.ts')
  assert.match(stream, /import \{ activeNodeId \} from '\.\/useNodeContext'/)
  assert.match(stream, /lastNodeId = activeNodeId\(\)/)
  assert.match(stream, /lastNodeId\)\)/)
  assert.match(stream, /case 'node_not_found'/)
  assert.match(stream, /case 'node_offline'/)
})

test('AI chat shows the target node and the approval modal names it', () => {
  const chat = read('src/views/ai/components/AiChatTab.vue')
  assert.match(chat, /执行节点/)
  assert.match(chat, /工具执行目标已切换为/)
  assert.match(chat, /当前审批仍会在发起时选择的节点执行/)
  assert.match(chat, /:node="chat\.pending\.value\?\.node \?\? ''"/)

  const modal = read('src/components/ai/ApprovalModal.vue')
  assert.match(modal, /node\?: string/)
  assert.match(modal, /执行节点/)
})

test('backend validates the node before the stream and keeps it on resume', () => {
  const chat = readRepo('internal/modules/ai/chat.go')
  assert.match(chat, /NodeID string `json:"node_id,omitempty"`/)
  assert.match(chat, /http\.StatusNotFound, protocol\.CodeNodeNotFound/)
  assert.match(chat, /http\.StatusConflict, protocol\.CodeNodeOffline/)
  assert.match(chat, /nodehub\.WithNodeID\(r\.Context\(\), id\)/)

  const exec = readRepo('internal/ai/loop/exec.go')
  assert.match(exec, /Node: nodeOf\(ctx\)/)
  assert.match(exec, /func nodeOf\(ctx context\.Context\) string/)

  const turn = readRepo('internal/ai/loop/turn.go')
  assert.match(turn, /ctx = bindPendingNode\(ctx, p\)/)
})

test('AI chat JSON contract does not regress the existing fields', () => {
  const api = read('src/api/ai.ts')
  assert.match(api, /message,/)
  assert.match(api, /session_id: sessionId/)
  assert.match(api, /messages: history/)
})
