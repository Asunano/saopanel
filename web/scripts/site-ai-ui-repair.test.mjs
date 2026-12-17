// Source-level contracts for the site/AI UI repair: vertical settings tabs,
// honest loading/error/absent states, valid label associations, history search
// clear actions, millisecond timestamps, model-picker states and full-card hit
// areas. Browser keyboard/touch checks remain the QA matrix item.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')
const site = (name) => read(`src/views/site/components/${name}.vue`)
const ai = (name) => read(`src/views/ai/components/${name}.vue`)

test('SiteSettingsModal uses a vertical UiTabs strip and no aria-current=page misuse', () => {
  const modal = site('SiteSettingsModal')
  const css = read('src/views/site/components/SiteSettingsModal.css')
  assert.match(modal, /<UiTabs/)
  assert.match(modal, /direction="vertical"/)
  assert.match(modal, /<UiTabPane v-for="item in sections"/)
  assert.match(modal, /:active-key="active"/)
  assert.match(modal, /hide-content/)
  assert.match(modal, /:tab-id="tabId"/)
  assert.match(modal, /:panel-id="panelId"/)
  assert.match(modal, /role="tabpanel"/)
  assert.match(modal, /:aria-labelledby="tabId\(active\)"/)
  assert.doesNotMatch(modal, /aria-current="page"|settings-nav-button/)
  assert.match(modal, /revealActiveNav/)
  assert.match(css, /\.settings-nav-tabs/)
})

