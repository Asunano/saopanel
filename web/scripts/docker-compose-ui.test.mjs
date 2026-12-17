// Source-level contract checks and pure-function tests for the Docker compose,
// backup, host, registry, network and volume surfaces (slice web-compose).
// The backend contracts are fixed; these keep the UI from drifting to a
// different verb, timeout, confirmation rule or status label. Real Docker
// daemon coverage remains a Linux E2E item.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')
const view = (name) => `src/views/docker/components/${name}`
const transpile = (source) =>
  ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  }).outputText
const loadModule = (source) =>
  import(`data:text/javascript;base64,${Buffer.from(source).toString('base64')}`)

async function loadComposeDraft() {
  return loadModule(transpile(read('src/views/docker/composeDraft.ts')))
}

async function loadBackupOptions() {
  // The module imports types only, so the transpiled file has no import left.
  return loadModule(transpile(read('src/views/docker/backupOptions.ts')))
}

// useBundleImport talks to vue and to the two api modules; both are replaced by
// stubs in front of the transpiled body, the way the other Docker tests load
// src/api/docker.ts. The handler is read at call time, so one test can change
// what the node answers between steps.
async function loadBundleImport() {
  const source = read('src/views/docker/useBundleImport.ts')
    .replace(/import\s*\{[^}]*\}\s*from\s*'vue'/, '')
    .replace(/import\s*\{[^}]*\}\s*from\s*'\.\.\/\.\.\/api'/, '')
    .replace(/import\s*\{[\s\S]*?\}\s*from\s*'\.\.\/\.\.\/api\/docker'/, '')
  const stub = `const handler = () => globalThis.__bundleHandler
const push = (entry) => (globalThis.__bundleCalls ??= []).push(entry)
export const ref = (value) => ({ value })
export const computed = (fn) => ({ get value() { return fn() } })
export class ApiError extends Error {
  constructor(status, code, message) { super(message); this.status = status; this.code = code }
}
globalThis.__bundleApiError = ApiError
export const describeDockerError = (e) => (e && e.message) || String(e)
export const openBackupImport = (file, name) => { push({ fn: 'open', file, name }); return handler().open(file, name) }
export const uploadBackupChunks = (session, file, onProgress) => { push({ fn: 'upload', session }); return handler().upload(session, file, onProgress) }
export const completeBackupImport = (id, password) => { push({ fn: 'complete', id, password }); return handler().complete(id, password) }
export const getBackupImport = (id) => { push({ fn: 'status', id }); return handler().status(id) }
export const restoreBackupImport = (id, req) => { push({ fn: 'restore', id, req }); return handler().restore(id, req) }
export const cancelBackupImport = (id) => { push({ fn: 'cancel', id }); return Promise.resolve() }
`
  return loadModule(stub + transpile(source))
}

const MANIFEST = {
  format: 'saopanel-docker-backup/v1',
  created_at: '2026-12-13T00:00:00Z',
  source: { hostname: 'src-host', arch: 'amd64' },
  project: 'demo',
  project_dir: '/srv/compose/demo',
  services: ['web'],
  files: [],
  images: [],
  volumes: [],
  binds: [],
  compose_sha256: 'x',
  consistent: true,
}
const MAPPING = {
  file: 'compose.yaml',
  service: 'web',
  host: '0.0.0.0',
  port: 8090,
  proto: 'tcp',
  container: '80',
  raw: '0.0.0.0:8090:80/tcp',
}
const PORT_CONFLICT = {
  kind: 'port',
  name: '0.0.0.0:8090/tcp',
  detail: '端口已被占用',
  ports: [MAPPING],
}
const READY = {
  import_id: 's1',
  state: 'ready',
  filename: 'bundle.tar.gz',
  size: 16,
  received: 16,
  encrypted: false,
  manifest: MANIFEST,
  created_at: '2026-12-13T00:00:00Z',
  expires_at: '2026-12-14T00:00:00Z',
}
const file = (name = 'bundle.tar.gz') => ({ name, size: 16 })
const options = (patch = {}) => ({
  project: '',
  start: false,
  volumePolicy: 'reject',
  portOverrides: [],
  bindOwnership: [],
  volumeOwnership: [],
  ...patch,
})

// The retry is fire-and-forget; wait for the phase the test expects.
async function until(phase, want, tries = 50) {
  for (let i = 0; i < tries && phase.value !== want; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 0))
  }
  assert.equal(phase.value, want)
}

