// Source-level contracts for the Docker UI overlay/confirmation/form repair.
// Real pointer/keyboard checks remain a browser verification item; these keep
// the structure that enables them from drifting back.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')
const component = (name) => read(`src/views/docker/components/${name.endsWith('.vue') ? name : `${name}.vue`}`)

const MODAL_FILES = [
  'BackupExportModal.vue',
  'BackupImportModal.vue',
  'ComposeEditorModal.vue',
  'ComposeLogsModal.vue',
  'ComposeTemplateGallery.vue',
  'ContainerBackupExportModal.vue',
  'ContainerInspectModal.vue',
  'ContainerLogsModal.vue',
  'ContainerRenameModal.vue',
  'ContainerStatsModal.vue',
  'ContainerTerminalModal.vue',
  'CreateContainerModal.vue',
  'DockerAccessSettings.vue',
  'DockerConfirmModal.vue',
  'DockerMirrorSettings.vue',
  'DockerNetworksTab.vue',
  'DockerOnlineImagesTab.vue',
  'DockerVolumesTab.vue',
  'ImageBuildEntry.vue',
  'ImageLoadEntry.vue',
  'ImagePullModal.vue',
  'ImagePushModal.vue',
  'ImageRowMenu.vue',
  'RegistryEditorModal.vue',
]

