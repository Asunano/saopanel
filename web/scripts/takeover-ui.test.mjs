// Regression guard for the host-runtime and Nginx takeover surface. These are
// source-level checks because the real endpoints are only exercised after a
// backend/agent build is deployed.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('takeover page mounts host takeover UI behind an admin role check', () => {
  const page = read('src/views/takeover/index.vue')
  assert.match(page, /import HostTakeover from '..\/system\/components\/HostTakeover.vue'/)
  assert.match(page, /const isAdmin = computed\(\(\) => session\.user\?\.role === 'admin'\)/)
  assert.match(page, /<HostTakeover :admin="isAdmin" \/>/)
  assert.match(page, /<PageHeader[\s\S]*title="接管"/)
})

test('ModuleView resolves the takeover builtin component', () => {
  const view = read('src/views/ModuleView.vue')
  assert.match(view, /const TakeoverView = defineAsyncComponent\(\(\) => import\('.\/takeover\/index\.vue'\)\)/)
  assert.match(view, /<TakeoverView v-else-if="current\?\.component === 'takeover'" \/>/)
})

test('system page no longer mounts host takeover UI', () => {
  const page = read('src/views/system/index.vue')
  assert.doesNotMatch(page, /HostTakeover/)
})

test('takeover API uses the agreed runtime and nginx endpoints', () => {
  const api = read('src/api/takeover.ts')
  assert.match(api, /\/api\/takeover\/runtimes/)
  assert.match(api, /\/api\/takeover\/nginx\?dry_run=1/)
  assert.match(api, /\/api\/takeover\/nginx'/)
  assert.match(api, /method: 'POST'/)
  assert.match(api, /plan_token: planToken, confirm/)
  assert.match(api, /RuntimeDetectResult/)
  assert.match(api, /NginxAdoptResult/)
})

test('runtime cards expose availability, systemd, config paths and management state', () => {
  const view = read('src/views/system/components/HostTakeover.vue')
  for (const name of ['nginx', 'php-fpm', 'mariadb', 'postgresql', 'redis']) {
    assert.match(view, new RegExp(`['"]?${name}['"]?`))
  }
  assert.match(view, /systemd_code/)
  assert.match(view, /managed_by_panel/)
  assert.match(view, /config_paths/)
  assert.match(view, /重新探测/)
  assert.match(view, /面板已管理，无需接管/)
  assert.match(view, /仅管理员可查看和操作/)
})

test('takeover summary is one rail card with section separators', () => {
  const rail = read('src/views/takeover/components/TakeoverRail.vue')

  assert.equal((rail.match(/<UiCard/g) ?? []).length, 1)
  assert.match(rail, /title="接管摘要"/)
  assert.match(rail, /rail-section/)
  assert.match(rail, /计划摘要/)
  assert.match(rail, /回滚入口/)
})

test('nginx dialog requires a plan token and hostname confirmation before apply', () => {
  const dialog = read('src/views/system/components/NginxTakeoverDialog.vue')
  assert.match(dialog, /previewNginxTakeover/)
  assert.match(dialog, /applyNginxTakeover/)
  assert.match(dialog, /plan_token/)
  assert.match(dialog, /confirmMatches/)
  assert.match(dialog, /class="scroll-pre mono"/)
  assert.match(dialog, /result\.diff/)
  assert.match(dialog, /result\.steps/)
  assert.match(dialog, /result\.warnings/)
  assert.match(dialog, /test_output/)
  assert.match(dialog, /reload_output/)
  assert.match(dialog, /applied/)
  assert.match(dialog, /reloaded/)
  assert.match(dialog, /rolled_back/)
})

// Regression: the apply response keeps changed=true but consumes the plan
// token, so a warning keyed on "changed && no token" alone survives a
// successful apply. The warning must also require that nothing was applied
// or rolled back.
test('nginx dialog shows the missing-plan-token warning only before apply resolves', () => {
  const dialog = read('src/views/system/components/NginxTakeoverDialog.vue')
  const tag = dialog.match(/<UiAlert[^>]*>(?=\s*预演结果缺少 plan token)/)
  assert.ok(tag, 'the missing-plan-token warning must keep its own v-if')
  const condition = tag[0].match(/v-if="([^"]*)"/)
  assert.ok(condition, 'the missing-plan-token warning must carry a v-if')
  assert.equal(
    condition[1].replace(/\s+/g, ' '),
    'result.changed && !result.plan_token && !result.applied && !result.rolled_back',
  )
})

test('stable takeover codes have Chinese operator-facing hints', () => {
  const api = read('src/api/takeover.ts')
  for (const code of [
    'takeover_agent_unavailable',
    'takeover_admin_required',
    'nginx_already_managed',
    'nginx_include_conflict',
    'nginx_test_failed',
    'nginx_reload_failed',
    'nginx_rollback_failed',
    'takeover_plan_invalid',
  ]) {
    assert.match(api, new RegExp(`${code}: '[^']*[\\u4e00-\\u9fff]`))
  }
})
