// Source-level contracts for AI A4/A5. Backend behavior is covered by Go
// tests; these keep the five surfaces wired to the right endpoints and make
// sure the old chat-only page cannot silently return.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('AI page is URL-backed with five category tabs', () => {
  const page = read('src/views/ai/index.vue')
  for (const key of ['chat', 'board', 'skills', 'stats', 'automation']) {
    assert.match(page, new RegExp(`key: '${key}'`))
  }
  assert.match(page, /route\.query\.tab/)
  assert.match(page, /<UiPageTabs/)
  assert.match(page, /<AiChatTab/)
  assert.match(page, /<AiBoardTab/)
  assert.match(page, /<AiSkillsTab/)
  assert.match(page, /<AiStatsTab/)
  assert.match(page, /<AiAutomationTab/)
  assert.doesNotMatch(page, /<a-/)
})

test('AI empty state uses a two-column prompt grid', () => {
  const empty = read('src/views/ai/components/ChatEmpty.vue')

  assert.match(empty, /class="prompts" role="group"/)
  assert.match(empty, /grid-template-columns: repeat\(2, minmax\(0, 1fr\)\)/)
  assert.match(empty, /@media \(max-width: 520px\)/)
})

test('A4/A5 API covers memory, skills, stats and automation', () => {
  const api = read('src/api/aiAdmin.ts')
  assert.match(api, /\/api\/ai\/docs\?\$\{params\.toString\(\)\}/)
  assert.match(api, /createAiDoc/)
  assert.match(api, /patchAiDoc/)
  assert.match(api, /\/api\/ai\/skills'/)
  assert.match(api, /\/api\/ai\/stats\?range=\$\{range\}/)
  assert.match(api, /\/api\/ai\/automation'/)
  assert.match(api, /\/api\/ai\/automation\/run'/)
  assert.match(api, /estimated_cost_usd/)
  assert.match(api, /approval_reject_rate/)
  assert.match(api, /unpriced_turns/)
  assert.match(api, /channel_ids/)
})

test('board groups active, blocked and done and exposes steps and blockers', () => {
  const board = read('src/views/ai/components/AiBoardTab.vue')
  for (const status of ['active', 'blocked', 'done']) {
    assert.match(board, new RegExp(`key: '${status}'`))
  }
  assert.match(board, /doc\.steps/)
  assert.match(board, /doc\.blockers/)
  assert.match(board, /createAiDoc/)
  assert.match(board, /正在推进|进行中/)
  assert.match(board, /标记完成/)
  const boardCss = read('src/views/ai/components/AiBoardTab.css')
  assert.match(boardCss, /grid-template-columns: repeat\(3, minmax\(0, 1fr\)\)/)
})

test('skill page is a switchboard, not a hidden config file', () => {
  const page = read('src/views/ai/components/AiSkillsTab.vue')
  assert.match(page, /listSkills/)
  assert.match(page, /saveSkills/)
  assert.match(page, /<UiSwitch/)
  assert.match(page, /检查清单与输出格式/)
  assert.match(page, /skill\.tools/)
  assert.match(page, /默认只开故障诊断与安全体检/)
  // The checklist is a disclosure: Arco's collapse replaced the native details
  // element, and UiCollapseItem answers Enter/Space on its header.
  assert.match(page, /<UiCollapse class="skill-detail" :bordered="false">/)
  assert.match(page, /<UiCollapseItem value="detail" header="检查清单与输出格式">/)
  assert.doesNotMatch(page, /<details|<summary/)
})

test('stats page has an inline SVG chart and a range selector', () => {
  const page = read('src/views/ai/components/AiStatsTab.vue')
  for (const range of ['24h', '7d', '30d']) {
    assert.match(page, new RegExp(`key: '${range}'`))
  }
  assert.match(page, /<svg/)
  assert.match(page, /<rect/)
  assert.match(page, /工具调用 Top 8/)
  assert.match(page, /模块工具覆盖率/)
  assert.match(page, /估计费用|预估费用/)
  assert.doesNotMatch(page, /chart\.js|echarts/i)
})

test('automation page can run now and renders the stored report', () => {
  const page = read('src/views/ai/components/AiAutomationTab.vue')
  assert.match(page, /runAutomation/)
  assert.match(page, /getAutomation/)
  assert.match(page, /saveAutomation/)
  assert.match(page, /只报告，不自动修复/)
  assert.match(page, /result\.report\.findings/)
  assert.match(page, /delivery\.failed/)
  assert.match(page, /立即巡检/)
})
