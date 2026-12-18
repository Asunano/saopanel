// Contract guard for the update mirror-source settings card. The backend is
// the source of truth for the mirror list and default mode; the card only edits
// the mode and shows the returned addresses read-only.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('mirror settings API reads and writes /api/settings/mirror', () => {
  const api = read('src/api/settings.ts')
  for (const text of [
    "export type MirrorMode = 'auto' | 'direct' | 'mirror'",
    'export interface MirrorSettings',
    'mirrors: string[]',
    'default_mode: string',
    'getMirrorSettings',
    'saveMirrorSettings',
    '/api/settings/mirror',
    "method: 'PUT'",
    'JSON.stringify({ mode })',
  ]) {
    assert.match(api, new RegExp(text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')))
  }
})

test('mirror card exposes the three modes and save flow', () => {
  const card = read('src/views/settings/components/MirrorSourceCard.vue')
  for (const text of [
    '镜像源',
    '面板更新',
    '应用商店索引与应用包下载',
    '自动（默认）',
    '仅直连 GitHub',
    '仅镜像',
    'value: \'auto\'',
    'value: \'direct\'',
    'value: \'mirror\'',
    '保存镜像源',
    '镜像源已保存，立即用于面板更新检查；节点 agent 重启/重连后应用',
    '重新读取',
    'getMirrorSettings',
    'saveMirrorSettings',
    'UiSkeleton',
    'UiSelect',
    'UiAlert',
  ]) {
    assert.ok(card.includes(text), `MirrorSourceCard.vue must mention ${text}`)
  }
  assert.match(card, /useSettingsDirtyFlag\('mirror-source', '镜像源', 'update', \(\) => dirty\.value\)/)
  assert.match(card, /if \(saving\.value \|\| !dirty\.value\) return/)
  // Save outcomes are toasts; the card keeps no inline success banner.
  assert.match(card, /toast\.success\('镜像源已保存，立即用于面板更新检查；节点 agent 重启\/重连后应用'\)/)
  assert.doesNotMatch(card, /saved\.value/)
  assert.doesNotMatch(card, /<UiAlert v-if="saved"/)
  assert.doesNotMatch(card, /color="neutral"/)
  assert.match(card, /<UiTag[^>]*color="gray"/)
  assert.match(card, /<UiSelect[^>]*aria-label="镜像源档位"/)
  assert.doesNotMatch(card, /role="group"/)
})

test('mirror card stays inside tokens and mobile width', () => {
  const card = read('src/views/settings/components/MirrorSourceCard.vue')
  assert.doesNotMatch(card, /\.arco-/)
  assert.doesNotMatch(card, /!important/)
  assert.doesNotMatch(card, /\sstyle="/)
  assert.doesNotMatch(card, /from '@arco-design\/web-vue'/)
  assert.match(card, /overflow-wrap: anywhere/)
  assert.match(card, /min-width: 0/)
})

test('settings page mounts the mirror card above the update card', () => {
  const index = read('src/views/settings/index.vue')
  assert.match(index, /import MirrorSourceCard from '.\/components\/MirrorSourceCard\.vue'/)
  const block = index.match(/<template #tab-update>([\s\S]*?)<\/template>/)?.[1] ?? ''
  const mirrorAt = block.indexOf('<MirrorSourceCard')
  const updateAt = block.indexOf('<UpdateCard')
  assert.ok(mirrorAt >= 0, 'tab-update must mount MirrorSourceCard')
  assert.ok(updateAt > mirrorAt, 'MirrorSourceCard must sit above UpdateCard')
})
