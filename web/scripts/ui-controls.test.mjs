// Structural contract of the last hand-written controls that moved to Arco:
// the four remaining <details> disclosures, the shell breadcrumb, the update
// red dot, the plain-text loading sentences, and the two wrappers this round
// had to add for them (UiSpin and UiBadge). What the wrapper layer owns is the
// accessibility Arco 2.59 does not ship — the live region of a spinner and the
// name of a badge — plus the rule that a page never writes either by hand.
// Browser behaviour is checked separately.

import assert from 'node:assert/strict'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

function walk(dir) {
  const out = []
  for (const entry of readdirSync(dir)) {
    const path = join(dir, entry)
    if (statSync(path).isDirectory()) out.push(...walk(path))
    else out.push(path)
  }
  return out
}

const spin = read('src/components/ui/UiSpin.vue')
const badge = read('src/components/ui/UiBadge.vue')
const barrel = read('src/components/ui/index.ts')

test('UiSpin is exported beside the other wrappers and adds no style of its own', () => {
  assert.match(barrel, /export \{ default as UiSpin \} from '\.\/UiSpin\.vue'/)
  // The look is Arco's: the wrapper declares no <style> block at all, so there
  // is nothing in it that could drift from the library.
  assert.doesNotMatch(spin, /<style/)
  // Every other prop, event and slot travels unchanged.
  assert.match(spin, /v-bind="\$attrs"/)
  assert.match(spin, /<a-spin/)
})