test('WCP-3 compose project name follows the CLI grammar', async () => {
  const mod = await loadComposeDraft()
  const draft = (project, yaml) => ({ project, projectDir: '', yaml, env: '', pull: false })
  const yaml = 'services:\n  web:\n    image: nginx:alpine\n'

  // Verified against the installed plugin: `docker compose --project-name
  // Foo.Bar config` and `… --project-name foo.bar` both exit 1 with "invalid
  // project name … must consist only of lowercase alphanumeric characters,
  // hyphens, and underscores". The panel refuses them before the save.
  for (const bad of ['MyApp', 'foo.bar', 'Foo', 'my_app.1', 'a'.repeat(65)]) {
    assert.notEqual(mod.projectNameProblem(bad), '', `${bad} must be refused`)
  }
  for (const good of ['halo', 'my_app-1', 'a', '9lives', 'a'.repeat(64)]) {
    assert.equal(mod.projectNameProblem(good), '', `${good} must be accepted`)
  }
  assert.match(mod.COMPOSE_PROJECT_RULE, /小写/)
  assert.equal(mod.composeDraftProblems(draft('MyApp', yaml), '').project !== '', true)
  assert.equal(mod.composeDraftProblems(draft('halo', yaml), '').project, '')

  // A name inferred from the file gets the same rule.
  const inferred = mod.composeDraftProblems(draft('', 'name: My.App\nservices:\n  web:\n    image: n\n'), '')
  assert.match(inferred.project, /推断的项目名/)

  // An existing project is judged by the same grammar: the field is disabled,
  // so the panel explains why the save is refused instead of letting the agent
  // answer 422 (and the CLI would refuse the start anyway).
  const existing = mod.composeDraftProblems(draft('MyApp', yaml), '')
  assert.notEqual(existing.project, '')
  assert.equal(mod.draftIsValid(existing), false)
})

test('WCP-1/2 import: conflict → new settings → re-upload → restore', async () => {
  const mod = await loadBundleImport()
  const calls = (globalThis.__bundleCalls = [])
  let sessions = 0
  let restores = 0
  globalThis.__bundleHandler = {
    open: async () => ({
      import_id: `s${(sessions += 1)}`,
      upload_url: '/x',
      filename: 'bundle.tar.gz',
      size: 16,
      chunk_size: 16,
      chunks: 1,
      max_bytes: 1 << 20,
      expires_at: 'later',
    }),
    upload: async (session, chosen, onProgress) => {
      onProgress?.(50)
    },
    complete: async () => READY,
    status: async () => ({
      ...READY,
      state: 'failed',
      conflicts: [PORT_CONFLICT],
      restore: {
        import_id: 's1',
        project: 'demo',
        project_dir: '/srv/compose/demo',
        started: false,
        published_ports: [MAPPING],
        conflicts: [PORT_CONFLICT],
        rolled_back: false,
      },
    }),
    restore: async (id, req) => {
      restores += 1
      if (restores === 1) {
        throw new globalThis.__bundleApiError(
          409,
          'docker_backup_conflict',
          '恢复预检发现 1 个冲突，未写入任何数据',
        )
      }
      return {
        import_id: id,
        project: req.project,
        project_dir: '/srv/compose/demo2',
        started: false,
        published_ports: [MAPPING],
        rolled_back: false,
      }
    },
  }

  let restored = 0
  const machine = mod.useBundleImport({ onRestored: () => (restored += 1) })
  await machine.stage(file())
  assert.equal(machine.phase.value, 'ready')
  assert.deepEqual(calls.map((call) => call.fn), ['open', 'upload', 'complete'])

  // A refused preflight: the conflict form is the whole answer.
  await machine.restore(options())
  assert.equal(machine.phase.value, 'conflict')
  assert.deepEqual(machine.conflicts.value, [PORT_CONFLICT])
  assert.equal(machine.outcome.value, 'refused', 'a refused restore is never a finished one')
  assert.equal(machine.result.value.rolled_back, false)
  assert.deepEqual(machine.result.value.published_ports, [MAPPING], 'the form still needs the bundle ports')
  assert.equal(machine.busy.value, false)

  // The operator fixes the port and renames the project, then retries: the new
  // settings — not the refused attempt's — must reach the next restore.
  const fixed = options({
    project: 'demo2',
    volumePolicy: 'skip',
    portOverrides: [{ file: 'compose.yaml', service: 'web', old: '8090', new: '18090' }],
  })
  machine.retry(fixed)
  await until(machine.phase, 'done')

  const restoreCalls = calls.filter((call) => call.fn === 'restore')
  assert.equal(restoreCalls.length, 2)
  assert.equal(restoreCalls[0].id, 's1')
  assert.equal(restoreCalls[1].id, 's2', 'the retry re-stages and gets a new session')
  assert.equal(restoreCalls[1].req.project, 'demo2')
  assert.equal(restoreCalls[1].req.volume_policy, 'skip')
  assert.deepEqual(restoreCalls[1].req.port_overrides, [
    { file: 'compose.yaml', service: 'web', old: '8090', new: '18090' },
  ])
  assert.equal(machine.outcome.value, 'done')
  assert.equal(machine.result.value.project, 'demo2')
  assert.equal(restored, 1)

  delete globalThis.__bundleCalls
  delete globalThis.__bundleHandler
})