test('CertTab separates loading, read error and absent, and disables issuance when unknown', () => {
  const tab = site('CertTab')
  assert.match(tab, /const loading = ref\(true\)/)
  assert.match(tab, /const error = ref\(''\)/)
  assert.match(tab, /const unknown = computed\(\(\) => loading\.value \|\| !!error\.value \|\| !cert\.value\)/)
  assert.match(tab, /catch \(e\) \{[\s\S]*?cert\.value = null[\s\S]*?error\.value = errorText\(e\)/)
  assert.match(tab, /读取证书状态失败/)
  assert.match(tab, /正在读取证书状态/)
  assert.match(tab, /:disabled="!!busy \|\| unknown"/)
  assert.match(tab, /:disabled="!site\.tls \|\| !!busy \|\| unknown"/)
  assert.match(tab, /aria-label="强制 HTTPS"/)
  assert.match(tab, /aria-label="HSTS"/)
  assert.match(tab, /statusKey\.value === 'loading'/)
  assert.match(tab, /statusKey\.value === 'unknown'/)
})

test('RuntimeTab reports a failed request as an error with retry, not a missing manifest', () => {
  const tab = site('RuntimeTab')
  assert.match(tab, /const loading = ref\(true\)/)
  assert.match(tab, /const error = ref\(''\)/)
  assert.match(tab, /catch \(e\) \{[\s\S]*?error\.value = e instanceof Error \? e\.message/)
  assert.match(tab, /v-else-if="error" type="error" title="读取运行时状态失败" role="alert"/)
  assert.match(tab, /v-else-if="site\.runtime === 'php' && !phpApp" type="warning"/)
  assert.match(tab, /if \(loading\.value\) return '正在检查…'/)
  assert.match(tab, /if \(error\.value\) return '读取失败'/)
  assert.match(tab, /if \(!phpApp\.value\) return '清单中未找到'/)
  assert.match(tab, /正在检查运行时状态/)
  assert.match(tab, /共享的 PHP/)
  assert.doesNotMatch(tab, /var\/run\/saopanel\/php/)
})

test('BackupTab renders restore/clone validation and request errors inline and can retry', () => {
  const tab = site('BackupTab')
  assert.match(tab, /function errorText/)
  assert.match(tab, /restoreError\.value = 'confirm_required: 请输入这份备份的 ID'/)
  assert.match(tab, /restoreError\.value = errorText\(e\)/)
  assert.match(tab, /cloneError\.value = '克隆必须手输新站点 ID 和至少一个新域名'/)
  assert.match(tab, /cloneError\.value = errorText\(e\)/)
  assert.match(tab, /<UiAlert v-if="restoreError" type="error" title="恢复失败" role="alert">/)
  assert.match(tab, /<UiAlert v-if="cloneError" type="error" title="克隆失败" role="alert">/)
  assert.match(tab, /for="site-backup-restore-confirm"/)
  assert.match(tab, /for="site-backup-clone-id"/)
  assert.match(tab, /@click="restore">确认恢复/)
  assert.match(tab, /@click="clone">确认克隆/)
})

test('site controls have valid label associations and dialogs use UiFormItem', () => {
  const fields = site('SiteFormFields')
  assert.doesNotMatch(fields, /<label class="form-row">/)
  assert.match(fields, /<label class="row-label" :for="fieldId\('domains'\)">/)
  assert.match(fields, /<label class="row-label" :for="fieldId\('name'\)">/)
  assert.match(fields, /<UiFormItem label="运行环境"/)
  assert.match(fields, /:id="fieldId\('id'\)"/)
  assert.match(fields, /:id="fieldId\('template-version'\)"/)

  const dbFields = site('SiteDatabaseFields')
  assert.match(dbFields, /<UiForm/)
  assert.match(dbFields, /<UiFormItem label="数据库服务器"/)
  assert.match(dbFields, /<UiFormItem label="数据库名"/)
  assert.match(dbFields, /aria-label="同时创建数据库"/)

  const createDialog = site('CreateSiteDatabaseDialog')
  const bindDialog = site('BindSiteDatabaseDialog')
  for (const source of [createDialog, bindDialog]) {
    assert.match(source, /<UiForm/)
    assert.match(source, /<UiFormItem/)
    assert.match(source, /:busy="busy"/)
  }
  assert.match(createDialog, /<UiFormItem label="数据库服务器" field="serverID">/)
  assert.match(bindDialog, /<UiFormItem label="数据库服务器" field="serverID">/)
  assert.match(bindDialog, /<UiFormItem[\s\S]*?label="数据库"/)

  assert.match(site('CertTab'), /aria-label="强制 HTTPS"/)
  assert.match(site('CertTab'), /aria-label="HSTS"/)
  assert.match(site('BackupCreateDialog'), /<UiSwitch v-model="includeDB" aria-label="包含关联数据库" \/>/)
  assert.doesNotMatch(site('BackupCreateDialog'), /<label class="field-row">/)
  assert.match(site('SiteSettingsModal'), /for="site-delete-confirm"/)
  assert.match(site('SiteDatabasesTab'), /for="site-db-unbind-confirm"/)
  assert.match(site('ConfigTab'), /<UiFormItem label="与旧版本比较"/)
  assert.match(site('LogsTab'), /<UiFormItem label="日志源"/)
})

test('AI HistoryList search clears and its filtered EmptyState clears the query', () => {
  const list = ai('HistoryList')
  assert.match(list, /class="history-search"[\s\S]*?allow-clear/)
  assert.match(list, /kind="filtered"[\s\S]*?cta="清除搜索"[\s\S]*?@action="query = ''"/)
})

test('ChatEmpty timestamps are milliseconds and prompt cards make hover and hit area match', () => {
  const empty = ai('ChatEmpty')
  assert.match(empty, /function when\(ms: number\): string/)
  assert.match(empty, /const diff = Math\.max\(0, Date\.now\(\) - ms\)/)
  assert.match(empty, /const minute = 60_000/)
  assert.doesNotMatch(empty, /Date\.now\(\) \/ 1000/)
  assert.match(empty, /class="prompt-card"[\s\S]*?hoverable[\s\S]*?flush/)
  assert.match(empty, /\.prompt \{[\s\S]*?padding: var\(--sp-12\);/)

  const board = ai('AiBoardTab')
  assert.match(board, /class="doc-card" hoverable flush/)
  const css = read('src/views/ai/components/AiBoardTab.css')
  assert.match(css, /\.doc \{[\s\S]*?padding: var\(--sp-12\);/)
})

test('ModelPicker separates loading, error, empty upstream and all-added states', () => {
  const picker = ai('ModelPickerDialog')
  assert.match(picker, /const error = ref\(''\)/)
  assert.match(picker, /catch \(e\) \{[\s\S]*?error\.value = e instanceof Error/)
  assert.doesNotMatch(picker, /error\.value = '上游没有返回模型/)
  assert.match(picker, /<UiAlert v-if="error" type="error" title="读取上游模型失败" role="alert">/)
  assert.match(picker, /@click="load">重试/)
  assert.match(picker, /<UiSkeleton v-if="loading"/)
  assert.match(picker, /v-else-if="error"/)
  assert.match(picker, /v-else-if="models\.length === 0"/)
  assert.match(picker, /v-else-if="available\.length === 0"/)
  assert.match(picker, /v-else class="model-list"/)
  assert.match(picker, /重新读取上游模型/)
  assert.match(picker, /已添加；也可以手动填写模型名/)
  assert.match(picker, /:busy="saving"/)
})