test('UiSpin makes the spinner a status region, and never makes the content one', () => {
  // Arco 2.59 renders a <div> with an icon and an optional tip: no role, no
  // live region. A standalone spinner is the status message, so its root is one.
  assert.match(spin, /const MASK = '\.arco-spin-mask'/)
  assert.match(spin, /if \(!slots\.default\) \{\s*mark\(el\)\s*return/)
  assert.match(spin, /mark\(el\.querySelector<HTMLElement>\(MASK\)\)/)
  assert.match(spin, /target\.setAttribute\('role', 'status'\)/)
  assert.match(spin, /target\.setAttribute\('aria-live', 'polite'\)/)
  // A spinner that wraps content would otherwise put that content in the live
  // region, where every change to it is read out.
  assert.match(spin, /const slots = useSlots\(\)/)
  // A caller that names the region itself keeps its own role.
  assert.match(spin, /if \(!target\.hasAttribute\('role'\)\) target\.setAttribute\('role', 'status'\)/)
  assert.match(spin, /if \(!target\.hasAttribute\('aria-live'\)\) target\.setAttribute\('aria-live', 'polite'\)/)
  // Arco creates the mask when loading turns true, so the DOM is watched.
  assert.match(spin, /new MutationObserver\(\(\) => void nextTick\(sync\)\)/)
  assert.match(spin, /observer\.observe\(el, \{ childList: true, subtree: true \}\)/)
  assert.match(spin, /onBeforeUnmount\(\(\) => observer\?\.disconnect\(\)\)/)
})

test('UiBadge is exported beside the other wrappers and adds no style of its own', () => {
  assert.match(barrel, /export \{ default as UiBadge \} from '\.\/UiBadge\.vue'/)
  assert.doesNotMatch(badge, /<style/)
  assert.match(badge, /v-bind="\$attrs"/)
  assert.match(badge, /<a-badge/)
})

test('UiBadge names the mark Arco drew, whichever shape it is', () => {
  // Every shape Arco's getDot() returns is a plain span: a dot has no text at
  // all, so nothing says what it is for.
  for (const mark of [
    '.arco-badge-dot',
    '.arco-badge-number',
    '.arco-badge-text',
    '.arco-badge-status-wrapper',
    '.arco-badge-custom-dot',
  ]) {
    assert.match(badge, new RegExp(mark.replace('.', '\\.')))
  }
  assert.match(badge, /defineProps<\{ label: string \}>\(\)/)
  assert.match(badge, /mark\.setAttribute\('role', 'img'\)/)
  assert.match(badge, /mark\.setAttribute\('aria-label', props\.label\)/)
  // Arco swaps one mark for another when count / dot / status change.
  assert.match(badge, /new MutationObserver\(\(\) => void nextTick\(sync\)\)/)
  assert.match(badge, /observer\.observe\(el, \{ childList: true, subtree: true \}\)/)
  assert.match(badge, /onBeforeUnmount\(\(\) => observer\?\.disconnect\(\)\)/)
  // The label is the wrapper's own prop: it must not reach <a-badge> as an attribute.
  assert.doesNotMatch(badge, /:label=|label="/)
})

test('no page keeps a native details element', () => {
  // The three disclosures that moved last round and the four that moved now.
  for (const file of walk(join(root, 'src')).filter((path) => path.endsWith('.vue'))) {
    const relative = file.slice(root.length + 1)
    // The native-Arco comparison page is deliberately outside the wrapper layer.
    if (relative.endsWith('ArcoPreview.vue')) continue
    assert.doesNotMatch(readFileSync(file, 'utf8'), /<details[\s>]|<summary[\s>]/, relative)
  }
})

test('the shell breadcrumb is the wrapper, and the outer box keeps its class', () => {
  const shell = read('src/components/AppShell.vue')
  assert.match(shell, /<UiBreadcrumb label="面包屑">/)
  assert.match(shell, /<UiBreadcrumbItem v-if="groupTitle && groupTitle !== pageTitle">/)
  assert.match(shell, /<UiBreadcrumbItem>\s*<span class="crumb-current">\{\{ pageTitle \}\}<\/span>/)
  assert.doesNotMatch(shell, /<nav v-if="pageTitle"/)
  assert.doesNotMatch(shell, /crumb-sep/)
  // The shell stylesheet hides `.crumbs` under 720px, so the class stays on the
  // box around the trail.
  assert.match(shell, /<div v-if="pageTitle" class="crumbs">/)
  const css = read('src/components/AppShell.css')
  assert.match(css, /@media \(max-width: 720px\)[\s\S]*?\.crumbs \{\s*display: none/)
  // The group is a label, not a route: a menu group has no path in /api/modules.
  assert.doesNotMatch(shell, /crumb-group[^>]*href/)
})

test('a sentence that says what is being read is the tip of a spin', () => {
  const tips = [
    ['src/components/shell/NotificationCenter.vue', 'tip="正在读取任务与告警…"'],
    ['src/views/ai/components/SetupGuide.vue', 'tip="正在读取模型配置…"'],
    ['src/views/database/components/ServerBackupsPanel.vue', 'tip="正在读取数据库列表…"'],
    ['src/views/database/components/ServerUserGrantDialog.vue', 'tip="正在读取当前授权…"'],
    ['src/views/docker/components/ContainerLogsModal.vue', 'tip="正在读取日志…"'],
    ['src/views/docker/components/DockerAccessSettings.vue', 'tip="正在读取面板配置…"'],
    ['src/views/logs/components/LogSummaryPanel.vue', 'tip="正在读取访问摘要…"'],
    ['src/views/database/components/redis/RedisKeyDetail.vue', 'tip="正在读取 key 详情…"'],
    ['src/views/database/components/redis/RedisKeyTable.vue', 'tip="正在扫描 keyspace…"'],
    ['src/views/settings/components/UpdateDialog.vue', 'tip="正在读取更新状态…"'],
    ['src/views/site/components/SiteDatabaseFields.vue', 'tip="正在读取可写数据库服务器…"'],
    ['src/views/system/components/AppServiceList.vue', 'tip="正在读取应用状态…"'],
    ['src/views/docker/components/ImageLoadEntry.vue', 'tip="归档已上传，节点正在导入…"'],
  ]
  for (const [file, tip] of tips) {
    const source = read(file)
    assert.match(source, new RegExp(`<UiSpin[\\s\\S]*?${tip.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}`), file)
    assert.match(source, /UiSpin/, `${file} must import it`)
  }
  // The Engine card reaches the same sentence through a computed tip, because
  // the daemon can answer and still refuse to hand over the facts.
  const engine = read('src/views/docker/components/DockerEngineCard.vue')
  assert.match(engine, /const readingTip = computed\(/)
  assert.match(engine, /<UiSpin v-else-if="!engine" :tip="readingTip" \/>/)
  // The one place a tip would grow the row it sits in keeps the words beside
  // the spinner instead.
  const services = read('src/views/system/components/SystemServicesTab.vue')
  assert.match(services, /<div v-if="refreshing && services\.length" class="hint row">\s*<UiSpin :size="14" \/>\s*<span>正在刷新服务列表…<\/span>/)
})

test('a sentence that names nothing is a skeleton in the shape of what is coming', () => {
  const skeletons = [
    ['src/views/ai/components/HistoryList.vue', '<UiSkeleton v-if="loading" :animation="true" />'],
    ['src/views/cron/CronHistoryModal.vue', '<UiSkeleton v-if="loading && jobs.length === 0" :animation="true" />'],
    ['src/views/file/components/FileEditorModal.vue', '<UiSkeleton v-if="loading" :animation="true" :rows="8" />'],
    ['src/views/settings/components/SettingsAside.vue', '<UiSkeleton v-if="auditLoading" :animation="true" :rows="2" />'],
    ['src/views/terminal/components/SshTargetManager.vue', '<UiSkeleton v-if="loading" :animation="true" />'],
    ['src/views/docker/components/ComposeLogPane.vue', '<UiSkeleton v-else-if="loading && !logs" class="console" :animation="true" />'],
    ['src/views/docker/components/ComposeLogsModal.vue', '<UiSkeleton v-if="loading && !logs" class="logs" :animation="true" />'],
  ]
  for (const [file, line] of skeletons) {
    const source = read(file)
    assert.ok(source.includes(line), `${file} must render ${line}`)
    assert.match(source, /UiSkeleton/, `${file} must import it`)
  }
})

test('no loading flag still paints its waiting state as a hint paragraph', () => {
  // A loading element that is gated on a loading flag, carries a hint-ish class
  // and renders its words as text. Sentences that only mention a running thing
  // (a model answering, a summary that is still loading) are not waiting states.
  const sentence = /<(p|div)\b[^>]*\bv-(if|else-if)="[^"]*(loading|Loading|refreshing|phase|state)[^"]*"[^>]*class="[^"]*(hint|loading|note|meta)[^"]*"[^>]*>[^<]*(正在|读取中|加载中)/
  const files = walk(join(root, 'src'))
    .filter((path) => path.endsWith('.vue'))
    .filter((path) => !path.includes(join('src', 'components', 'ui')))
  for (const file of files) {
    const relative = file.slice(root.length + 1)
    readFileSync(file, 'utf8')
      .split('\n')
      .forEach((line, index) => {
        assert.doesNotMatch(line, sentence, `${relative}:${index + 1}`)
      })
  }
})

test('the two forms without a model now hand a-form one', () => {
  // a-form declares `model` required, so each mount logged a missing-prop warning.
  for (const [file, form] of [
    ['src/views/monitor/components/AlertRuleModal.vue', 'const form = reactive({ name, nodeID, metric, operator, threshold, duration, severity, channelIDs, enabled })'],
    ['src/views/monitor/components/ChannelModal.vue', 'const form = reactive({ name, url, enabled })'],
  ]) {
    const source = read(file)
    assert.match(source, /<UiForm\b[^>]*:model="form"[^>]*layout="vertical"/, file)
    assert.match(source, /<UiForm\b[^>]*:rules="rules"/, file)
    assert.match(source, /<UiFormItem\b[^>]*field="/, file)
    // The object holds the same refs the fields bind to, so nothing else moves.
    assert.ok(source.includes(form), `${file} must build ${form}`)
    assert.doesNotMatch(source, /<UiForm layout="vertical">/, file)
  }
})