test('WCP-2/11 a hand-picked file is never restored with the previous settings', async () => {
  const mod = await loadBundleImport()
  const calls = (globalThis.__bundleCalls = [])
  let sessions = 0
  let uploads = 0
  globalThis.__bundleHandler = {
    open: async () => ({
      import_id: `s${(sessions += 1)}`,
      upload_url: '/x',
      filename: 'bundle.tar.gz',
      size: 16,
      chunk_size: 16,
      chunks: 1,
      max_bytes: 1 << 20,
      expires_at: 'later',
    }),
    upload: async () => {
      uploads += 1
      if (uploads === 2) throw new Error('网络中断')
    },
    complete: async () => READY,
    status: async () => ({
      ...READY,
      state: 'failed',
      conflicts: [PORT_CONFLICT],
      restore: {
        import_id: 's1',
        project: 'demo',
        project_dir: '/srv/compose/demo',
        started: false,
        published_ports: [MAPPING],
        conflicts: [PORT_CONFLICT],
        rolled_back: false,
      },
    }),
    restore: async () => {
      throw new globalThis.__bundleApiError(409, 'docker_backup_conflict', '冲突')
    },
  }

  const machine = mod.useBundleImport()
  await machine.stage(file())
  await machine.restore(options())
  assert.equal(machine.phase.value, 'conflict')

  // The retry's upload fails: nothing is armed for the next file the operator
  // picks by hand.
  machine.retry(options({ project: 'demo2' }))
  await until(machine.phase, 'failed')
  assert.equal(machine.outcome.value, 'none')

  await machine.pickFile(file('other.tar.gz'))
  assert.equal(machine.phase.value, 'ready')
  const restores = calls.filter((call) => call.fn === 'restore')
  assert.equal(restores.length, 1, 'a hand-picked file waits for the operator')

  delete globalThis.__bundleCalls
  delete globalThis.__bundleHandler
})

test('WCP-2 the restore result never calls a refused or empty restore finished', () => {
  const result = read(view('BackupRestoreResult.vue'))
  const modal = read(view('BackupImportModal.vue'))
  const machine = read('src/views/docker/useBundleImport.ts')

  assert.match(result, /const refused = computed\(/)
  assert.match(result, /props\.result\.conflicts\?\.length \?\? 0\) > 0 \|\| !props\.result\.project/)
  assert.match(result, /v-if="refused"[\s\S]*?恢复没有写入任何数据/)
  assert.match(result, /v-else-if="!failed"/)
  // The state machine says what may be claimed; the dialog asks before it
  // summarises the recorded answer.
  assert.match(machine, /const outcome = computed<'none' \| 'done' \| 'refused' \| 'failed'>/)
  assert.match(machine, /if \(phase\.value === 'done'\) return 'done'/)
  assert.match(machine, /if \(recorded\.rolled_back \|\| \(recorded\.rollback_errors\?\.length \?\? 0\) > 0\) return 'failed'/)
  assert.match(modal, /<BackupRestoreResult v-if="result && outcome !== 'refused'" :result="result" \/>/)
})