test('every Docker modal keeps its actions in #footer and never scrolls them in the body', () => {
  for (const name of MODAL_FILES) {
    const source = component(name)
    assert.match(source, /<UiModal\b|DockerConfirmModal/, name)
    assert.match(source, /<template #footer>|DockerConfirmModal/, name)
    assert.doesNotMatch(source, /:footer="false"/, name)
  }
  // The shared typed gate owns the same footer layout for all its callers.
  const confirm = component('DockerConfirmModal')
  assert.match(confirm, /<template #footer>[\s\S]*?取消[\s\S]*?\{\{ confirmLabel \}\}/)
})

test('busy Docker dialogs use the shared busy guard instead of hand-written close props', () => {
  const busyModals = [
    'BackupExportModal.vue',
    'BackupImportModal.vue',
    'ComposeEditorModal.vue',
    'ContainerBackupExportModal.vue',
    'ContainerRenameModal.vue',
    'CreateContainerModal.vue',
    'DockerAccessSettings.vue',
    'DockerConfirmModal.vue',
    'DockerMirrorSettings.vue',
    'DockerNetworksTab.vue',
    'DockerVolumesTab.vue',
    'ImageBuildEntry.vue',
    'ImageLoadEntry.vue',
    'ImagePullModal.vue',
    'ImagePushModal.vue',
    'RegistryEditorModal.vue',
  ]
  for (const name of busyModals) {
    const source = component(name)
    assert.match(source, /:busy="/, name)
    assert.doesNotMatch(source, /mask-closable|esc-to-close|on-before-cancel/, name)
  }
})

test('DockerHostPanel keeps install failures visible inside the gate and on the card', () => {
  const host = component('DockerHostPanel')
  assert.match(host, /const installFailed = ref\(false\)/)
  assert.match(host, /installFailed\.value = true/)
  assert.match(host, /:error="error"/)
  assert.match(host, /installFailed \? '安装 Docker 失败' : '主机状态读取失败'/)
  assert.match(host, /title="安装 Docker"/)
})

test('typed confirmation is reserved for destructive actions and ordinary verbs use a popconfirm', () => {
  // Destructive paths keep the typed gates.
  for (const name of [
    'DockerContainersTab.vue',
    'DockerNetworksTab.vue',
    'DockerVolumesTab.vue',
    'DockerPruneEntry.vue',
    'DockerRegistriesTab.vue',
    'DockerUninstallCard.vue',
    'ComposeRemoveModal.vue',
    'ImageRowMenu.vue',
  ]) {
    const source = component(name)
    assert.ok(
      /DockerConfirmModal|UiTypedConfirm/.test(source),
      `${name} must keep its destructive confirmation`,
    )
  }

  // Service start/stop/restart and mirror apply are ordinary: lightweight.
  const daemon = component('DockerDaemonServiceCard')
  assert.match(daemon, /UiPopconfirm/)
  assert.doesNotMatch(daemon, /UiTypedConfirm/)
  assert.match(daemon, /hostService\(action, PHRASES\[action\]\)/)

  const mirror = component('DockerMirrorSettings')
  assert.match(mirror, /UiPopconfirm/)
  assert.doesNotMatch(mirror, /UiTypedConfirm/)

  const actions = component('ComposeActions')
  assert.match(actions, /<UiPopconfirm[\s\S]*?启动项目（up）/)
  assert.match(actions, /<UiPopconfirm[\s\S]*?停止项目（down）/)
  assert.match(actions, /<UiPopconfirm[\s\S]*?重启/)
  assert.match(actions, /composeAction\(props\.project\.name, kind, props\.project\.name\)/)
  assert.match(actions, /rebuildComposeProject\(props\.project\.name, typed\)/)
  assert.match(actions, /:expected="project\.name"/)

  assert.match(component('ComposeDetail'), /<UiPopconfirm[\s\S]*?应用文件（启动）/)
})

test('DockerConfirmModal, ComposeRemoveModal and ImageRowMenu share one implementation without nested labels', () => {
  const confirm = component('DockerConfirmModal')
  assert.doesNotMatch(confirm, /<label/)
  assert.match(confirm, /<slot \/>/)
  assert.match(confirm, /role="alert"/)
  assert.match(confirm, /const expected = computed\(\(\) => props\.expected\.trim\(\)\)/)

  // ComposeRemoveModal and ImageRowMenu both delegate to the shared gate.
  const remove = component('ComposeRemoveModal')
  assert.match(remove, /<DockerConfirmModal/)
  assert.doesNotMatch(remove, /<label/)
  assert.doesNotMatch(remove, /UiCheckbox/)
  assert.match(remove, /allow-volumes/)

  const rows = component('ImageRowMenu')
  assert.match(rows, /<DockerConfirmModal/)
  assert.doesNotMatch(rows, /<label/)
  assert.doesNotMatch(rows, /UiCheckbox/)
  assert.match(rows, /:expected="removeTarget"/)
  assert.match(rows, /typedValue\.trim\(\) !== target/)
})

test('ImageRowMenu uses the shared row actions menu and keeps its dialogs in the footer', () => {
  const rows = component('ImageRowMenu')
  assert.match(rows, /import \{[\s\S]*?RowActions,[\s\S]*?\} from '\.\.\/\.\.\/\.\.\/components\/ui'/)
  assert.match(rows, /<RowActions/)
  assert.match(rows, /:max-visible="0"/)
  assert.match(rows, /menu-label="镜像操作"/)
  assert.doesNotMatch(rows, /menuVisible/)
  assert.match(rows, /const exportVisible = ref\(false\)/)
  assert.match(rows, /最长约 5 分钟/)
  assert.match(rows, /<template #footer>/)
  assert.equal((rows.match(/<template #footer>/g) ?? []).length, 2)
})

test('compose, restore and registry forms use the shared form layer and password wrapper', () => {
  for (const name of ['ComposeCreateForm.vue', 'BackupRestoreForm.vue', 'RegistryEditorModal.vue']) {
    const source = component(name)
    assert.match(source, /<UiForm\b/, name)
    assert.match(source, /<UiFormItem\b/, name)
  }
  const registry = component('RegistryEditorModal')
  assert.match(registry, /<UiInputPassword/)
  assert.doesNotMatch(registry, /type="password"/)
  assert.doesNotMatch(registry, /v-model="registry\??\.password"/)
  assert.match(component('ImagePushModal'), /<UiInputPassword/)

  // Restore actions moved out of the long form into the modal footer.
  const restore = component('BackupRestoreForm')
  assert.match(restore, /defineExpose\(\{ ready, submit, retryOptions, currentOptions \}\)/)
  const modal = component('BackupImportModal')
  assert.match(modal, /@click="formRef\?\.submit\(\)"/)
  assert.match(modal, /@click="formRef\?\.retryOptions\(\)"/)
  assert.match(modal, /:disabled="!restoreReady \|\| busy"/)
  assert.match(modal, /用这些设置重新上传并恢复/)
  assert.doesNotMatch(restore, /<div class="actions">/)
  assert.doesNotMatch(restore, /@click="emit\('retry'/)
})

test('read-only file panel hides inert tabs; log counts and backup steps state their scope', () => {
  const panel = component('ComposeFilePanel')
  assert.match(panel, /<UiTabs\s+v-if="editable"/)

  const logs = component('ContainerLogsModal')
  assert.match(logs, /显示 \{\{ lines\.length \}\} 行/)
  assert.match(logs, /共接收 \{\{ received \}\} 行/)
  const composeLogs = component('ComposeLogsModal')
  assert.match(composeLogs, /显示 \{\{ logs\.split\('\\n'\)\.length \}\} 行/)

  const backup = component('BackupImportModal')
  assert.match(backup, /const stepLabel = computed/)
  assert.match(backup, /第 1 步 · 选择并校验归档/)
  assert.match(backup, /第 2 步 · 解包密码/)
  assert.match(backup, /第 3 步 · 确认并恢复/)
  assert.match(backup, /<h3 id="backup-restore-title">/)
})