test('WCP-1 the retry button carries the form settings', () => {
  const form = read(view('BackupRestoreForm.vue'))
  const modal = read(view('BackupImportModal.vue'))
  const machine = read('src/views/docker/useBundleImport.ts')

  assert.match(form, /function currentOptions\(\): BundleRestoreOptions/)
  assert.match(form, /emit\('restore', currentOptions\(\)\)/)
  assert.match(form, /function retryOptions\(\)[\s\S]*?emit\('retry', currentOptions\(\)\)/)
  assert.match(form, /\(e: 'retry', opts: BundleRestoreOptions\): void/)
  // The restore verbs live in the dialog footer so a long form cannot scroll
  // them away; the form only exposes its ready state and both actions.
  assert.match(modal, /@click="formRef\?\.retryOptions\(\)"/)
  assert.match(modal, /@click="formRef\?\.submit\(\)"/)
  assert.match(form, /defineExpose\(\{ ready, submit, retryOptions, currentOptions \}\)/)
  assert.match(modal, /@retry="retry"/)
  assert.match(machine, /function retry\(opts\?: BundleRestoreOptions\)/)
  assert.match(machine, /if \(opts\) pending\.value = opts/)
  // WCP-11: only retry() arms the automatic restore; a hand-picked file disarms it.
  assert.match(machine, /function pickFile\(chosen: File\)/)
  assert.match(machine, /retryAfterStage\.value = false\s*\n\s*return stage\(chosen\)/)
  assert.match(modal, /void pickFile\(chosen\)/)
})

test('WCP-3 the restore form, the editor and the file panel apply the same grammar', () => {
  const form = read(view('BackupRestoreForm.vue'))
  const editor = read(view('ComposeEditorModal.vue'))
  const create = read(view('ComposeCreateForm.vue'))
  const panel = read(view('ComposeFilePanel.vue'))

  assert.match(form, /import \{ COMPOSE_PROJECT_RE, COMPOSE_PROJECT_RULE \} from '\.\.\/composeDraft'/)
  assert.match(form, /if \(!COMPOSE_PROJECT_RE\.test\(value\)\)/)
  assert.match(form, /const inheritedProblem = computed\(/)
  assert.match(form, /gateNameProblem/)
  // An old bundle's own name is a warning, and a blocker only when it would start.
  assert.match(form, /startAfter\.value \? inheritedProblem\.value : ''/)
  // The form keeps one rule set; the editing shells add the explanation only.
  assert.match(create, /composeDraftProblems\(current\.value, props\.defaultProjectDir\)/)
  assert.match(create, /以小写字母或数字开头/)
  assert.match(editor, /v-if="editing && problems\.project" class="hint error"/)
  assert.match(panel, /projectNameProblem\(props\.project\?\.name \?\? ''\)/)
  assert.match(panel, /!nameProblem\.value/)
})

test('WCP-4/CP-5 a discovered project gets no log request; member actions follow the shape', () => {
  const detail = read(view('ComposeDetail.vue'))
  const actions = read(view('ComposeActions.vue'))
  const api = read('src/api/docker.ts')

  // The agent answers 404 for a project without a panel file: never ask.
  assert.match(detail, /<UiButton v-if="project\.panel_managed" size="small" @click="emit\('logs'\)">日志<\/UiButton>/)
  assert.match(detail, /<ComposeLogPane\s+v-if="project\.panel_managed"/)
  assert.match(detail, /仅识别项目没有面板管理的 compose 文件/)
  // up/down are member actions: a discovered project with no member hides them;
  // a panel-managed one keeps them because the agent's up then applies the file.
  assert.match(actions, /const showMemberActions = computed\(/)
  assert.match(actions, /props\.project\.panel_managed \|\| props\.project\.containers_total > 0/)
  assert.match(actions, /v-if="showMemberActions"[\s\S]*?启动项目（up）/)
  assert.match(actions, /v-if="showMemberActions"[\s\S]*?停止项目（down）/)

  // CP-5: one route, two answer shapes. The up fallback answers the save shape
  // (services + started as a boolean); a member list keeps started as names.
  assert.match(api, /export type DockerComposeActionResult = DockerComposeResult \| DockerComposeSaveResult/)
  assert.match(api, /return v1<DockerComposeActionResult>\(/)
  assert.match(actions, /function appliedFile\(result: DockerComposeActionResult\): result is DockerComposeSaveResult/)
  assert.match(actions, /Array\.isArray\(\(result as DockerComposeSaveResult\)\.services\) && !Array\.isArray\(result\.started\)/)
  assert.match(actions, /已应用存储的编排文件并启动（\$\{result\.services\.length\} 个服务）/)
  assert.match(actions, /confirmKind\.value === 'down' && changed === 0/)
  assert.match(actions, /toast\.info\('没有需要停止的成员'\)/)
  // The gate says what really happens when there is no member to start.
  assert.match(actions, /props\.project\.panel_managed && props\.project\.containers_total === 0/)
})

test('WCP-5/HO-13 the browser outlasts the panel budget', () => {
  const api = read('src/api/docker.ts')
  const between = (from, to) => api.slice(api.indexOf(from), api.indexOf(to))

  // Panel: dockerctl.Timeout(compose.pull|rebuild) = 6m plus a 5s margin.
  const compose = api.match(/const COMPOSE_UPDATE_TIMEOUT_MS = (\d[\d_]*)/)
  assert.ok(compose, 'a compose update timeout must be defined next to the verbs')
  assert.ok(Number(compose[1].replace(/_/g, '')) >= 365_000)
  assert.match(between('export function pullComposeProject', 'export function rebuildComposeProject'), /COMPOSE_UPDATE_TIMEOUT_MS/)
  assert.match(between('export function rebuildComposeProject', 'export function restartComposeProject'), /COMPOSE_UPDATE_TIMEOUT_MS/)
  // Save/apply/up/down/remove keep the shared long budget (agent 2m, panel 2m05s).
  assert.match(between('export function saveCompose', 'export function applyCompose'), /LONG_TIMEOUT_MS/)

  // Host: uninstall panel 5m30s, mirror panel 150s.
  const uninstall = api.match(/const UNINSTALL_TIMEOUT_MS = (\d[\d_]*)/)
  assert.ok(Number(uninstall[1].replace(/_/g, '')) >= 370_000)
  const mirror = api.match(/const HOST_MIRROR_TIMEOUT_MS = (\d[\d_]*)/)
  assert.ok(Number(mirror[1].replace(/_/g, '')) >= 150_000)
  assert.match(between('export function updateDockerMirror', 'export function hostService'), /HOST_MIRROR_TIMEOUT_MS/)
})

test('WCP-7 the compose list status comes from the three counts', () => {
  const master = read(view('ComposeMasterList.vue'))
  assert.match(master, /function statusOf\(project: DockerComposeProject\)/)
  assert.match(master, /project\.containers_total === 0[\s\S]*?无容器/)
  assert.match(master, /project\.containers_running === 0[\s\S]*?已停止/)
  assert.match(master, /project\.containers_running < project\.containers_total[\s\S]*?部分停止/)
  // The row tag is Arco's own (UiTag + statusColor) since the StatusTag
  // migration; the three counts still decide its tone and its text.
  assert.match(master, /:color="statusColor\(statusOf\(project\)\.tone\)"/)
  assert.match(master, /\{\{ statusOf\(project\)\.text \}\}/)
  assert.doesNotMatch(master, /containers_stopped \? 'warning' : 'success'/)
})

test('WCP-8 a log pane never shows another project text or a stale answer', () => {
  for (const name of ['ComposeLogPane.vue', 'ComposeLogsModal.vue']) {
    const source = read(view(name))
    assert.match(source, /let requestId = 0/, name)
    assert.match(source, /if \(shownProject\.value !== project\)/, name)
    assert.match(source, /logs\.value = ''/, name)
    assert.match(source, /if \(id !== requestId\) return/, name)
  }
})

test('WCP-9 a dialog failure is reported once, inline', () => {
  for (const name of [
    'ComposeFilePanel.vue',
    'ComposeEditorModal.vue',
    'ComposeRemoveModal.vue',
    'DockerHostPanel.vue',
    'DockerMirrorSettings.vue',
    'DockerUninstallCard.vue',
    'DockerNetworksTab.vue',
    'DockerVolumesTab.vue',
  ]) {
    assert.doesNotMatch(read(view(name)), /toast\.error/, name)
  }
  // Row actions with no dialog keep their toast.
  const actions = read(view('ComposeActions.vue'))
  assert.doesNotMatch(actions, /toast\.error\(`Compose 操作失败/)
  assert.match(actions, /toast\.error\(`重启失败/)
  // The uninstall plan's own failure text stays inside the dialog's result block.
  const uninstall = read(view('DockerUninstallCard.vue'))
  assert.match(uninstall, /if \(!result\.value\.failed\) toast\.success\('Docker Engine 已卸载'\)/)
  assert.match(uninstall, /停止全部容器（不删除容器本身）/)
  assert.doesNotMatch(uninstall, /停止并删除全部容器/)
})

test('WCP-10/12/13/14/15 small copy, wiring and accessibility fixes', () => {
  const networks = read(view('DockerNetworksTab.vue'))
  const settings = read(view('DockerSettingsTab.vue'))
  const templates = read('src/views/docker/composeTemplates.ts')
  const editor = read(view('ComposeEditorModal.vue'))
  const pane = read(view('ComposeLogPane.vue'))
  const logs = read(view('ComposeLogsModal.vue'))
  const imports = read(view('BackupImportModal.vue'))

  // WCP-10: an empty network list offers the action that fills it.
  assert.match(networks, /:cta="search\.trim\(\) \? '清除搜索' : '创建网络'"/)
  assert.match(networks, /search\.trim\(\) \? clearSearch\(\) : openCreate\(\)/)
  // WCP-12: the stop/restart gate names the containers it would interrupt.
  assert.match(settings, /:running-containers="host\?\.containers_running \?\? 0"/)
  // WCP-13: the template says which directory it really mounts.
  assert.doesNotMatch(templates, /面板 www 目录/)
  assert.match(templates, /项目目录下的 \.\/www/)
  // WCP-14: Esc, the mask and 取消 all ask before dropping unsaved YAML.
  assert.match(editor, /const dirty = computed\(/)
  assert.match(editor, /function requestClose\(\)/)
  assert.match(editor, /@cancel="requestClose"/)
  assert.match(editor, /<UiTypedConfirm\s+v-model:visible="discardOpen"/)
  // WCP-15: scrollable log panes are keyboard stops, progress is announced.
  assert.match(pane, /<pre v-else tabindex="0" class="console">/)
  assert.match(logs, /<pre tabindex="0" class="logs">/)
  assert.match(imports, /aria-live="polite"/)
})

test('port overrides and the restore gate stay a pure, testable rule set', async () => {
  const mod = await loadBackupOptions()

  const rows = mod.portConflictRows([PORT_CONFLICT])
  assert.equal(rows.length, 1)
  assert.equal(rows[0].old, '8090')
  assert.deepEqual(rows[0].occupied, [8090])

  // No value yet: the gate says what is missing and sends no override.
  const empty = mod.planPortOverrides({ rows, drafts: {} })
  assert.deepEqual(empty.overrides, [])
  assert.deepEqual(empty.missing, [rows[0].key])

  // A usable value becomes exactly one override; a wrong length is refused.
  const good = mod.planPortOverrides({ rows, drafts: { [rows[0].key]: '18090' } })
  assert.deepEqual(good.overrides, [
    { old: '8090', new: '18090', file: 'compose.yaml', service: 'web' },
  ])
  const range = mod.planPortOverrides({ rows, drafts: { [rows[0].key]: '18090-18092' } })
  assert.match(range.errors[rows[0].key], /长度必须一致/)

  // A port the bundle already publishes is refused before the node is asked.
  const clash = mod.planPortOverrides({
    rows,
    drafts: { [rows[0].key]: '18090' },
    published: [{ ...MAPPING, port: 18090, raw: '0.0.0.0:18090:80/tcp', service: 'db' }],
  })
  assert.match(clash.errors[rows[0].key], /与备份包中已发布的端口冲突/)

  // The gate blocks while a port conflict is unresolved and opens once it is.
  const blocked = mod.restoreBlockers({
    conflicts: [PORT_CONFLICT],
    rows,
    drafts: {},
    project: 'demo',
    volumePolicy: 'reject',
  })
  assert.ok(blocked.length > 0)
  const open = mod.restoreBlockers({
    conflicts: [PORT_CONFLICT],
    rows,
    drafts: { [rows[0].key]: '18090' },
    project: 'demo',
    volumePolicy: 'reject',
  })
  assert.deepEqual(open, [])

  // A bind conflict is host-side work and always blocks.
  const bind = mod.restoreBlockers({
    conflicts: [{ kind: 'bind', name: './data', detail: '已存在' }],
    rows: [],
    drafts: {},
    project: 'demo',
    volumePolicy: 'reject',
  })
  assert.match(bind.join(''), /bind/)

  // Ownership: an empty field is absent, 0 is a real owner.
  const owners = mod.ownershipPayload({
    global: { uid: '0', gid: '' },
    binds: { './data': { uid: '', gid: '1000' } },
    volumes: { demo_dbdata: { uid: '', gid: '' } },
  })
  assert.equal(owners.uid, 0)
  assert.equal('gid' in owners, false)
  assert.deepEqual(owners.bind_ownership, [{ name: './data', gid: 1000 }])
  assert.equal('volume_ownership' in owners, false)
  assert.deepEqual(owners.errors, [])
})
