// Source-level contract checks for the Docker page. The backend contracts are
// fixed; these tests keep the UI from drifting to a different verb, path or
// confirmation rule. Real Docker daemon coverage remains a Linux E2E item.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('docker API matches every backend route and query', () => {
  const api = read('src/api/docker.ts')

  assert.match(api, /v1<DockerRuntimeStatus>\('\/api\/v1\/docker\/status'/)
  assert.match(api, /new URLSearchParams\(\{ all: all \? '1' : '0' \}\)/)
  assert.match(api, /\/api\/v1\/containers\?\$\{query\.toString\(\)\}/)
  assert.match(api, /\/api\/v1\/containers\/\$\{encodeURIComponent\(id\)\}/)
  assert.match(api, /\/api\/v1\/containers\/\$\{encodeURIComponent\(id\)\}\/\$\{action\}/)
  assert.match(api, /\/api\/v1\/containers\/\$\{encodeURIComponent\(id\)\}\/logs\?\$\{query\.toString\(\)\}/)
  assert.match(api, /\/api\/v1\/containers\/\$\{encodeURIComponent\(id\)\}\/stats/)
  assert.match(api, /\/api\/v1\/images\$\{queryFilter\(options\)\}/)
  assert.match(api, /'\/api\/v1\/images\/pull'/)
  assert.match(api, /JSON\.stringify\(\{ reference \}\)/)
  assert.match(api, /\/api\/v1\/images\/\$\{encodeURIComponent\(target\)\}\?\$\{query\.toString\(\)\}/)
  assert.match(api, /\/api\/v1\/images\/prune\?\$\{query\.toString\(\)\}/)
  assert.match(api, /new URLSearchParams\(\{ confirm: 'prune'/)
  assert.match(api, /\/api\/v1\/networks\$\{queryFilter\(options\)\}/)
  assert.match(api, /\/api\/v1\/volumes\$\{queryFilter\(options\)\}/)
  // Create is on the v1 collection; the container terminal borrows the
  // terminal module; image verbs stay legacy; the compose subset, its member
  // start/stop and the project removal are /api/v1/compose.
  assert.match(api, /v1<DockerCreateResult>\(\s*'\/api\/v1\/containers'/)
  assert.match(api, /'\/api\/v1\/terminal\/tickets'/)
  assert.doesNotMatch(api, /\/api\/docker\/containers\/[^`\n]*\/terminal/)
  assert.match(api, /v1<DockerImageTagResult>\(\s*'\/api\/v1\/images\/tag'/)
  assert.match(api, /v1<DockerPushProgress>\(\s*'\/api\/v1\/images\/push'/)
  assert.match(api, /\/api\/docker\/images\/build\?/)
  assert.match(api, /v1<DockerComposeList>\('\/api\/v1\/compose'/)
  assert.match(api, /\/api\/v1\/compose\/\$\{encodeURIComponent\(project\)\}\/file/)
  assert.match(api, /const body: Record<string, unknown> = \{ yaml, up, env \}/)
  assert.match(api, /body\.project_dir = opts\.projectDir/)
  assert.match(api, /getDockerComposeStorage[\s\S]*?\/api\/v1\/compose\/storage/)
  assert.match(api, /\/api\/v1\/compose\/\$\{encodeURIComponent\(project\)\}\/apply/)
  // Member start/stop: start|up -> up, stop|down -> down, one v1 route.
  assert.match(api, /export type DockerComposeActionName = 'start' \| 'stop' \| 'up' \| 'down'/)
  assert.match(api, /const composeVerbs: Record<DockerComposeActionName, 'up' \| 'down'>/)
  assert.match(api, /\/api\/v1\/compose\/\$\{encodeURIComponent\(project\)\}\/\$\{verb\}\?\$\{query\.toString\(\)\}/)
  assert.doesNotMatch(api, /\/api\/docker\/compose\/\$\{encodeURIComponent\(project\)\}\/\$\{action\}/)
  // Removal is the project's own v1 DELETE, never the legacy module route.
  assert.match(
    api,
    /v1<DockerComposeRemoveResult>\(\s*`\/api\/v1\/compose\/\$\{encodeURIComponent\(project\)\}\?\$\{query\.toString\(\)\}`/,
  )
  assert.doesNotMatch(api, /`\/api\/docker\/compose\/\$\{encodeURIComponent\(project\)\}\?\$\{query\.toString\(\)\}`/)
  assert.match(api, /query\.set\('remove_volumes', '1'\)/)
  assert.match(api, /method: 'DELETE'/)

  assert.match(api, /method: 'POST'/)
  assert.match(api, /method: 'DELETE'/)
  assert.match(api, /query\.set\('force', '1'\)/)
  assert.match(api, /new URLSearchParams\(\{ confirm \}\)/)
  assert.match(api, /new URLSearchParams\(\{ tail: String\(tail\), timestamps: timestamps \? '1' : '0' \}\)/)
  assert.match(api, /export function containerLogsStreamUrl\(/)
  assert.match(api, /\/api\/v1\/containers\/\$\{encodeURIComponent\(id\)\}\/logs\/stream\?\$\{query\.toString\(\)\}/)
  assert.match(api, /timestamps: options\.timestamps \? '1' : '0'/)
  assert.match(api, /follow: options\.follow === false \? '0' : '1'/)
})

test('container terminal ticket uses the v1 terminal route and keeps its old shape', () => {
  const api = read('src/api/docker.ts')
  assert.match(
    api,
    /request<DockerTerminalTicket \| DockerTerminalTicketEnvelope>\(\s*'\/api\/v1\/terminal\/tickets'/,
  )
  assert.match(api, /JSON\.stringify\(\{ target: id, shell \}\)/)
  // The BFF flattens the envelope; the direct agent still answers {ok,data}.
  assert.match(api, /envelope\.data \?\?/)
  assert.match(api, /envelope\.error\?\.code \?\? 'terminal_ticket_failed'/)
  assert.match(
    api,
    /return \{\s*ticket: ticket\.ticket,\s*expires_in: ticket\.expires_in,\s*ws_path: ticket\.ws_path,\s*\}/,
  )
  // The legacy per-container ticket route is gone.
  assert.doesNotMatch(api, /\/api\/docker\/containers\/.*\/terminal/)

  // The modal already dials ticket.ws_path, so only the transport moved.
  const modal = read('src/views/docker/components/ContainerTerminalModal.vue')
  assert.match(modal, /containerTerminalTicket\(target\.id, shell\.value\)/)
  assert.doesNotMatch(modal, /terminal\/tickets|\/api\/docker\/containers/)
})

test('host provisioning posts the agent v1 install, never the panel route', () => {
  const api = read('src/api/docker.ts')

  assert.match(api, /v1<DockerHostStatus>\('\/api\/v1\/docker\/host'/)
  // The install is a destructive write: POST to the agent's v1 route, the
  // caller's confirm in the body, and the write timeout rather than the read
  // one. P9-3 lets the saved registry mirror ride along so the daemon's first
  // start already uses it; the confirm stays the fixed ASCII token.
  assert.match(api, /const body = mirror \? \{ confirm, \.\.\.mirrorRequestBody\(mirror\) \} : \{ confirm \}/)
  assert.match(
    api,
    /v1<DockerHostStatus>\(\s*'\/api\/v1\/docker\/host\/install',\s*\{ method: 'POST', body: JSON\.stringify\(body\) \},\s*WRITE_TIMEOUT_MS,?\s*\)/,
  )
  // The legacy panel host routes are gone, and so is the header's "still
  // legacy" claim.
  assert.doesNotMatch(api, /\/api\/docker\/install/)
  assert.doesNotMatch(api, /\/api\/docker\/host/)
  assert.doesNotMatch(api, /[Hh]ost provisioning is still legacy/)

  // The dialog keeps the operator's Chinese phrase as the typed gate, but the
  // wire carries the agent's ASCII token: the v1 route rejects anything else.
  const panel = read('src/views/docker/components/DockerHostPanel.vue')
  assert.match(panel, /const HOST_CONFIRM = '安装 Docker'/)
  assert.match(panel, /const HOST_INSTALL_CONFIRM = 'install'/)
  // The install plan writes the mirror between package install and service
  // start, so the saved registry mirror is part of the same call.
  assert.match(panel, /const installMirror = computed/)
  assert.match(
    panel,
    /registry_mirrors: mirrors, insecure_registries: insecure, proxy: value\.proxy/,
  )
  assert.match(panel, /await installDocker\(HOST_INSTALL_CONFIRM, installMirror\.value\)/)
  assert.doesNotMatch(panel, /installDocker\(HOST_CONFIRM\)/)

  // daemon.json nests the proxy under `proxy`; both host writes must flatten it
  // to the three fields dockerctl validates, or the agent's decoder drops it.
  assert.match(api, /function mirrorRequestBody\(cfg: DockerMirrorConfig\)/)
  assert.match(api, /const \{ proxy, \.\.\.rest \} = cfg/)
  assert.match(api, /http_proxy: proxy\.http_proxy/)
  assert.match(api, /https_proxy: proxy\.https_proxy/)
  assert.match(api, /no_proxy: proxy\.no_proxy/)
  assert.match(api, /JSON\.stringify\(mirrorRequestBody\(cfg\)\)/)
  assert.doesNotMatch(api, /JSON\.stringify\(cfg\)/)
})

test('host mirror writes flatten the daemon.json proxy onto the wire', async () => {
  const api = read('src/api/docker.ts')
  const source = api.replace(/import\s*\{[^}]*\}\s*from\s*'\.\.\/api'/, '')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m)

  const calls = []
  globalThis.__dockerHostCalls = calls
  const stub = `export class ApiError extends Error {
  constructor(status, code, message) {
    super(message)
    this.status = status
    this.code = code
  }
}
export function notifyUnauthorized() {}
export function request(path, init) {
  globalThis.__dockerHostCalls.push({ path, init })
  return Promise.resolve({ ok: true, data: { restarted: false, restart_skipped: true } })
}
`
  const url = `data:text/javascript;base64,${Buffer.from(stub + outputText).toString('base64')}`
  const mod = await import(url)

  await mod.updateDockerMirror({
    registry_mirrors: ['https://mirror.example'],
    insecure_registries: ['reg:5000'],
    proxy: {
      http_proxy: 'http://proxy.example:3128',
      https_proxy: '',
      no_proxy: 'localhost,10.0.0.0/8',
    },
  })
  assert.equal(calls[0].path, '/api/v1/docker/host/mirror')
  assert.equal(calls[0].init.method, 'PUT')
  const mirrorBody = JSON.parse(calls[0].init.body)
  assert.deepEqual(mirrorBody, {
    registry_mirrors: ['https://mirror.example'],
    insecure_registries: ['reg:5000'],
    http_proxy: 'http://proxy.example:3128',
    no_proxy: 'localhost,10.0.0.0/8',
  })

  // The install-time mirror uses the same flat shape beside its confirm; the
  // agent's decoder would drop a nested `proxy` object.
  await mod.installDocker('install', {
    registry_mirrors: ['https://mirror.example'],
    insecure_registries: [],
    proxy: { https_proxy: 'http://proxy.example:8443' },
  })
  assert.equal(calls[1].path, '/api/v1/docker/host/install')
  assert.deepEqual(JSON.parse(calls[1].init.body), {
    confirm: 'install',
    registry_mirrors: ['https://mirror.example'],
    insecure_registries: [],
    https_proxy: 'http://proxy.example:8443',
  })

  delete globalThis.__dockerHostCalls
})

test('container create posts the closed spec to the v1 collection', () => {
  const api = read('src/api/docker.ts')
  assert.match(api, /export function createDockerContainer\(body: DockerCreateRequest\)/)
  assert.match(api, /export const createContainer = createDockerContainer/)
  assert.match(api, /v1<DockerCreateResult>\(\s*'\/api\/v1\/containers'/)
  assert.match(api, /method: 'POST', body: JSON\.stringify\(body\)/)
  assert.doesNotMatch(api, /'\/api\/docker\/containers'/)

  // The shell owns the call and the form keeps the closed field set; only the
  // component boundary moved in P11, so an operator sees no change.
  const dialog = read('src/views/docker/components/CreateContainerModal.vue')
  const form = read('src/views/docker/components/SingleContainerForm.vue')
  assert.match(dialog, /createContainer,/)
  assert.match(dialog, /await createContainer\(request\)/)
  for (const field of ['image', 'name', 'ports', 'env', 'binds', 'restart', 'cmd']) {
    assert.match(form, new RegExp(`\\b${field}:`))
  }
})

test('create modal mounts one mode at a time and previews both storage roots', () => {
  const shell = read('src/views/docker/components/CreateContainerModal.vue')
  const entry = read('src/views/docker/components/DockerCreateEntry.vue')
  const single = read('src/views/docker/components/SingleContainerForm.vue')

  // The toolbar entry is only a trigger: the dialog owns the two forms.
  assert.match(entry, /CreateContainerModal/)
  assert.doesNotMatch(entry, /createContainer\(/)
  // One entry == one modal; the old inline create form is gone.
  assert.equal((entry.match(/<CreateContainerModal/g) ?? []).length, 1)
  assert.doesNotMatch(entry, /<UiModal/)
  // initialImage still seeds the single form (image table rows pass their
  // reference); the containers tab keeps its plain trigger and one modal.
  assert.match(entry, /:initial-image="initialImage"/)
  const containersTab = read('src/views/docker/components/DockerContainersTab.vue')
  const imagesTab = read('src/views/docker/components/DockerImagesTab.vue')
  const onlineTab = read('src/views/docker/components/DockerOnlineImagesTab.vue')
  assert.match(containersTab, /<DockerCreateEntry @created=/)
  assert.match(imagesTab, /:initial-image="imageReference\(record\)"/)
  assert.match(onlineTab, /:initial-image="record\.pull"/)

  // One active mode. The pair is v-if / v-else inside the right column, so the
  // two forms are never siblings and never both in the DOM.
  assert.match(shell, /<SingleContainerForm\s+v-if="mode === 'single'"/)
  assert.match(shell, /<ComposeCreateForm\s+v-else/)
  assert.match(shell, /<section class="mode-body">/)
  assert.ok(
    shell.indexOf('class="mode-body"') < shell.indexOf('<SingleContainerForm'),
    'both forms must live in the single right-hand body',
  )

  // P11 D1/D3 defaults are shown before a name/project exists.
  assert.match(shell, /const BINDS_ROOT = '\/opt\/saopanel\/docker\/binds'/)
  assert.match(shell, /const COMPOSE_ROOT = '\/opt\/saopanel\/docker\/compose'/)
  assert.match(shell, /singleDraft\.name\.trim\(\) \|\| '<container>'/)
  assert.match(shell, /const resolvedComposeProject = computed\(\(\) => resolveComposeProjectName\(composeDraft\)\)/)
  assert.match(shell, /resolvedComposeProject\.value \|\| '<project>'/)
  assert.match(shell, /默认数据根/)
  assert.match(shell, /默认项目目录/)
  // The installed roots are read from the agent; the plan constants are only
  // the pre-fetch fallback, and a closed dialog mounts no form at all.
  assert.match(shell, /getDockerComposeStorage/)
  assert.match(shell, /bindRootBase\.value = storage\.bind_root/)
  assert.match(shell, /:unmount-on-close="true"/)

  // Compose keeps its two verbs and sends project_dir/pull only through the API.
  assert.match(shell, /@click="submitCompose\(false\)"/)
  assert.match(shell, /@click="submitCompose\(true\)"/)
  assert.match(shell, /saveCompose\(project, composeDraft\.yaml, up, composeDraft\.env, opts\)/)
  assert.match(shell, /if \(projectDir && projectDir !== defaultDir\) opts\.projectDir = projectDir/)
  assert.match(shell, /if \(up && composeDraft\.pull\) opts\.pull = true/)

  // A reactive const is never the target of v-model: both directions copy the
  // child draft into the shell's single object instead of reassigning it.
  assert.match(shell, /:draft="composeDraft"/)
  assert.match(shell, /@update:draft="applyCompose"/)
  assert.match(shell, /:model-value="singleDraft"/)
  assert.match(shell, /@update:model-value="applySingle"/)
  assert.doesNotMatch(shell, /v-model:draft="composeDraft"/)

  // Mobile degrades to one stacked column but still renders only one form.
  assert.match(shell, /@media \(max-width: 760px\)/)
  assert.match(shell, /grid-template-columns: minmax\(0, 1fr\)/)

  // Single-container form: optional bind_root, absolute-path guard and a
  // relative-bind preview resolved under that root.
  assert.match(single, /label="数据根目录"/)
  assert.match(single, /bind_root: draft\.value\.bindRoot\.trim\(\) \|\| undefined/)
  assert.match(single, /const forbiddenRoots = \['\/var\/run', '\/proc', '\/sys', '\/dev'\]/)
  assert.match(single, /数据根目录必须是绝对路径/)
  assert.match(single, /const effectiveBindRoot = computed\(/)
  assert.match(single, /resolved: `\$\{effectiveBindRoot\.value\}\/\$\{relative\}`/)
  assert.match(single, /不填挂载时不会创建任何默认挂载/)
  assert.match(single, /仅用于相对挂载的宿主目录/)
  assert.match(shell, /:default-bind-root="defaultBindRoot"/)
})

test('image tagging posts the source and target to the v1 route', () => {
  const api = read('src/api/docker.ts')
  assert.match(api, /export function tagDockerImage\(/)
  assert.match(api, /v1<DockerImageTagResult>\(\s*'\/api\/v1\/images\/tag'/)
  assert.match(api, /body: JSON\.stringify\(\{ source, target \}\)/)
  assert.match(api, /export const tagImage = tagDockerImage/)
  assert.doesNotMatch(api, /'\/api\/docker\/images\/tag'/)

  // The row menu keeps its original import name; only the transport moved.
  const rows = read('src/views/docker/components/ImageRowMenu.vue')
  assert.match(rows, /tagImage,/)
  assert.match(rows, /await tagImage\(reference\.value, tagTarget\.value\.trim\(\)\)/)
})

test('image push start/status/cancel use the v1 triple and keep the row-menu names', () => {
  const api = read('src/api/docker.ts')
  const dockerApi = api

  assert.match(api, /export function pushDockerImage\(/)
  assert.match(api, /v1<DockerPushProgress>\(\s*'\/api\/v1\/images\/push'/)
  // P10 T3: a saved registry sends only its id; temporary credentials keep the
  // historical body.
  assert.match(dockerApi, /registry_id: registryId/)
  assert.match(api, /\{ reference, username, password \}/)
  assert.match(api, /export const pushImage = pushDockerImage/)
  assert.match(api, /export function getDockerPushStatus\(\): Promise<DockerPushProgress>/)
  assert.match(api, /v1<DockerPushProgress>\('\/api\/v1\/images\/push\/status'/)
  assert.match(api, /export const getPushStatus = getDockerPushStatus/)
  assert.match(api, /export function cancelDockerPush\(\): Promise<DockerPushProgress>/)
  assert.match(api, /v1<DockerPushProgress>\(\s*'\/api\/v1\/images\/push\/cancel'/)
  assert.match(api, /export const cancelPush = cancelDockerPush/)
  assert.doesNotMatch(api, /\/api\/docker\/images\/push/)

  // The push dialog moved to ImagePushModal in P10 T3, which also owns the
  // saved-registry selector; only the transport moved to the agent's v1 triple.
  const push = read('src/views/docker/components/ImagePushModal.vue')
  assert.match(push, /pushImage,/)
  assert.match(push, /getPushStatus,/)
  assert.match(push, /cancelPush,/)
  assert.match(push, /await pushImage\(/)
  assert.match(push, /await getPushStatus\(\)/)
  assert.match(push, /await cancelPush\(\)/)
  const rows = read('src/views/docker/components/ImageRowMenu.vue')
  assert.match(rows, /ImagePushModal/)
})

test('image pull start/status/cancel use the v1 triple and keep the old names', () => {
  const api = read('src/api/docker.ts')

  assert.match(api, /export function startDockerPull\(/)
  assert.match(api, /v1<DockerPullProgress>\(\s*'\/api\/v1\/images\/pull\/start'/)
  assert.match(api, /JSON\.stringify\(\{ reference \}\)/)
  assert.match(api, /export function getDockerPullStatus\(\): Promise<DockerPullProgress>/)
  assert.match(api, /v1<DockerPullProgress>\('\/api\/v1\/images\/pull\/status'/)
  assert.match(api, /export function cancelDockerPull\(\): Promise<DockerPullProgress>/)
  assert.match(api, /v1<DockerPullProgress>\(\s*'\/api\/v1\/images\/pull\/cancel'/)
  assert.match(api, /export const startImagePull = startDockerPull/)
  assert.match(api, /export const getImagePullStatus = getDockerPullStatus/)
  assert.match(api, /export const cancelImagePull = cancelDockerPull/)
  assert.doesNotMatch(api, /\/api\/docker\/images\/pull/)

  // The pull composable keeps its original imports and calls; only the
  // transport moved to the agent's v1 triple.
  const pull = read('src/views/docker/useImagePull.ts')
  assert.match(pull, /startImagePull,/)
  assert.match(pull, /getImagePullStatus,/)
  assert.match(pull, /cancelImagePull,/)
  assert.match(pull, /await startImagePull\(reference\)/)
  assert.match(pull, /await getImagePullStatus\(\)/)
  assert.match(pull, /await cancelImagePull\(\)/)
})

test('image save and export use the v1 routes and keep the local path private', () => {
  const api = read('src/api/docker.ts')

  assert.match(api, /export function saveDockerImage\(/)
  assert.match(api, /v1<DockerImageSaveResult>\(\s*'\/api\/v1\/images\/save'/)
  assert.match(api, /body: JSON\.stringify\(\{ reference \}\)/)
  assert.match(api, /export const saveImage = saveDockerImage/)
  assert.doesNotMatch(api, /'\/api\/docker\/images\/save'/)

  assert.match(api, /export function dockerImageExportURL\(name: string\): string/)
  assert.match(api, /`\/api\/v1\/images\/exports\/\$\{encodeURIComponent\(name\)\}\/download`/)
  assert.match(api, /export const imageExportUrl = dockerImageExportURL/)
  assert.doesNotMatch(api, /\/api\/docker\/images\/export\?name=/)
  // The agent's answer deliberately carries no local Path.
  assert.doesNotMatch(api, /export interface DockerImageSaveResult \{[^}]*\bpath:/)

  // The row menu keeps its original imports; only the transport moved.
  const rows = read('src/views/docker/components/ImageRowMenu.vue')
  assert.match(rows, /saveImage,/)
  assert.match(rows, /imageExportUrl,/)
  assert.match(rows, /link\.href = imageExportUrl\(out\.name\)/)
})

test('container removal repeats the typed name in path and confirm', () => {
  const api = read('src/api/docker.ts')
  // The agent rejects a removal whose path target and ?confirm= differ, and
  // Docker accepts the container name as that target. The typed name must be
  // both, not just the visible confirmation field.
  assert.match(api, /const target = confirm\.trim\(\) \|\| id/)
  assert.match(api, /new URLSearchParams\(\{ confirm: target \}\)/)
  assert.match(
    api,
    /`\/api\/v1\/containers\/\$\{encodeURIComponent\(target\)\}\?\$\{query\.toString\(\)\}`/,
  )
  assert.match(api, /if \(force\) query\.set\('force', '1'\)/)
  assert.doesNotMatch(api, /containers\/\$\{encodeURIComponent\(id\)\}\?\$\{query\.toString\(\)\}/)
})

test('network and volume create/remove use the v1 write routes', () => {
  const api = read('src/api/docker.ts')
  assert.match(api, /v1<DockerVolume>\(\s*'\/api\/v1\/volumes'/)
  assert.match(
    api,
    /v1<DockerVolumeRemoveResult>\(\s*`\/api\/v1\/volumes\/\$\{encodeURIComponent\(name\)\}\?\$\{query\.toString\(\)\}`/,
  )
  assert.match(api, /v1<DockerNetworkCreateResult>\(\s*'\/api\/v1\/networks'/)
  assert.match(
    api,
    /v1<DockerNetworkRemoveResult>\(\s*`\/api\/v1\/networks\/\$\{encodeURIComponent\(id\)\}\?\$\{query\.toString\(\)\}`/,
  )
  assert.doesNotMatch(api, /\/api\/docker\/volumes/)
  assert.doesNotMatch(api, /\/api\/docker\/networks/)

  const networks = read('src/views/docker/components/DockerNetworksTab.vue')
  assert.match(networks, /createNetwork\(name, 'bridge'\)/)
  assert.match(networks, /removeNetwork\(target\.id, typedValue\)/)

  const volumes = read('src/views/docker/components/DockerVolumesTab.vue')
  assert.match(volumes, /createVolume\(name\)/)
  assert.match(volumes, /removeVolume\(target\.name, typedValue, force\)/)
})

test('permission_denied names the container allowlist and never hides the daemon message', async () => {
  const api = read('src/api/docker.ts')
  assert.match(api, /permission_denied:/)
  assert.match(api, /docker\.allowed_containers/)
  assert.match(api, /写操作\/日志\/资源已拒绝/)
  assert.match(api, /export function isDockerPermissionDenied/)

  const source = api.replace(/import\s*\{[^}]*\}\s*from\s*'\.\.\/api'/, '')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m)
  const stub = `export class ApiError extends Error {
  constructor(status, code, message) {
    super(message)
    this.status = status
    this.code = code
  }
}
export function request() { throw new Error('not used') }
`
  const url = `data:text/javascript;base64,${Buffer.from(stub + outputText).toString('base64')}`
  const mod = await import(url)
  const error = new mod.ApiError(403, 'permission_denied', 'container not allowed')
  const text = mod.describeDockerError(error)
  assert.match(text, /docker\.allowed_containers/)
  assert.match(text, /container not allowed/)
  assert.equal(mod.isDockerPermissionDenied(error), true)
})

test('typed confirmation is required and forwarded to every destructive API', () => {
  const confirm = read('src/views/docker/components/DockerConfirmModal.vue')
  assert.match(confirm, /const expected = computed\(\(\) => props\.expected\.trim\(\)\)/)
  assert.match(confirm, /typed\.value\.trim\(\) === expected\.value/)
  assert.match(confirm, /:disabled="!ready"/)
  assert.match(confirm, /:busy="busy"/)
  assert.doesNotMatch(confirm, /<label/)
  assert.match(confirm, /<template #footer>/)
  assert.match(
    confirm,
    /emit\('confirm', force\.value, typed\.value\.trim\(\), removeVolumes\.value\)/,
  )
  assert.match(confirm, /此操作不可撤销/)

  const containers = read('src/views/docker/components/DockerContainersTab.vue')
  assert.match(containers, /:expected="removeTarget\?\.name \?\? ''"/)
  assert.match(
    containers,
    /async function submitRemove\(force: boolean, typedValue: string, removeVolumes = false\)/,
  )
  assert.match(containers, /removeContainer\(target\.id, typedValue, force, removeVolumes\)/)
  assert.match(containers, /allow-volumes/)
  assert.match(containers, /:error="removeError"/)

  // The per-row removal dialog lives in ImageRowMenu, not the tab itself: it
  // repeats the reference in both the path and ?confirm= via one typed value.
  const rows = read('src/views/docker/components/ImageRowMenu.vue')
  const prune = read('src/views/docker/components/DockerPruneEntry.vue')
  const pruneMenu = read('src/views/docker/components/DockerPruneMenu.vue')
  // A multi-tag image lets the operator pick the tag, but the typed value must
  // still equal that exact reference (the first tag by default), and that same
  // string travels in both the path and ?confirm=.
  assert.match(rows, /removeTarget\.value = reference\.value/)
  assert.match(rows, /:expected="removeTarget"/)
  assert.match(rows, /typedValue\.trim\(\) !== target/)
  assert.match(rows, /removeDockerImage\(target, typedValue\.trim\(\), force\)/)
  // Prune confirmations now live in the shared bulk-cleanup entry, and its
  // trigger moved to the tab strip's cleanup menu.
  assert.match(prune, /expected="PRUNE"/)
  assert.match(prune, /await props\.prune\(all\)/)
  assert.match(pruneMenu, /:prune="pruneDockerImages"/)

  // The compose action row moved to ComposeActions in P10 T2, which owns the
  // typed confirmation for up/down and the two stack-replacing verbs.
  const composeActions = read('src/views/docker/components/ComposeActions.vue')
  assert.match(composeActions, /:expected="project\.name"/)
  assert.match(composeActions, /composeAction\(props\.project\.name, kind, props\.project\.name\)/)
  assert.match(composeActions, /rebuildComposeProject\(props\.project\.name, typed\)/)
  // up/down/restart are ordinary actions: lightweight popconfirms, not the
  // typed gate; the wire still carries the project as its confirm token.
  assert.match(composeActions, /<UiPopconfirm[\s\S]*?启动项目（up）/)
  assert.match(composeActions, /<UiPopconfirm[\s\S]*?停止项目（down）/)
  assert.match(composeActions, /<UiPopconfirm[\s\S]*?重启/)
})

test('compose start/stop maps to the v1 up/down verbs and rejects anything else', async () => {
  const api = read('src/api/docker.ts')
  const source = api.replace(/import\s*\{[^}]*\}\s*from\s*'\.\.\/api'/, '')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m)

  const calls = []
  globalThis.__composeCalls = calls
  const stub = `export class ApiError extends Error {
  constructor(status, code, message) {
    super(message)
    this.status = status
    this.code = code
  }
}
export function request(path, init) {
  globalThis.__composeCalls.push({ path, init })
  return Promise.resolve({ ok: true, data: { project: 'shop', action: 'compose' } })
}
`
  const url = `data:text/javascript;base64,${Buffer.from(stub + outputText).toString('base64')}`
  const mod = await import(url)

  for (const [action, verb] of [
    ['start', 'up'],
    ['stop', 'down'],
    ['up', 'up'],
    ['down', 'down'],
  ]) {
    calls.length = 0
    const out = await mod.composeAction('shop', action, 'shop')
    assert.equal(out.project, 'shop')
    assert.deepEqual(calls.map((call) => call.path), [
      `/api/v1/compose/shop/${verb}?confirm=shop`,
    ])
    assert.equal(calls[0].init.method, 'POST')
  }

  // Anything else must fail before a request is made.
  calls.length = 0
  await assert.rejects(
    () => mod.composeAction('shop', 'restart', 'shop'),
    /不支持的 Compose 操作/,
  )
  assert.deepEqual(calls, [])

  // Removal is the project's own v1 DELETE: the typed name and the volume
  // switch travel in the query the approval hash covers, and no body is sent.
  calls.length = 0
  await mod.removeCompose('shop', 'shop', true)
  assert.deepEqual(calls.map((call) => call.path), [
    '/api/v1/compose/shop?confirm=shop&remove_volumes=1',
  ])
  assert.equal(calls[0].init.method, 'DELETE')
  assert.equal(calls[0].init.body, undefined)

  calls.length = 0
  await mod.removeCompose('shop', 'shop')
  assert.deepEqual(calls.map((call) => call.path), ['/api/v1/compose/shop?confirm=shop'])
  assert.equal(calls[0].init.method, 'DELETE')
})

test('docker page has URL-backed tabs, status gates and disabled setup', () => {
  const page = read('src/views/docker/index.vue')
  const gate = read('src/views/docker/DockerPageGate.vue')
  const panels = read('src/views/docker/DockerTabPanels.vue')
  const tabs = read('src/views/docker/tabs.ts')
  const keys = [
    'overview',
    'containers',
    'online-images',
    'images',
    'networks',
    'volumes',
    'compose',
    'registries',
    'settings',
  ]
  for (const key of keys) {
    assert.match(tabs, new RegExp(`key: '${key}'`))
    assert.match(panels, new RegExp(`#tab-${key}`))
  }
  // T12 split: the shell keeps the status/tab state, the gate owns the three
  // refusal screens, and the panel component owns the nine tab templates.
  assert.match(page, /DOCKER_TAB_KEYS/)
  assert.match(page, /route\.query\.tab/)
  assert.match(page, /DockerPageGate/)
  assert.match(page, /DockerTabPanels/)
  assert.match(page, /main-content/)
  assert.match(page, /session\.user\?\.role === 'admin'/)
  assert.match(page, /async function loadStatus\(\) \{\s*if \(!isAdmin\.value[^{]*return/)
  assert.match(page, /if \(!admin\) \{[\s\S]*?return/)
  assert.match(page, /@network-count="onNetworksChanged"/)
  assert.match(page, /@mirrors-saved="onMirrorsSaved"/)
  assert.match(page, /<DockerHostPanel ref="hostPanel"/)
  assert.match(page, /<DockerAccessSettings/)

  assert.match(gate, /当前账号不会发起任何\s*Docker 请求/)
  assert.match(gate, /v-if="!status\.enabled"/)
  assert.match(gate, /Docker 管理默认关闭/)
  assert.match(gate, /panel\.yaml/)
  assert.match(gate, /SAOPANEL_DOCKER_ENABLED/)
  assert.match(gate, /SAOPANEL_DOCKER_SOCKET/)
  assert.match(gate, /SAOPANEL_DOCKER_ALLOW_ALL/)
  assert.match(gate, /v-else-if="!status\.available"/)
  assert.match(gate, /status\.reason_code/)
  assert.match(gate, /status\.reason/)

  assert.match(panels, /<UiPageTabs/)
  // The strip inherits the panel theme (default primary), not the 1Panel
  // reference's green accent.
  assert.doesNotMatch(panels, /accent="success"/)
  assert.doesNotMatch(page + gate + panels, /listContainers|listImages|listNetworks|listComposeProjects/)
})

test('docker overview is a dense resource workbench', () => {
  const overview = read('src/views/docker/components/DockerOverviewTab.vue')
  const containers = read('src/views/docker/components/DockerContainersTab.vue')
  const card = read('src/views/docker/components/ContainerCard.vue')

  assert.match(overview, /<section class="resource-section"/)
  // P10 T12: the six reference families, not the old containers/running/stopped set.
  for (const label of [
    '容器数量',
    '编排数量',
    '镜像数量',
    '网络数量',
    '存储卷数量',
    '镜像仓库数量',
  ]) {
    assert.match(overview, new RegExp(`label: '${label}'`))
  }
  assert.match(overview, /占用空间/)
  assert.match(overview, /getDockerHost/)
  assert.match(overview, /listDockerRegistries/)
  assert.match(overview, /grid-template-columns: repeat\(6, minmax\(0, 1fr\)\)/)
  assert.match(overview, /overflow: hidden/)
  assert.match(containers, /repeat\(auto-fill, minmax\(250px, 1fr\)\)/)
  assert.match(card, /padding: var\(--sp-12\)/)

})

test('docker accents follow the global panel theme', () => {
  // P10: the Docker page must not keep the 1Panel reference's green accent.
  // Every non-semantic accent (tab strip, progress bars, port pills, selected
  // rows, card hovers) uses the global primary token so a panel theme switch
  // recolors it; status signals (running/healthy tags, the daemon pulse,
  // danger/warning) stay semantic.
  const accentFiles = [
    'DockerTabPanels.vue',
    'components/ContainerTable.vue',
    'components/ComposeMasterList.vue',
    'components/DockerOverviewTab.vue',
    'components/ComposeTemplateGallery.vue',
  ]
  for (const file of accentFiles) {
    const source = read(`src/views/docker/${file}`)
    assert.doesNotMatch(source, /--success-6/, `${file} keeps a green accent`)
    assert.doesNotMatch(source, /accent="success"/, `${file} overrides the tab accent`)
  }
  // The pulse is the one legitimate green: it mirrors the daemon state.
  const bar = read('src/views/docker/components/DockerStatusBar.vue')
  assert.match(bar, /\.pulse\.on \{\s*background: rgb\(var\(--success-6\)\);/)
  assert.match(bar, /:color="statusColor\(state\.color === 'green' \? 'success'/)
})

test('container table and card put every action behind one dropdown trigger', () => {
  const table = read('src/views/docker/components/ContainerTable.vue')
  const card = read('src/views/docker/components/ContainerCard.vue')

  assert.match(table, /mobileColumns/)
  assert.match(table, /title: '容器'[\s\S]*?title: '状态'[\s\S]*?title: '操作'/)
  assert.match(table, /scrollX/)
  // One trigger on both breakpoints; the old 管理/停止/启动/日志/更多 buttons are gone.
  assert.equal((table.match(/<RowActions/g) ?? []).length, 1)
  assert.equal((card.match(/<RowActions/g) ?? []).length, 1)
  for (const source of [table, card]) {
    assert.match(source, /:max-visible="0"/)
    assert.match(source, /trigger-text="操作"/)
    assert.match(source, /menu-label="容器操作"/)
    assert.match(source, /@action="onAction\((record|container), \$event\)"/)
    assert.doesNotMatch(source, /<UiButton/)
  }
  assert.doesNotMatch(table, /管理/)
  assert.doesNotMatch(table, /emit\('(logs|more|lifecycle|inspect)'/)
  assert.doesNotMatch(card, /emit\('(logs|more|lifecycle|inspect)'/)
})

test('container menu lists every action once and the tab routes it', () => {
  const table = read('src/views/docker/components/ContainerTable.vue')
  const card = read('src/views/docker/components/ContainerCard.vue')
  const labels = ['查看详情', '查看日志', '资源占用', '启动', '停止', '重启', '重命名', '容器终端', '删除']

  for (const source of [table, card]) {
    for (const label of labels) {
      assert.equal(
        (source.match(new RegExp(`'${label}'`, 'g')) ?? []).length,
        1,
        `${label} appears exactly once in its action list`,
      )
    }
    assert.match(source, /container\.state === 'paused'/)
    assert.match(source, /disabled: locked \|\| container\.state !== 'running'/)
    assert.match(source, /容器未运行，无法打开终端/)
    assert.match(source, /dividerBefore: true/)
    assert.match(source, /label: '删除'[\s\S]*?danger: true/)
    assert.doesNotMatch(source, /allowlist|permission_denied/i)
  }

  const actions = read('src/views/docker/components/DockerContainersTab.vue')
  for (const key of ['inspect', 'logs', 'stats', 'rename', 'terminal', 'remove', 'start', 'stop', 'restart']) {
    assert.match(actions, new RegExp(`key === '${key}'`))
  }
  assert.match(actions, /void lifecycle\(container, key\)/)
  assert.match(actions, /<ContainerRenameModal/)
  assert.match(actions, /<ContainerTerminalModal/)
  assert.match(actions, /@action="onAction"/)
  assert.match(actions, /@renamed="onRenamed"/)
  assert.doesNotMatch(actions, /ContainerMoreModal|moreVisible|moreTarget/)

  for (const file of ['ContainerLogsModal.vue', 'ContainerStatsModal.vue']) {
    const modal = read(`src/views/docker/components/${file}`)
    assert.match(modal, /isDockerPermissionDenied/)
    assert.match(modal, /describeDockerError/)
    assert.match(modal, /容器不在白名单内/)
    assert.match(modal, /docker\.allowed_containers/)
    assert.match(modal, /写操作受 docker\.allowed_containers|限制。请管理员/)
  }

  // A failed row action reports once: the toast carries the container name, and
  // no second inline alert repeats the same message (web/README.md, messages).
  assert.doesNotMatch(actions, /actionError/)
  assert.match(
    actions,
    /toast\.error\(`操作容器失败：\$\{container\.name\}：\$\{describeDockerError\(e\)\}`\)/,
  )
})

test('docker status bar distinguishes disabled, unavailable and available', () => {
  const bar = read('src/views/docker/components/DockerStatusBar.vue')

  assert.match(
    bar,
    /if \(!props\.status\.enabled\) \{\s*return \{ label: '已关闭', color: 'gray', pulse: 'disabled' \}/,
  )
  assert.match(
    bar,
    /if \(!props\.status\.available\) \{\s*return \{ label: '不可用', color: 'red', pulse: 'off' \}/,
  )
  assert.match(bar, /return \{ label: '可用', color: 'green', pulse: 'on' \}/)
  assert.match(bar, /:class="state\.pulse"/)
  assert.match(bar, /\.pulse\.disabled \{\s*background: var\(--color-text-4\)/)
})

test('select widths use stable wrappers', () => {
  const containers = read('src/views/docker/components/DockerContainersTab.vue')
  assert.match(
    containers,
    /<div class="filter-field" role="group" aria-label="状态筛选">\s*<UiSelect v-model="stateFilter" :options="filterOptions" \/>/,
  )
  assert.match(
    containers,
    /\.filter-field \{\s*flex: 0 0 132px;\s*width: 132px;\s*max-width: 100%;/,
  )
  assert.match(
    containers,
    /@media \(max-width: 720px\) \{[\s\S]*?\.filter-field \{\s*flex: 1 1 100%;/,
  )
  assert.doesNotMatch(containers, /<UiSelect[^>]*class="filter"/)

  const logs = read('src/views/docker/components/ContainerLogsModal.vue')
  assert.match(
    logs,
    /<div class="tail-field">\s*<UiSelect v-model="tail" :options="tailOptions"[^>]*\/>/,
  )
  assert.match(
    logs,
    /\.tail-field \{\s*flex: 0 0 var\(--size-160\);\s*width: var\(--size-160\);\s*max-width: 100%;/,
  )
  assert.doesNotMatch(logs, /<UiSelect[^>]*class="tail"/)
})

test('ModuleView resolves the docker builtin component', () => {
  const view = read('src/views/ModuleView.vue')
  assert.match(view, /const DockerView = defineAsyncComponent\(\(\) => import\('\.\/docker\/index\.vue'\)\)/)
  assert.match(view, /<DockerView v-else-if="current\?\.component === 'docker'" \/>/)
})

test('container, image and network lists are searched; containers stay paged', () => {
  const api = read('src/api/docker.ts')
  assert.match(api, /export interface DockerListOptions/)
  assert.match(api, /query\.set\('query', q\)/)
  assert.match(api, /query\.set\('state', options\.state\)/)
  assert.match(api, /query\.set\('limit', String\(options\.limit\)\)/)
  assert.match(api, /query\.set\('offset', String\(options\.offset\)\)/)
  assert.match(api, /has_more: boolean/)
  assert.match(api, /total: number/)
  // The v1 image/network/volume lists accept query + limit/offset paging.
  assert.match(api, /function queryFilter\(options\?: DockerListOptions\)/)
  assert.match(api, /query\.set\('limit', String\(options\.limit\)\)/)
  assert.match(api, /query\.set\('offset', String\(options\.offset\)\)/)
  assert.match(api, /listDockerImages/)
  assert.match(api, /listDockerNetworks/)
  assert.match(api, /listDockerVolumes/)

  const containers = read('src/views/docker/components/DockerContainersTab.vue')
  assert.match(containers, /useContainerList\(\)/)
  assert.match(containers, /loadMore/)
  assert.match(containers, /搜索名称、镜像或 Compose/)
  assert.match(containers, /state: stateFilter/)
  assert.doesNotMatch(containers, /const filtered = computed\(\(\) => \{\s*const needle/)

  const images = read('src/views/docker/components/DockerImagesTab.vue')
  assert.match(images, /listDockerImages/)
  // The agent now pages these lists, so the footer control is live again.
  assert.match(images, /加载更多/)
  assert.match(images, /loadMore/)

  const networks = read('src/views/docker/components/DockerNetworksTab.vue')
  assert.match(networks, /listDockerNetworks/)
  assert.match(networks, /加载更多/)
  assert.match(networks, /loadMore/)

  const volumes = read('src/views/docker/components/DockerVolumesTab.vue')
  assert.match(volumes, /listDockerVolumes/)
  assert.match(volumes, /加载更多/)
  assert.match(volumes, /loadMore/)
})

test('managed containers show their app origin on the Docker page', () => {
  const api = read('src/api/docker.ts')
  assert.match(api, /managed: boolean/)
  assert.match(api, /app_id\?: string/)
  assert.match(api, /app_version\?: string/)

  const table = read('src/views/docker/components/ContainerTable.vue')
  assert.match(table, /v-if="record\.managed && !compact"/)
  assert.match(table, /record\.app_id/)

  const inspect = read('src/views/docker/components/ContainerInspectModal.vue')
  assert.match(inspect, /托管来源/)
  assert.match(inspect, /item\.managed/)
})

test('image build and load stream to the agent inbox and name only its path', () => {
  const api = read('src/api/docker.ts')
  // The archive transport is the agent's image upload triple, not a panel
  // multipart body. The panel never sees the bytes.
  assert.match(api, /\/api\/v1\/images\/uploads/)
  assert.match(api, /\/api\/v1\/images\/uploads\/\$\{encodeURIComponent\(init\.upload_id\)\}\/complete/)
  // The shared chunk transport takes the whole URL, so the image namespace is
  // still built here, once per chunk, from the same init id.
  assert.match(
    api,
    /`\/api\/v1\/images\/uploads\/\$\{encodeURIComponent\(init\.upload_id\)\}\/chunks\/\$\{index\}`/,
  )
  assert.match(api, /body: JSON\.stringify\(\{ kind, filename: file\.name, size: file\.size \}\)/)
  assert.match(api, /export type DockerImageUploadKind = 'build' \| 'load'/)
  assert.match(api, /export async function uploadImageArchive\(/)
  assert.doesNotMatch(api, /body: file,/)
  // build/load now carry metadata only: {path}, plus the unchanged query.
  assert.match(api, /JSON\.stringify\(\{ path \}\)/)
  assert.match(api, /\/api\/docker\/images\/load'/)
  assert.match(api, /\/api\/docker\/images\/build\?\$\{query\.toString\(\)\}/)

  const build = read('src/views/docker/components/ImageBuildEntry.vue')
  assert.match(build, /uploadImageArchive,/)
  assert.match(build, /await uploadImageArchive\(\s*'build',/)
  assert.match(build, /await buildImage\(\s*archive\.path,/)
  assert.match(build, /controller\?\.abort\(\)/)
  // Arco's progress `percent` is a 0–1 ratio (line.js: width = percent * 100%), so
  // the 0–100 upload percentage has to be converted before it is bound.
  assert.match(build, /:percent="[^"]*uploadPercent \/ 100[^"]*"/)
  assert.doesNotMatch(build, /buildImage\(file\.value/)

  const load = read('src/views/docker/components/ImageLoadEntry.vue')
  assert.match(load, /uploadImageArchive,/)
  assert.match(load, /await uploadImageArchive\(\s*'load',/)
  assert.match(load, /await loadImage\(archive\.path\)/)
  // Same 0–1 conversion as the build dialog above.
  assert.match(load, /:percent="[^"]*percent \/ 100[^"]*"/)
  assert.doesNotMatch(load, /loadImage\(file\)/)
})

test('bulk cleanup and compose save-only follow the locked wire contract', async () => {
  const api = read('src/api/docker.ts')
  const source = api.replace(/import\s*\{[^}]*\}\s*from\s*'\.\.\/api'/, '')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })

  const calls = []
  globalThis.__dockerBulkCalls = calls
  const stub = `export class ApiError extends Error {
  constructor(status, code, message) { super(message); this.status = status; this.code = code }
}
export function notifyUnauthorized() {}
export function request(path, init) {
  globalThis.__dockerBulkCalls.push({ path, init })
  return Promise.resolve({ ok: true, data: {
    deleted: [], space_reclaimed: 0, project: 'shop', path: 'x', bytes: 1, services: [],
  } })
}
`
  const url = `data:text/javascript;base64,${Buffer.from(stub + outputText).toString('base64')}`
  const mod = await import(url)

  await mod.pruneDockerContainers()
  await mod.pruneDockerVolumes()
  await mod.pruneDockerVolumes(true)
  await mod.pruneDockerNetworks()
  await mod.pruneDockerBuildCache()
  assert.deepEqual(calls.map((call) => call.path), [
    '/api/v1/containers/prune?confirm=prune',
    '/api/v1/volumes/prune?confirm=prune',
    '/api/v1/volumes/prune?confirm=prune&all=1',
    '/api/v1/networks/prune?confirm=prune',
    '/api/v1/build-cache/prune?confirm=prune',
  ])
  for (const call of calls) assert.equal(call.init.method, 'POST')

  // Save-only is one body flag on the existing PUT; omitted/true keeps the old
  // save-and-start behaviour for every other caller.
  calls.length = 0
  await mod.saveCompose('shop', 'services: {}', false)
  await mod.saveCompose('shop', 'services: {}')
  await mod.saveCompose('shop', 'services: {}', true)
  assert.equal(calls[0].path, '/api/v1/compose/shop')
  assert.equal(calls[0].init.method, 'PUT')
  assert.deepEqual(JSON.parse(calls[0].init.body), { yaml: 'services: {}', up: false, env: '' })
  assert.deepEqual(JSON.parse(calls[1].init.body), { yaml: 'services: {}', up: true, env: '' })
  assert.deepEqual(JSON.parse(calls[2].init.body), { yaml: 'services: {}', up: true, env: '' })

  // Image/network/volume lists now forward the same paging contract as
  // containers and can report a real has_more.
  calls.length = 0
  await mod.listDockerImages({ q: 'ng', limit: 50, offset: 100 })
  await mod.listDockerNetworks({ limit: 50, offset: 50 })
  await mod.listDockerVolumes({ q: 'data' })
  assert.deepEqual(calls.map((call) => call.path), [
    '/api/v1/images?query=ng&limit=50&offset=100',
    '/api/v1/networks?limit=50&offset=50',
    '/api/v1/volumes?query=data',
  ])

  delete globalThis.__dockerBulkCalls
})

test('compose editor blocks save after a failed read and never lies about start', () => {
  const editor = read('src/views/docker/components/ComposeEditorModal.vue')
  const form = read('src/views/docker/components/ComposeCreateForm.vue')
  assert.match(editor, /const loadFailed = ref\(false\)/)
  // P11: the modal keeps its save verbs, but the fields and their validation
  // live in ComposeCreateForm so the create shell reuses the same editor.
  assert.match(editor, /<ComposeCreateForm/)
  assert.match(editor, /@update:draft="draft = \$event"/)
  assert.match(editor, /const template = COMPOSE_TEMPLATES\.find/)
  assert.match(editor, /yaml: template\?\.yaml \?\? TEMPLATE/)
  assert.match(editor, /templateId\?: string/)
  assert.match(editor, /yaml: ''/)
  assert.match(editor, /!loadFailed\.value/)
  assert.match(
    editor,
    /await saveCompose\(\s*resolveComposeProjectName\(draft\.value\),\s*draft\.value\.yaml,\s*start,\s*draft\.value\.env,\s*opts,\s*\)/,
  )
  assert.match(editor, /const started = result\.started \?\? start/)
  assert.match(editor, /仅保存（不启动）/)
  assert.match(editor, /保存并启动（up -d）/)
  // The old copy promised a save-only state that the agent did not implement.
  assert.doesNotMatch(editor, /尚未启动/)
  assert.doesNotMatch(form, /<UiModal/)
  assert.doesNotMatch(form, /保存并启动（up -d）/)

  const api = read('src/api/docker.ts')
  assert.match(api, /started\?: boolean/)
  assert.match(api, /const body: Record<string, unknown> = \{ yaml, up, env \}/)

  const compose = read('src/views/docker/components/DockerComposeTab.vue')
  const detail = read('src/views/docker/components/ComposeDetail.vue')
  assert.match(compose, /applyCompose,/)
  assert.match(compose, /await applyCompose\(project\.name\)/)
  assert.match(detail, /应用文件（启动）/)
})

test('pull dialog retries after failure or cancel without a reload', () => {
  const pull = read('src/views/docker/useImagePull.ts')
  assert.match(pull, /async function resume\(\): Promise<boolean>/)
  assert.match(pull, /if \(!status\.running\) return false/)
  assert.match(pull, /return true/)

  const tab = read('src/views/docker/components/DockerImagesTab.vue')
  assert.match(tab, /const attached = await resumePull\(\)/)
  assert.match(tab, /if \(!attached\) resetPull\(\)/)
  assert.match(tab, /@retry="resetPull"/)

  const modal = read('src/views/docker/components/ImagePullModal.vue')
  assert.match(modal, /\(e: 'retry'\): void/)
  assert.match(modal, /emit\('retry'\)/)
  assert.match(modal, /重新拉取/)
  // The retry control belongs to the finished branch, not the live progress one.
  assert.match(modal, /v-if="running"[\s\S]*?v-else[\s\S]*?重新拉取/)
})

test('host install uses the mirror saved in Settings without a manual refresh', () => {
  const index = read('src/views/docker/index.vue')
  assert.match(index, /const savedMirror = ref<DockerMirrorConfig \| undefined>\(undefined\)/)
  assert.match(index, /function onMirrorsSaved\(config: DockerMirrorConfig\)/)
  assert.match(index, /savedMirror\.value = config/)
  assert.match(index, /void hostPanel\.value\?\.refresh\(\)/)
  assert.match(index, /:mirror-override="savedMirror"/)
  assert.match(index, /@mirrors-saved="onMirrorsSaved"/)

  const host = read('src/views/docker/components/DockerHostPanel.vue')
  assert.match(host, /defineProps<\{ mirrorOverride\?: DockerMirrorConfig \}>\(\)/)
  assert.match(host, /if \(props\.mirrorOverride\) return props\.mirrorOverride/)
  assert.match(host, /defineExpose\(\{ refresh: load \}\)/)
  assert.match(host, /await installDocker\(HOST_INSTALL_CONFIRM, installMirror\.value\)/)

  const settings = read('src/views/docker/components/DockerSettingsTab.vue')
  assert.match(settings, /\(e: 'mirrors-saved', config: DockerMirrorConfig\): void/)
  assert.match(settings, /emit\('mirrors-saved', config\)/)

  const mirror = read('src/views/docker/components/DockerMirrorSettings.vue')
  assert.match(mirror, /UiPopconfirm/)
  assert.doesNotMatch(mirror, /UiTypedConfirm/)
  assert.match(mirror, /emit\('saved', config\)/)
  assert.match(mirror, /保存会重启 Docker/)
  // A malformed daemon.json still disables the write instead of letting the
  // operator trigger a predictable failure.
  assert.match(mirror, /!props\.host\.daemon_config_error/)
})

test('network create/delete refreshes the badge and overview count', () => {
  const index = read('src/views/docker/index.vue')
  assert.match(index, /function onNetworksChanged\(total: number\)/)
  assert.match(index, /networkCount\.value = total/)
  const panels = read('src/views/docker/DockerTabPanels.vue')
  assert.match(index, /@network-count="onNetworksChanged"/)
  assert.match(index, /:network-count="networkCount"/)
  assert.match(panels, /@network-count="emit\('network-count', \$event\)"/)

  const networks = read('src/views/docker/components/DockerNetworksTab.vue')
  assert.match(networks, /const emit = defineEmits<\{ \(e: 'changed', total: number\): void \}>\(\)/)
  // Create, delete and prune all report the fresh total.
  assert.equal((networks.match(/emit\('changed', total\.value\)/g) || []).length, 3)

  const overview = read('src/views/docker/components/DockerOverviewTab.vue')
  assert.match(overview, /networkCount\?: number \| null/)
  assert.match(overview, /if \(typeof value === 'number'\) networkTotal\.value = value/)
})

test('running count comes from the status endpoint, not the loaded page', () => {
  const panels = read('src/views/docker/DockerTabPanels.vue')
  assert.match(panels, /:running-total="status\.containers_running"/)

  const tab = read('src/views/docker/components/DockerContainersTab.vue')
  // runningTotal still comes from the status endpoint; the tab also takes the
  // refreshToken the cleanup menu bumps, so the props literal is not pinned.
  assert.match(tab, /defineProps<\{[^}]*runningTotal\?: number[^}]*\}>\(\)/)
  assert.match(tab, /props\.runningTotal \?\? pageRunningCount\.value/)
  assert.match(tab, /props\.runningTotal === undefined \? '本页运行中' : '运行中'/)
})

test('row actions are disabled with a busy explanation', () => {
  const tab = read('src/views/docker/components/DockerContainersTab.vue')
  assert.match(tab, /const actionsLocked = computed\(\(\) => !!busyId\.value\)/)
  assert.match(tab, /toast\.info\(`正在操作 \$\{busyName\.value \|\| '其他容器'\}，请等待完成后再试`\)/)
  assert.match(tab, /:actions-locked="actionsLocked"/)
  assert.match(tab, /:busy-name="busyName"/)

  const table = read('src/views/docker/components/ContainerTable.vue')
  assert.match(table, /const locked = props\.actionsLocked === true/)
  assert.match(table, /正在操作 \$\{props\.busyName \|\| '其他容器'\}，请等待完成/)
  assert.match(table, /disabled: locked/)

  const card = read('src/views/docker/components/ContainerCard.vue')
  assert.match(card, /const locked = props\.actionsLocked === true/)
  assert.match(card, /正在操作 \$\{props\.busyName \|\| '其他容器'\}，请等待完成/)
  assert.match(card, /disabled: locked/)
})

test('bulk cleanup is wired to the new prune routes', () => {
  const entry = read('src/views/docker/components/DockerPruneEntry.vue')
  assert.match(entry, /expected="PRUNE"/)
  assert.match(entry, /const result = await props\.prune\(all\)/)
  assert.match(entry, /toast\.success\(pruneMessage\(props\.noun, result\)\)/)

  const menu = read('src/views/docker/components/DockerPruneMenu.vue')
  assert.match(menu, /:prune="pruneDockerContainers"/)
  assert.match(menu, /清理已停止/)
  // Docker prune cannot honour the name allowlist; the UI names the required
  // allow_all_containers switch beside the 403 reason.
  assert.match(menu, /permission-note=/)
  assert.match(menu, /allow_all_containers/)
  assert.match(entry, /isDockerPermissionDenied/)
  assert.match(entry, /props\.permissionNote/)

  assert.match(menu, /:prune="pruneDockerImages"/)
  assert.match(menu, /:prune="pruneDockerBuildCache"/)
  assert.match(menu, /清理构建缓存/)

  assert.match(menu, /:prune="pruneDockerNetworks"/)

  assert.match(menu, /:prune="pruneDockerVolumes"/)
  assert.match(menu, /allow-all/)
  assert.match(menu, /同时删除未使用的命名卷/)

  const api = read('src/api/docker.ts')
  assert.match(api, /postPrune\('\/api\/v1\/containers\/prune'\)/)
  assert.match(api, /postPrune\('\/api\/v1\/volumes\/prune', all\)/)
  assert.match(api, /postPrune\('\/api\/v1\/networks\/prune'\)/)
  assert.match(api, /postPrune\('\/api\/v1\/build-cache\/prune'\)/)
})

test('misc daily UX: status policy, blank names, push timer, keep-data default', () => {
  const api = read('src/api/docker.ts')
  assert.match(api, /const enabled = runtime\.enabled \?\? true/)
  assert.match(api, /available: runtime\.available \?\? enabled/)
  assert.match(api, /reason_code: runtime\.reason_code/)
  assert.match(api, /node_id: runtime\.node_id/)
  assert.doesNotMatch(api, /return \{\s*enabled: true,\s*available: true,/)

  const create = read('src/views/docker/components/SingleContainerForm.vue')
  assert.match(create, /留空自动生成 sp-xxxxxxxxxxxx（12 位小写十六进制）/)

  const push = read('src/views/docker/components/ImagePushModal.vue')
  assert.match(push, /onBeforeUnmount\(stopTimer\)/)

  const logs = read('src/views/docker/components/ContainerLogsModal.vue')
  assert.match(logs, /实时跟随/)
  assert.match(logs, /时间戳/)
  assert.match(logs, /暂停/)
  assert.match(logs, /清空/)
  assert.match(logs, /下载/)
  assert.match(logs, /自动滚动/)
  assert.match(logs, /LogStreamUnsupportedError/)
  assert.match(logs, /已切换为快照模式/)
  assert.match(logs, /已丢弃较早/)
  assert.match(logs, /tail: append \? 0 : Number\(tail\.value\)/)
  const composable = read('src/views/docker/useContainerLogs.ts')
  assert.match(composable, /const MAX_LINES = 2000/)
  assert.match(composable, /const MAX_CHARS = 512 \* 1024/)
  assert.match(composable, /containerLogsStreamUrl\(id,/)
  assert.match(composable, /line\.stream === 'stderr'/)
  assert.match(composable, /\[stderr\]/)

  // Inspect now renders the redacted env projection: names stay visible,
  // credential-shaped values are masked, long values are marked truncated.
  const inspect = read('src/views/docker/components/ContainerInspectModal.vue')
  assert.match(inspect, /const envColumns = \[/)
  assert.match(inspect, /function envValue\(item: DockerEnvVar\): string/)
  assert.match(inspect, /item\.redacted \? '\*{6}' : item\.value/)
  assert.match(inspect, /<section v-if="detail\.env\?\.length" class="section">/)
  assert.match(inspect, /环境变量/)
  assert.match(inspect, /:class="\{ masked: record\.redacted \}"/)
  assert.match(inspect, /record\.truncated/)
  assert.match(inspect, /已用\s*\*{6}\s*遮盖/)
  assert.doesNotMatch(inspect, /安全投影暂不包含环境变量/)
  assert.doesNotMatch(inspect, /docker inspect/)

  const uninstall = read('src/views/docker/components/DockerUninstallCard.vue')
  assert.match(uninstall, /保留数据（默认）/)
  assert.match(uninstall, /默认保留 <code>\/var\/lib\/docker<\/code>/)
  assert.match(uninstall, /keep_data: false/)
  assert.match(api, /body: JSON\.stringify\(\{ confirm, keep_data: keepData \}\)/)
})

test('docker daemon service card uses the host service route with fixed phrases and a lightweight confirm', () => {
  const api = read('src/api/docker.ts')
  const card = read('src/views/docker/components/DockerDaemonServiceCard.vue')
  const settings = read('src/views/docker/components/DockerSettingsTab.vue')
  const hostPanel = read('src/views/docker/components/DockerHostPanel.vue')

  assert.match(api, /\/api\/v1\/docker\/host\/service/)
  assert.match(api, /service_action: action, confirm/)
  assert.match(api, /export function hostService\(/)
  assert.match(api, /service_state\?: 'running' \| 'stopped' \| 'unknown'/)
  assert.match(card, /'START DOCKER'/)
  assert.match(card, /'STOP DOCKER'/)
  assert.match(card, /'RESTART DOCKER'/)
  assert.match(card, /hostService\(/)
  assert.match(card, /UiPopconfirm/)
  assert.doesNotMatch(card, /UiTypedConfirm/)
  assert.match(card, /live-restore/)
  // The service card is the first settings row, before the mirror card.
  assert.match(settings, /DockerDaemonServiceCard/)
  assert.ok(
    settings.indexOf('DockerDaemonServiceCard') < settings.indexOf('DockerMirrorSettings'),
    'service card must be above the mirror card',
  )
  // The install card no longer sends the operator to a CLI for a stopped daemon.
  assert.doesNotMatch(hostPanel, /systemctl enable --now docker/)
})

test('registry catalogue keeps passwords write-only and feeds the push form', () => {
  const api = read('src/api/dockerRegistries.ts')
  const dockerApi = read('src/api/docker.ts')
  const tab = read('src/views/docker/components/DockerRegistriesTab.vue')
  const modal = read('src/views/docker/components/RegistryEditorModal.vue')
  const push = read('src/views/docker/components/ImagePushModal.vue')
  const tabs = read('src/views/docker/tabs.ts')
  const page = read('src/views/docker/DockerTabPanels.vue')

  assert.match(api, /\/api\/v1\/docker\/registries/)
  assert.match(api, /method: 'PUT'/)
  assert.match(api, /method: 'DELETE'/)
  assert.match(api, /has_password/)
  // The editor's password input uses the shared password wrapper and is never
  // bound to a list record.
  assert.match(modal, /<UiInputPassword/)
  assert.match(modal, /autocomplete="new-password"/)
  assert.match(modal, /<UiForm/)
  assert.match(modal, /<UiFormItem/)
  assert.match(modal, /留空表示不修改/)
  assert.doesNotMatch(modal, /v-model="registry\??\.password"/)
  assert.match(tab, /已保存密码/)
  assert.match(tab, /deleteDockerRegistry/)
  assert.match(tab, /UiTypedConfirm/)
  assert.match(tabs, /key: 'registries', title: '仓库'/)
  assert.match(page, /DockerRegistriesTab/)
  // Push sends the saved id, never a password the browser read from the list.
  assert.match(push, /registryId/)
  assert.match(push, /listDockerRegistries/)
  assert.match(dockerApi, /registry_id: registryId/)
})

test('compose update actions pull before up and never build a CLI string', () => {
  const api = read('src/api/docker.ts')
  const actions = read('src/views/docker/components/ComposeActions.vue')
  const tab = read('src/views/docker/components/DockerComposeTab.vue')
  const detail = read('src/views/docker/components/ComposeDetail.vue')

  assert.match(api, /\/api\/v1\/compose\/\$\{encodeURIComponent\(project\)\}\/pull/)
  assert.match(api, /\/api\/v1\/compose\/\$\{encodeURIComponent\(project\)\}\/rebuild/)
  assert.match(api, /\/api\/v1\/compose\/\$\{encodeURIComponent\(project\)\}\/restart/)
  assert.match(api, /\/api\/v1\/compose\/\$\{encodeURIComponent\(project\)\}\/backup/)
  assert.match(api, /new URLSearchParams\(\{ confirm \}\)/)
  assert.match(actions, /更新镜像/)
  assert.match(actions, /重建/)
  assert.match(actions, /重启/)
  assert.match(actions, /备份/)
  assert.match(actions, /compose pull/)
  assert.match(actions, /命名卷/)
  assert.match(actions, /backupComposeProject/)
  assert.match(actions, /out\.path/)
  // The page never assembles a shell command; verbs are API paths.
  assert.doesNotMatch(tab + detail + actions, /docker\s+compose\s+/)
  assert.ok(detail.includes('ComposeActions'))
})

test('network, volume and image metadata columns are diagnostic, not guesses', () => {
  const networks = read('src/views/docker/components/DockerNetworksTab.vue')
  for (const title of ['IPv4 网络号', 'IPv4 网关', '标签', '创建时间']) {
    assert.match(networks, new RegExp(title))
  }
  assert.match(networks, /networkSubnet\(record\)/)
  assert.match(networks, /networkGateway\(record\)/)
  assert.match(networks, /labelsText\(record\.labels\)/)
  assert.match(networks, /formatCreated\(record\.created\)/)

  const volumes = read('src/views/docker/components/DockerVolumesTab.vue')
  for (const title of ['所属容器', '创建时间', '标签']) {
    assert.match(volumes, new RegExp(title))
  }
  assert.match(volumes, /volumeUsedByNames\(record\)/)
  assert.match(volumes, /isAnonymousVolume\(record\)/)
  assert.match(volumes, /匿名/)
  assert.match(volumes, /正在被 \$\{used\.length\} 个容器使用/)

  const images = read('src/views/docker/components/DockerImagesTab.vue')
  assert.match(images, /record\.used_by/)
  assert.match(images, /\+/)
  assert.match(images, /record\.containers/)
  const format = read('src/views/docker/format.ts')
  assert.match(format, /export function networkSubnet/)
  assert.match(format, /export function networkSubnetTitle/)
  assert.match(format, /export function labelsText/)
  assert.match(format, /export function formatCreated/)
  assert.match(format, /export function volumeUsedByNames/)
  assert.match(format, /export function isAnonymousVolume/)
})

test('create form sends network and paired limits only when set', () => {
  const create = read('src/views/docker/components/SingleContainerForm.vue')
  const api = read('src/api/docker.ts')
  const inspect = read('src/views/docker/components/ContainerInspectModal.vue')

  assert.match(create, /listDockerNetworks/)
  assert.match(create, /network: draft\.value\.network \|\| undefined/)
  assert.match(create, /memory_bytes: draft\.value\.memoryMiB\.trim\(\) \? memoryBytes\.value : undefined/)
  assert.match(create, /nano_cpus: draft\.value\.cpuCores\.trim\(\) \? nanoCPUs\.value : undefined/)
  assert.match(create, /1024 \* 1024/)
  assert.match(create, /1_000_000_000/)
  assert.match(create, /同时填写或同时留空/)
  assert.match(create, /OOM/)
  assert.doesNotMatch(create, /host'\s*,\s*'none/) // host/none never become options
  assert.match(api, /memory_bytes\?: number/)
  assert.match(api, /nano_cpus\?: number/)
  assert.match(inspect, /memory_limit/)
  assert.match(inspect, /nano_cpus/)
})

test('compose workspace is a master-detail with persistent selection and inline panes', () => {
  const tab = read('src/views/docker/components/DockerComposeTab.vue')
  const master = read('src/views/docker/components/ComposeMasterList.vue')
  const detail = read('src/views/docker/components/ComposeDetail.vue')
  const member = read('src/views/docker/components/ComposeMemberTable.vue')
  const logPane = read('src/views/docker/components/ComposeLogPane.vue')
  const filePanel = read('src/views/docker/components/ComposeFilePanel.vue')
  const gallery = read('src/views/docker/components/ComposeTemplateGallery.vue')
  const selection = read('src/views/docker/composeSelection.ts')

  // Two panes with a mobile list -> detail return, not one stacked card list.
  assert.match(tab, /ComposeMasterList/)
  assert.match(tab, /ComposeDetail/)
  assert.match(tab, /class="compose-split"/)
  assert.match(tab, /show-detail/)
  assert.match(tab, /@media \(max-width: 720px\)/)

  // Selection survives a reload and falls back to the first row.
  assert.match(selection, /saopanel\.docker\.compose\.selected/)
  assert.match(selection, /localStorage\.getItem/)
  assert.match(selection, /localStorage\.setItem/)
  assert.match(tab, /loadComposeSelection/)
  assert.match(tab, /saveComposeSelection/)
  assert.match(tab, /names\.has\(saved\)/)

  // Master: search, create and the template entry.
  assert.match(master, /编排模板/)
  assert.match(master, /搜索项目、服务或容器/)
  assert.match(master, /project-row/)
  assert.match(gallery, /COMPOSE_TEMPLATES/)
  assert.match(gallery, /示例片段/)
  assert.match(gallery, /不是“一键安装应用”/)

  // Detail: project metadata, actions, member ports/health/terminal/log, note.
  assert.match(detail, /创建时间:/)
  assert.match(detail, /ComposeActions/)
  assert.match(detail, /ComposeMemberTable/)
  assert.match(detail, /ComposeLogPane/)
  assert.match(detail, /ComposeFilePanel/)
  assert.match(detail, /saopanel\.docker\.compose\.note\.|loadComposeNote/)
  assert.match(selection, /COMPOSE_NOTE_PREFIX = 'saopanel\.docker\.compose\.note\.'/)
  assert.match(member, /portsText\(member\.ports\)/)
  assert.match(member, /healthTone/)
  assert.match(member, /终端/)
  assert.match(member, /ContainerLogsModal/)
  assert.match(member, /ContainerTerminalModal/)

  // Inline log pane is a bounded snapshot; the full log dialog stays available.
  assert.match(logPane, /composeLogs/)
  assert.match(logPane, /let full|完整日志/)
  assert.match(logPane, /emit\('open-full'\)/)
  assert.match(logPane, /#0b1020/)

  // File/.env tabs, line gutter, and the two distinct save verbs. The strip is
  // Arco's own (UiTabs adds the roles and the keys); the two tabs share the one
  // editor panel, so Arco's content area is switched off and that panel stays
  // the tabpanel both tabs point at.
  assert.match(filePanel, /<UiTabs/)
  assert.match(filePanel, /aria-label="Compose 文件"/)
  assert.match(filePanel, /<UiTabPane key="yaml" title="配置文件" \/>/)
  assert.match(filePanel, /<UiTabPane key="env" title="\.env" \/>/)
  assert.match(filePanel, /:panel-id="editable \? panelId : undefined"/)
  assert.match(filePanel, /role="tabpanel"/)
  assert.doesNotMatch(filePanel, /role="tablist"/)
  assert.match(filePanel, /activeTab === 'env'/)
  assert.match(filePanel, /lineCount/)
  assert.match(filePanel, /仅保存（不启动）/)
  assert.match(filePanel, /保存并启动（up -d）/)
  assert.match(filePanel, /saveCompose\(props\.project\.name, yaml\.value, start, env\.value\)/)
})

test('docker page keeps saopanel safety chrome and drops reference-only branding', () => {
  const files = [
    'src/views/docker/index.vue',
    'src/views/docker/DockerPageGate.vue',
    'src/views/docker/DockerTabPanels.vue',
    'src/views/docker/components/DockerComposeTab.vue',
    'src/views/docker/components/ComposeDetail.vue',
    'src/views/docker/components/DockerSettingsTab.vue',
  ].map(read)
  const page = files.join('\n')

  for (const word of ['企业版', '需求反馈', 'AI助手', '使用帮助', 'docker.1ms.run']) {
    assert.doesNotMatch(page, new RegExp(word))
  }
  // The typed-confirm and policy surfaces remain reachable after the split.
  assert.match(page, /DockerAccessSettings/)
  assert.match(page, /DockerDaemonServiceCard/)
  assert.match(page, /allow_all_containers|allowed_containers|访问设置/)
  assert.doesNotMatch(page, /<a-[a-z]/)
})

test('docker settings are label/value rows and keep the typed restart gate', () => {
  const settings = read('src/views/docker/components/DockerSettingsTab.vue')
  const mirror = read('src/views/docker/components/DockerMirrorSettings.vue')
  const service = read('src/views/docker/components/DockerDaemonServiceCard.vue')

  assert.match(settings, /DockerDaemonServiceCard/)
  assert.match(settings, /私有仓库/)
  assert.match(settings, /配置文件/)
  assert.match(settings, /复制路径/)
  assert.match(settings, /DockerUninstallCard/)
  assert.match(mirror, /SettingsRow/)
  for (const label of ['加速URL', '私有仓库', 'HTTP proxy', 'HTTPS proxy', 'no_proxy']) {
    assert.match(mirror, new RegExp(`label="${label}"`))
  }
  assert.match(mirror, /UiPopconfirm/)
  assert.doesNotMatch(mirror, /UiTypedConfirm/)
  assert.doesNotMatch(service, /UiTypedConfirm/)
  assert.match(service, /UiPopconfirm/)
  assert.match(service, /'START DOCKER'/)
  assert.match(service, /'STOP DOCKER'/)
  assert.match(service, /'RESTART DOCKER'/)
})

test('P11 compose storage, custom directory and pull stay additive on the wire', async () => {
  const api = read('src/api/docker.ts')
  const source = api.replace(/import\s*\{[^}]*\}\s*from\s*'\.\.\/api'/, '')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m)

  const calls = []
  globalThis.__p11DockerCalls = calls
  const stub = `export class ApiError extends Error {
  constructor(status, code, message) { super(message); this.status = status; this.code = code }
}
export function notifyUnauthorized() {}
export function request(path, init) {
  globalThis.__p11DockerCalls.push({ path, init })
  if (path === '/api/v1/compose/storage') {
    return Promise.resolve({ ok: true, data: {
      docker_root: '/opt/saopanel/docker',
      data_root: '/opt/saopanel/docker/data',
      compose_root: '/opt/saopanel/docker/compose',
      bind_root: '/opt/saopanel/docker/binds',
      backup_root: '/opt/saopanel/docker/backups/compose',
    } })
  }
  return Promise.resolve({ ok: true, data: {
    project: 'shop', project_dir: '/srv/shop', path: 'x', bytes: 1, services: [],
    id: 'c1', name: 'web', image: 'nginx', started: true,
    resolved_binds: ['/srv/binds/web/data:/data'], created_dirs: ['/srv/binds/web/data'],
    bind_root: '/srv/binds/web',
  } })
}
`
  const url = `data:text/javascript;base64,${Buffer.from(stub + outputText).toString('base64')}`
  const mod = await import(url)

  // Default save keeps the historical body exactly: no empty project_dir or
  // false pull field is invented for callers that did not pass opts.
  await mod.saveCompose('shop', 'services: {}', false, 'A=1')
  assert.equal(calls[0].path, '/api/v1/compose/shop')
  assert.equal(calls[0].init.method, 'PUT')
  assert.deepEqual(JSON.parse(calls[0].init.body), {
    yaml: 'services: {}',
    up: false,
    env: 'A=1',
  })

  await mod.saveCompose('shop', 'services: {}', true, '', {
    projectDir: '/srv/shop',
    pull: true,
  })
  assert.deepEqual(JSON.parse(calls[1].init.body), {
    yaml: 'services: {}',
    up: true,
    env: '',
    project_dir: '/srv/shop',
    pull: true,
  })

  const storage = await mod.getDockerComposeStorage()
  assert.equal(calls[2].path, '/api/v1/compose/storage')
  assert.equal(calls[2].init.method, undefined)
  assert.equal(storage.compose_root, '/opt/saopanel/docker/compose')
  assert.equal(storage.bind_root, '/opt/saopanel/docker/binds')
  // The actual backend route is compose/storage; the alias must not invent the
  // plan's unwired /api/v1/docker/storage path.
  assert.equal(mod.getDockerStorage, mod.getDockerComposeStorage)
  assert.doesNotMatch(api, /v1<[^>]+>\('\/api\/v1\/docker\/storage'/)

  const created = await mod.createDockerContainer({
    image: 'nginx:alpine',
    binds: ['./data:/data'],
    bind_root: '/srv/binds/web',
  })
  assert.equal(calls[3].path, '/api/v1/containers')
  assert.deepEqual(JSON.parse(calls[3].init.body), {
    image: 'nginx:alpine',
    binds: ['./data:/data'],
    bind_root: '/srv/binds/web',
  })
  assert.equal(created.bind_root, '/srv/binds/web')
  assert.deepEqual(created.resolved_binds, ['/srv/binds/web/data:/data'])
  assert.deepEqual(created.created_dirs, ['/srv/binds/web/data'])

  // The type surface is additive: old call sites keep their shape.
  for (const field of [
    'bind_root\\?: string',
    'resolved_binds\\?: string\\[\\]',
    'created_dirs\\?: string\\[\\]',
    'storage_source\\?: string',
    'default_dir\\?: string',
    'project_dir\\?: string',
  ]) {
    assert.match(api, new RegExp(field))
  }

  delete globalThis.__p11DockerCalls
})

test('ComposeCreateForm is a reusable pure form and the tab names its storage', () => {
  const form = read('src/views/docker/components/ComposeCreateForm.vue')
  const preview = read('src/views/docker/components/ComposeYamlPreview.vue')
  const editor = read('src/views/docker/components/ComposeEditorModal.vue')
  const tab = read('src/views/docker/components/DockerComposeTab.vue')

  // Contract for the create shell: draft (and the task's modelValue alias),
  // default directory, busy, update events and a validation event.
  assert.match(form, /draft\?: ComposeDraft/)
  assert.match(form, /modelValue\?: ComposeDraft/)
  assert.match(form, /defaultProjectDir\?: string/)
  assert.match(form, /busy\?: boolean/)
  assert.match(form, /\(e: 'update:draft', value: ComposeDraft\)/)
  assert.match(form, /\(e: 'update:modelValue', value: ComposeDraft\)/)
  assert.match(form, /\(e: 'valid', value: boolean\)/)
  assert.match(form, /defineExpose\(\{[\s\S]*?canSubmit[\s\S]*?validate/)
  assert.match(form, /const current = computed<ComposeDraft>\(\(\) => props\.draft \?\? props\.modelValue/)
  // The path always mirrors the shell's default until custom is checked; the
  // draft remains the single state source.
  assert.match(form, /const customDir = ref\(/)
  assert.match(form, /const isCustomDir = computed\(/)
  assert.match(form, /current\.value\.projectDir !== props\.defaultProjectDir/)
  assert.match(form, /updateDraft\(\{ projectDir: dir \}\)/)
  assert.match(form, /updateDraft\(\{ projectDir: props\.defaultProjectDir \}\)/)

  // Pure form: no modal, no footer verbs; both live in the shells.
  assert.doesNotMatch(form, /<UiModal/)
  assert.doesNotMatch(form, /保存并启动/)
  assert.match(form, /<UiCheckbox[\s\S]*?current\.pull/)
  assert.match(form, /<ComposeYamlPreview/)

  // The Compose tab's modal reuses it and keeps its save/up behavior.
  assert.match(editor, /<ComposeCreateForm/)
  assert.match(editor, /仅保存（不启动）/)
  assert.match(editor, /保存并启动（up -d）/)

  // The preview names risky settings as warnings and is still not a gate.
  assert.match(preview, /privileged/)
  assert.match(preview, /docker\.sock/)
  assert.match(preview, /保存仍由 agent 校验/)
  assert.match(preview, /风险提示（不会阻止保存）/)
  assert.match(preview, /preview\.warnings/)
  assert.doesNotMatch(preview, /preview\.blocking|会被拒绝/)

  // Default storage root and custom working_dir are visible; no redesign.
  assert.match(tab, /getDockerComposeStorage/)
  assert.match(tab, /storage\.compose_root/)
  assert.match(tab, /storage\.data_root/)
  assert.match(tab, /class="storage-line"/)
  assert.match(tab, /selectedProject\.working_dir/)
  assert.match(tab, /selectedProject\.default_dir/)
  assert.match(tab, /selectedSource/)
})

// P11 follow-up: an empty project field borrows the Compose file's own project
// name. The module is transpiled in memory so these are real resolution and
// validation results, not source regexes.
async function loadComposeDraft() {
  const source = read('src/views/docker/composeDraft.ts')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  const url = `data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`
  return import(url)
}

test('empty compose project resolves to top-level name, then first service', async () => {
  const mod = await loadComposeDraft()
  const draft = (project, yaml) => ({ project, projectDir: '', yaml, env: '', pull: false })

  const named = 'name: halo\nservices:\n  web:\n    image: nginx:alpine\n'
  const serviceOnly = 'services:\n  shop-web:\n    image: nginx:alpine\n'

  // 1. Empty field + top-level `name:` (Compose spec) names the project.
  assert.deepEqual(mod.composeYamlNames(named), { name: 'halo', firstService: 'web' })
  assert.deepEqual(mod.resolveComposeProject(draft('', named)), { name: 'halo', source: 'name' })
  assert.equal(mod.resolveComposeProjectName(draft('   ', named)), 'halo')
  const inferred = mod.composeDraftProblems(draft('', named), '/srv/compose/halo')
  assert.equal(inferred.project, '')
  assert.equal(inferred.yaml, '')
  assert.equal(mod.draftIsValid({ ...inferred, projectDir: '' }), true)

  // 2. No `name:` falls back to the first service, which is a real name even
  //    though it is not the Compose spec's project name.
  assert.deepEqual(mod.composeYamlNames(serviceOnly), { name: '', firstService: 'shop-web' })
  assert.deepEqual(mod.resolveComposeProject(draft('', serviceOnly)), {
    name: 'shop-web',
    source: 'service',
  })
  assert.equal(mod.composeDraftProblems(draft('', serviceOnly), '').project, '')

  // A `name:` inside a service is not the project name; quotes and a trailing
  // comment are stripped from the top-level value.
  assert.deepEqual(mod.composeYamlNames('services:\n  web:\n    name: not-top\n'), {
    name: '',
    firstService: 'web',
  })
  assert.equal(
    mod.resolveComposeProjectName(draft('', 'name: "halo" # 展示名\nservices:\n  web:\n    image: n\n')),
    'halo',
  )
  assert.equal(mod.projectNameSourceLabel('name'), 'compose.yaml 顶层 name')
  assert.equal(mod.projectNameSourceLabel('service'), '首个 service 名')
  assert.equal(mod.projectNameSourceLabel(''), '')

  // 3. Explicit input wins over both inferred sources.
  assert.deepEqual(mod.resolveComposeProject(draft('custom', named)), {
    name: 'custom',
    source: 'explicit',
  })
  assert.equal(mod.resolveComposeProjectName(draft('custom', serviceOnly)), 'custom')

  // 4. Neither name nor service: no invented name and a clear, actionable error.
  const nameless = 'services:\n  # 还没有服务\n'
  assert.deepEqual(mod.resolveComposeProject(draft('', nameless)), { name: '', source: '' })
  const missing = mod.composeDraftProblems(draft('', nameless), '')
  assert.match(missing.project, /顶层加 name:/)
  assert.match(missing.project, /首个 service/)
  assert.equal(mod.draftIsValid(missing), false)

  // 5. A resolved name still passes the agent's grammar; a bad inferred name
  //    reports that instead of saving a name the backend would reject.
  const badInferred = mod.composeDraftProblems(
    draft('', 'name: bad name\nservices:\n  web:\n    image: n\n'),
    '',
  )
  assert.match(badInferred.project, /推断的项目名/)
  assert.match(badInferred.project, /项目名需/)
  assert.equal(mod.draftIsValid(badInferred), false)
  // Explicit names keep the same grammar rule; empty only works when inferable.
  assert.match(mod.composeDraftProblems(draft('bad name', named), '').project, /项目名需/)
  assert.match(mod.projectNameProblem(''), /顶层加 name:/)

  // 6. Preview and relative-bind resolution are untouched by the name fallback.
  const preview = mod.previewCompose(
    'services:\n  web:\n    volumes:\n      - ./data:/data\n    cap_add: NET_ADMIN\n',
    '/srv/compose/web',
  )
  assert.deepEqual(preview.services, ['web'])
  assert.deepEqual(preview.binds, [
    { source: './data', target: '/data', resolved: '/srv/compose/web/data' },
  ])
  assert.deepEqual(preview.warnings, [
    { service: 'web', key: 'cap_add', message: '增加容器能力：NET_ADMIN' },
  ])
  assert.equal('blocking' in preview, false)
})

test('dangerous compose settings become warnings and never block the save', async () => {
  const mod = await loadComposeDraft()
  const draft = (project, yaml) => ({ project, projectDir: '', yaml, env: '', pull: false })
  const dangerous = `services:
  web:
    image: nginx:alpine
    privileged: true
    cap_add:
      - NET_ADMIN
    devices:
      - /dev/dri:/dev/dri
    network_mode: host
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - /etc/nginx:/etc/nginx:ro
`
  const preview = mod.previewCompose(dangerous, '/srv/compose/web')
  assert.deepEqual(preview.services, ['web'])
  const riskyKeys = preview.warnings.map((item) => `${item.service}/${item.key}`)
  for (const expected of [
    'web/privileged',
    'web/cap_add',
    'web/devices',
    'web/network_mode',
    'web/volumes',
  ]) {
    assert.ok(riskyKeys.includes(expected), `missing warning for ${expected}`)
  }
  assert.ok(preview.warnings.some((item) => /docker\.sock/.test(item.message)))
  assert.ok(preview.warnings.some((item) => /绝对路径 bind \/etc\/nginx/.test(item.message)))

  // The same document is structurally valid: risky settings are not errors.
  const problems = mod.composeDraftProblems(draft('risky', dangerous), '/srv/compose/web')
  assert.deepEqual(problems, { project: '', yaml: '', projectDir: '' })
  assert.equal(mod.draftIsValid(problems), true)
  // Warnings live beside the problem set, never inside it.
  assert.equal('warnings' in problems, false)

  // The backend's accepted-risk warnings become one advisory notice.
  assert.equal(mod.composeWarningNotice(undefined), '')
  assert.equal(mod.composeWarningNotice([]), '')
  assert.equal(
    mod.composeWarningNotice(['服务 web 使用 privileged', ' 挂载 docker.sock ']),
    '保存成功，但存在风险配置：服务 web 使用 privileged；挂载 docker.sock',
  )
})

test('structural compose errors still block while risks do not', async () => {
  const mod = await loadComposeDraft()
  const draft = (project, yaml) => ({ project, projectDir: '', yaml, env: '', pull: false })

  assert.match(mod.composeYamlProblem(''), /粘贴/)
  assert.match(mod.composeYamlProblem('name: halo\n'), /顶层 services:/)
  assert.match(mod.composeYamlProblem('services:\n  # 还没有服务\n'), /还没有服务/)

  const emptyServices = mod.composeDraftProblems(
    draft('halo', 'services:\n  # 还没有服务\n'),
    '',
  )
  assert.match(emptyServices.yaml, /还没有服务/)
  assert.equal(mod.draftIsValid(emptyServices), false)

  // Project-name resolution remains an error when nothing can name the project.
  assert.match(
    mod.composeDraftProblems(draft('', 'services:\n  # 空\n'), '').project,
    /顶层加 name:/,
  )

  // A quoted service key is valid YAML, not a false structural error.
  assert.equal(mod.composeYamlProblem('services:\n  "web":\n    image: n\n'), '')

  // A risk-only file is valid and keeps the project-name rules unchanged.
  const risky = 'services:\n  web:\n    image: n\n    privileged: true\n'
  assert.deepEqual(mod.composeDraftProblems(draft('halo', risky), ''), {
    project: '',
    yaml: '',
    projectDir: '',
  })
})

test('risk warnings are advisory in the form and shown after every compose save', () => {
  const form = read('src/views/docker/components/ComposeCreateForm.vue')
  const shell = read('src/views/docker/components/CreateContainerModal.vue')
  const editor = read('src/views/docker/components/ComposeEditorModal.vue')
  const panel = read('src/views/docker/components/ComposeFilePanel.vue')
  const tab = read('src/views/docker/components/DockerComposeTab.vue')
  const api = read('src/api/docker.ts')

  // The form gates on the structural problem set only; warnings never enter it.
  assert.match(form, /const formValid = computed\(\(\) => draftIsValid\(problems\.value\)\)/)
  assert.match(form, /const canSubmit = computed\(\(\) => formValid\.value && !disabled\.value\)/)
  assert.doesNotMatch(form, /composeWarningNotice|warnings/)
  assert.match(form, /风险配置只提示、不会阻止保存/)
  assert.doesNotMatch(form, /会被拒绝/)

  // Every save surface shows the backend's accepted-risk warnings.
  for (const source of [shell, editor, panel]) {
    assert.match(
      source,
      /if \(result\.warnings\?\.length\) toast\.warning\(composeWarningNotice\(result\.warnings\)\)/,
    )
  }
  assert.doesNotMatch(editor, /会被拒绝/)
  assert.match(editor, /不会阻止保存/)

  // A stored project's own warnings are visible in the detail pane, not lost.
  assert.match(tab, /v-if="selectedProject\.warnings\?\.length"/)
  assert.match(tab, /风险提示（不会阻止保存）/)
  assert.match(tab, /v-for="item in selectedProject\.warnings"/)

  // The wire types carry warnings on both the save result and a project.
  assert.match(
    api,
    /export interface DockerComposeSaveResult \{[\s\S]*?warnings\?: string\[\]/,
  )
  assert.match(
    api,
    /export interface DockerComposeProject \{[\s\S]*?warnings\?: string\[\]/,
  )
})

test('compose project field is optional and the shell saves the resolved name', () => {
  const form = read('src/views/docker/components/ComposeCreateForm.vue')
  const shell = read('src/views/docker/components/CreateContainerModal.vue')
  const editor = read('src/views/docker/components/ComposeEditorModal.vue')
  const api = read('src/api/docker.ts')

  // The field is optional and says what an empty value means.
  assert.match(form, /项目名（同时是 compose project 名；可留空）/)
  assert.match(form, /placeholder="例如 halo；留空则用 compose\.yaml 顶层 name"/)
  assert.match(form, /留空则使用 compose\.yaml 顶层 name；无 name 用首个 service/)
  // The resolved name is previewed with its source; no error when it is valid.
  assert.match(form, /resolveComposeProject/)
  assert.match(form, /v-else-if="!current\.project\.trim\(\) && resolvedProject\.name"/)
  assert.match(form, /将使用：<code>\{\{ resolvedProject\.name \}\}<\/code>/)
  assert.match(form, /projectNameSourceLabel\(resolvedProject\.source\)/)
  assert.match(form, /!!resolvedProject\.value\.name \|\| !!current\.value\.yaml\.trim\(\)/)
  // Validity still comes from the shared draft validation, not a second rule.
  assert.match(form, /composeDraftProblems\(current\.value, props\.defaultProjectDir\)/)
  assert.match(form, /draftIsValid\(problems\.value\)/)

  // The shell's default directory and save call both use the resolved name;
  // an empty field never becomes an empty request path.
  assert.match(
    shell,
    /import \{ composeWarningNotice, resolveComposeProjectName \} from '\.\.\/composeDraft'/,
  )
  assert.match(shell, /const resolvedComposeProject = computed\(\(\) => resolveComposeProjectName\(composeDraft\)\)/)
  assert.match(
    shell,
    /const defaultComposeDir = computed\(\(\) => `\$\{composeRootBase\.value\}\/\$\{resolvedComposeProject\.value \|\| '<project>'\}`\)/,
  )
  assert.match(shell, /const project = resolvedComposeProject\.value/)
  assert.match(shell, /if \(!project \|\| !composeDraft\.yaml\.trim\(\)/)
  assert.match(shell, /saveCompose\(project, composeDraft\.yaml, up, composeDraft\.env, opts\)/)
  assert.doesNotMatch(shell, /saveCompose\(composeDraft\.project/)
  assert.doesNotMatch(shell, /const project = composeDraft\.project\.trim\(\)/)

  // A new project in the editor follows the same rule.
  assert.match(editor, /const name = resolveComposeProjectName\(draft\.value\)/)
  assert.match(editor, /resolveComposeProjectName\(draft\.value\)/)

  // The generic label is asserted again at runtime below.
  assert.match(api, /docker_compose_invalid: 'Compose 配置无效'/)
})

test('docker_compose_invalid names the config, not only the project field', async () => {
  const api = read('src/api/docker.ts')
  assert.match(api, /docker_compose_invalid: 'Compose 配置无效'/)
  assert.doesNotMatch(api, /Compose 项目名无效/)

  const source = api.replace(/import\s*\{[^}]*\}\s*from\s*'\.\.\/api'/, '')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m)
  const stub = `export class ApiError extends Error {
  constructor(status, code, message) {
    super(message)
    this.status = status
    this.code = code
  }
}
export function request() { throw new Error('not used') }
`
  const url = `data:text/javascript;base64,${Buffer.from(stub + outputText).toString('base64')}`
  const mod = await import(url)

  // The same code reports a refused service config (the screenshot's case)…
  const refusedCap = mod.describeDockerError(
    new mod.ApiError(422, 'docker_compose_invalid', 'cap_add 不在允许范围'),
  )
  assert.match(refusedCap, /Compose 配置无效/)
  assert.match(refusedCap, /cap_add 不在允许范围/)
  assert.doesNotMatch(refusedCap, /项目名/)
  // …and a real project-name grammar failure; both keep the code mapping.
  const badName = mod.describeDockerError(
    new mod.ApiError(422, 'docker_compose_invalid', 'Compose 项目名含非法字符'),
  )
  assert.match(badName, /Compose 配置无效/)
  assert.match(badName, /Compose 项目名含非法字符/)
})

// --- P12: project bundle export / import -----------------------------------

// loadDockerApi transpiles src/api/docker.ts with its '../api' import replaced
// by a stub, so the wire payloads below are the real ones the page sends.
async function loadDockerApi(requestStub) {
  const source = read('src/api/docker.ts').replace(/import\s*\{[^}]*\}\s*from\s*'\.\.\/api'/, '')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m)
  const stub = `export class ApiError extends Error {
  constructor(status, code, message) {
    super(message)
    this.status = status
    this.code = code
  }
}
export function notifyUnauthorized() {}
${requestStub}
`
  const url = `data:text/javascript;base64,${Buffer.from(stub + outputText).toString('base64')}`
  return import(url)
}

const BACKUP_SESSION = {
  import_id: 'abc123',
  upload_url: '/v1/docker/backups/imports/abc123',
  filename: 'demo.tar.gz',
  size: 20,
  chunk_size: 8,
  chunks: 3,
  max_bytes: 0,
  expires_at: '2026-12-13T00:00:00Z',
}

const BACKUP_STATUS = {
  import_id: 'abc123',
  state: 'ready',
  filename: 'demo.tar.gz',
  size: 20,
  received: 20,
  encrypted: false,
  created_at: '2026-12-12T00:00:00Z',
  expires_at: '2026-12-13T00:00:00Z',
}

function backupRequestStub(calls) {
  return `export function request(path, init) {
  globalThis.__backupCalls.push({ path, init })
  const data = path.endsWith('/export')
    ? { project: 'shop', name: '20261212-101010.tar.gz.enc', bytes: 1, sha256: 'x',
        encrypted: true, manifest: {} }
    : path.endsWith('/complete')
      ? globalThis.__backupStatus
      : path.endsWith('/restore')
        ? { import_id: 'abc123', project: 'shop2', project_dir: '/srv/../shop2', started: false,
            rolled_back: false, published_ports: [], port_changes: [], ownership: [] }
        : globalThis.__backupSession
  return Promise.resolve({ ok: true, data })
}`
}

test('P12 bundle API names the export, download, import and restore wire shapes', async () => {
  const api = read('src/api/docker.ts')

  // Both capabilities exist on the backend now; a leftover "not supported"
  // constant would disable a field that travels.
  assert.doesNotMatch(api, /DOCKER_BACKUP_EXPORT_PASSWORD_SUPPORTED/)
  assert.doesNotMatch(api, /DOCKER_BACKUP_PORT_REWRITE_SUPPORTED/)
  assert.match(
    api,
    /\/api\/v1\/docker\/backups\/projects\/\$\{encodeURIComponent\(project\)\}\/export/,
  )
  assert.match(
    api,
    /\/api\/v1\/docker\/backups\/projects\/\$\{encodeURIComponent\(project\)\}\/archives\/\$\{encodeURIComponent\(name\)\}\/download/,
  )
  assert.match(api, /'\/api\/v1\/docker\/backups\/imports'/)
  assert.match(api, /chunks\/\$\{index\}/)
  assert.match(api, /\/api\/v1\/docker\/backups\/imports\/\$\{encodeURIComponent\(importId\)\}\/complete/)
  assert.match(api, /\/api\/v1\/docker\/backups\/imports\/\$\{encodeURIComponent\(importId\)\}\/restore/)
  // The additive P12-3 fields are part of the request type, not extra bytes.
  for (const field of ['port_overrides', 'bind_ownership', 'volume_ownership']) {
    assert.match(api, new RegExp(`${field}\\?:`))
  }
  assert.match(api, /uid\?: number/)
  assert.match(api, /gid\?: number/)

  const calls = []
  const mod = await loadDockerApi(backupRequestStub())
  globalThis.__backupCalls = calls
  globalThis.__backupSession = BACKUP_SESSION
  globalThis.__backupStatus = BACKUP_STATUS

  // Export body: stop always, password only when it is non-empty.
  const exported = await mod.exportProjectBundle('shop')
  assert.equal(exported.name, '20261212-101010.tar.gz.enc')
  assert.equal(exported.encrypted, true)
  assert.deepEqual(calls.map((call) => call.path), [
    '/api/v1/docker/backups/projects/shop/export',
  ])
  assert.equal(calls[0].init.method, 'POST')
  assert.equal(calls[0].init.headers['Content-Type'], 'application/json')
  assert.deepEqual(JSON.parse(calls[0].init.body), { stop: true })

  calls.length = 0
  const encrypted = await mod.exportProjectBundle('shop', { password: 'secret', stop: false })
  assert.equal(encrypted.encrypted, true)
  assert.deepEqual(JSON.parse(calls[0].init.body), { stop: false, password: 'secret' })

  // An empty password is the plaintext archive and is omitted, not sent as "".
  calls.length = 0
  await mod.exportProjectBundle('shop', { password: '', stop: true })
  assert.deepEqual(JSON.parse(calls[0].init.body), { stop: true })

  // The encrypted name is a download like any other: one encoded segment.
  assert.equal(
    mod.projectBundleDownloadUrl('shop', '20261212-101010.tar.gz.enc'),
    '/api/v1/docker/backups/projects/shop/archives/20261212-101010.tar.gz.enc/download',
  )
  assert.equal(
    mod.projectBundleDownloadUrl('shop', '20261212-101010.tar.gz'),
    '/api/v1/docker/backups/projects/shop/archives/20261212-101010.tar.gz/download',
  )

  const file = { name: 'demo.tar.gz', size: 20, slice: (start, end) => ({ size: end - start }) }
  calls.length = 0
  const session = await mod.openBackupImport(file)
  assert.equal(session.import_id, 'abc123')
  assert.equal(calls[0].path, '/api/v1/docker/backups/imports')
  assert.equal(calls[0].init.method, 'POST')
  assert.deepEqual(JSON.parse(calls[0].init.body), { filename: 'demo.tar.gz', size: 20 })

  // An encrypted bundle is declared under the agent's plain name; the bytes are
  // still those of the encrypted file.
  calls.length = 0
  const encFile = { name: '20261212-101010.tar.gz.enc', size: 20, slice: () => ({}) }
  await mod.openBackupImport(encFile, '20261212-101010.tar.gz')
  assert.deepEqual(JSON.parse(calls[0].init.body), {
    filename: '20261212-101010.tar.gz',
    size: 20,
  })

  // complete: empty password stays empty, a password is the one extra field.
  calls.length = 0
  await mod.completeBackupImport('abc123')
  assert.equal(calls[0].path, '/api/v1/docker/backups/imports/abc123/complete')
  assert.equal(calls[0].init.body, '{}')
  calls.length = 0
  await mod.completeBackupImport('abc123', 'secret')
  assert.equal(calls[0].init.body, '{"password":"secret"}')

  // restore: start is always sent (default false), the other fields only when set.
  calls.length = 0
  await mod.restoreBackupImport('abc123', { start: false })
  assert.equal(calls[0].path, '/api/v1/docker/backups/imports/abc123/restore')
  assert.equal(calls[0].init.method, 'POST')
  assert.deepEqual(JSON.parse(calls[0].init.body), { start: false })

  calls.length = 0
  await mod.restoreBackupImport('abc123', {
    project: 'shop2',
    start: true,
    volume_policy: 'skip',
    port_overrides: [
      { file: 'compose.yaml', service: 'web', old: '8090', new: '18090' },
    ],
    uid: 1000,
    gid: 0,
    bind_ownership: [{ name: './data', uid: 1001 }],
    volume_ownership: [{ name: 'demo_dbdata', gid: 1002 }],
  })
  assert.deepEqual(JSON.parse(calls[0].init.body), {
    start: true,
    project: 'shop2',
    volume_policy: 'skip',
    port_overrides: [{ file: 'compose.yaml', service: 'web', old: '8090', new: '18090' }],
    uid: 1000,
    // 0 is a real owner (root): presence, not truthiness, decides.
    gid: 0,
    bind_ownership: [{ name: './data', uid: 1001 }],
    volume_ownership: [{ name: 'demo_dbdata', gid: 1002 }],
  })

  calls.length = 0
  await mod.getBackupImport('abc123')
  assert.equal(calls[0].path, '/api/v1/docker/backups/imports/abc123')
  assert.equal(calls[0].init.method, undefined)

  calls.length = 0
  await mod.cancelBackupImport('abc123')
  assert.equal(calls[0].path, '/api/v1/docker/backups/imports/abc123')
  assert.equal(calls[0].init.method, 'DELETE')

  delete globalThis.__backupCalls
  delete globalThis.__backupSession
  delete globalThis.__backupStatus
})

test('P12 bundle upload streams ordered chunks with real progress', async () => {
  const calls = []
  const mod = await loadDockerApi(backupRequestStub())
  globalThis.__backupCalls = calls
  globalThis.__backupSession = BACKUP_SESSION
  globalThis.__backupStatus = BACKUP_STATUS

  const sent = []
  class FakeXHR {
    constructor() {
      this.upload = {}
      this.status = 200
      this.responseText = '{"ok":true}'
    }
    open(method, url) {
      this.method = method
      this.url = url
    }
    setRequestHeader() {}
    send(blob) {
      sent.push({ method: this.method, url: this.url, size: blob.size })
      this.upload.onprogress?.({ lengthComputable: true, loaded: blob.size })
      this.onload?.()
    }
  }
  globalThis.XMLHttpRequest = FakeXHR

  const file = { name: 'demo.tar.gz', size: 20, slice: (start, end) => ({ size: end - start }) }
  const session = await mod.openBackupImport(file)
  const percents = []
  calls.length = 0
  await mod.uploadBackupChunks(session, file, (value) => percents.push(value))

  assert.deepEqual(
    sent.map((item) => item.url),
    [
      '/api/v1/docker/backups/imports/abc123/chunks/0',
      '/api/v1/docker/backups/imports/abc123/chunks/1',
      '/api/v1/docker/backups/imports/abc123/chunks/2',
    ],
  )
  assert.deepEqual(sent.map((item) => item.method), ['PUT', 'PUT', 'PUT'])
  assert.deepEqual(sent.map((item) => item.size), [8, 8, 4])
  // Progress is byte-accurate and never reaches 100 before complete ran.
  assert.deepEqual(percents, [40, 80, 99])
  // Chunks alone never complete the import.
  assert.deepEqual(calls, [])

  delete globalThis.XMLHttpRequest
  delete globalThis.__backupCalls
  delete globalThis.__backupSession
  delete globalThis.__backupStatus
})

test('P12 export dialog sends password and stop, then shows the encrypted file', () => {
  const actions = read('src/views/docker/components/ComposeActions.vue')
  const modal = read('src/views/docker/components/BackupExportModal.vue')

  assert.match(actions, /项目备份/)
  assert.match(
    actions,
    /<BackupExportModal v-model:visible="exportVisible" :project="project\.name" \/>/,
  )

  // The request body is the agent's: stop always, password only when set.
  assert.match(modal, /const stopProject = ref\(true\)/)
  assert.match(
    modal,
    /exportProjectBundle\(props\.project, \{\s*password: password\.value,\s*stop: stopProject\.value,\s*\}\)/,
  )
  // The password input is real and optional; nothing says "not supported".
  assert.match(modal, /<UiInputPassword/)
  assert.match(modal, /v-model="password"/)
  assert.match(modal, /留空 = 明文 \.tar\.gz；填写 = 加密 \.tar\.gz\.enc/)
  assert.doesNotMatch(modal, /后端未提供/)

  // Unchecking stop is a warning, because the data may then be inconsistent.
  assert.match(modal, /<UiAlert v-if="!stopProject" type="warning"/)
  assert.match(modal, /consistent=false/)
  assert.match(modal, /在线导出（未停止项目，数据可能不一致）/)

  // The answer names the real archive and shows its encryption.
  assert.match(modal, /result\.encrypted/)
  assert.match(modal, /已加密/)
  assert.match(modal, /:download="result\.name"/)
  assert.match(modal, /projectBundleDownloadUrl\(result\.value\.project, result\.value\.name\)/)
  assert.match(modal, /manifest\.warnings/)
  assert.match(modal, /manifest\.unsupported/)
  assert.match(modal, /一致快照（导出时项目已停止）/)
  // No percentage: the export is one synchronous call with no progress stream.
  assert.doesNotMatch(modal, /<UiProgress/)
})

// The container export answers the resolved name: a dialog opened from an id
// must never build the download route from that id.
function containerExportRequestStub() {
  return `export function request(path, init) {
  globalThis.__backupCalls.push({ path, init })
  const data = {
    container: 'webapp',
    name: '20261212-120000.tar.gz.enc',
    bytes: 42,
    sha256: 'h',
    encrypted: true,
    manifest: {
      format: 'saopanel-docker-backup/v1',
      created_at: '2026-12-12T12:00:00Z',
      source: { hostname: 'node-1', arch: 'amd64' },
      project: 'webapp',
      project_dir: '',
      services: ['webapp'],
      files: [],
      images: [{ ref: 'nginx:1.27' }],
      volumes: [{ name: 'data' }],
      binds: [{ source: '/srv/app' }],
      compose_sha256: 'c',
      consistent: false,
      kind: 'container',
      container_name: 'webapp',
      unsupported: ['Links: db:db'],
    },
  }
  return Promise.resolve({ ok: true, data })
}`
}

test('P12 container export names its container route, body and download', async () => {
  const api = read('src/api/docker.ts')

  assert.match(
    api,
    /\/api\/v1\/docker\/backups\/containers\/\$\{encodeURIComponent\(container\)\}\/export/,
  )
  assert.match(
    api,
    /\/api\/v1\/docker\/backups\/containers\/\$\{encodeURIComponent\(container\)\}\/archives\/\$\{encodeURIComponent\(name\)\}\/download/,
  )
  // The answer mirrors the project one; the manifest names the bundle kind and
  // the original container, both optional because a project bundle omits them.
  assert.match(api, /export interface DockerContainerBackupExportResult \{/)
  assert.match(api, /kind\?: string/)
  assert.match(api, /container_name\?: string/)

  const calls = []
  const mod = await loadDockerApi(containerExportRequestStub())
  globalThis.__backupCalls = calls

  const exported = await mod.exportContainerBundle('webapp')
  assert.equal(exported.container, 'webapp')
  assert.equal(exported.name, '20261212-120000.tar.gz.enc')
  assert.equal(exported.encrypted, true)
  assert.equal(exported.manifest.kind, 'container')
  assert.equal(exported.manifest.container_name, 'webapp')
  assert.deepEqual(calls.map((call) => call.path), [
    '/api/v1/docker/backups/containers/webapp/export',
  ])
  assert.equal(calls[0].init.method, 'POST')
  assert.equal(calls[0].init.headers['Content-Type'], 'application/json')
  // stop is always present, because its default (true) is the consistent one.
  assert.deepEqual(JSON.parse(calls[0].init.body), { stop: true })

  calls.length = 0
  await mod.exportContainerBundle('webapp', { password: 'secret', stop: false })
  assert.deepEqual(JSON.parse(calls[0].init.body), { stop: false, password: 'secret' })

  // An empty password means the plaintext archive, so it is omitted, not "".
  calls.length = 0
  await mod.exportContainerBundle('webapp', { password: '', stop: true })
  assert.deepEqual(JSON.parse(calls[0].init.body), { stop: true })

  // The container segment is encoded; .tar.gz.enc stays one filename segment.
  assert.equal(
    mod.containerBundleDownloadUrl('webapp', '20261212-120000.tar.gz.enc'),
    '/api/v1/docker/backups/containers/webapp/archives/20261212-120000.tar.gz.enc/download',
  )
  assert.equal(
    mod.containerBundleDownloadUrl('webapp', '20261212-120000.tar.gz'),
    '/api/v1/docker/backups/containers/webapp/archives/20261212-120000.tar.gz/download',
  )
  assert.equal(
    mod.containerBundleDownloadUrl('web app', '20261212-120000.tar.gz'),
    '/api/v1/docker/backups/containers/web%20app/archives/20261212-120000.tar.gz/download',
  )

  // The download link is pure string work: it never calls the agent.
  assert.equal(calls.length, 1)
  delete globalThis.__backupCalls
})

test('P12 container backup is one menu action that opens its own dialog', () => {
  const table = read('src/views/docker/components/ContainerTable.vue')
  const card = read('src/views/docker/components/ContainerCard.vue')
  const tab = read('src/views/docker/components/DockerContainersTab.vue')
  const modal = read('src/views/docker/components/ContainerBackupExportModal.vue')

  for (const source of [table, card]) {
    // One entry: after the read-only actions, before the lifecycle pair it
    // briefly stops.
    assert.match(
      source,
      /item\('stats', '资源占用'\),[\s\S]{0,320}?item\('backup', '备份容器'\),\s*item\(running \? 'stop' : 'start'/,
    )
    assert.equal((source.match(/'备份容器'/g) ?? []).length, 1)
    // Delete stays the only danger entry, behind its separator; backup is not.
    assert.doesNotMatch(source.slice(0, source.indexOf("label: '删除'")), /danger: true/)
    assert.doesNotMatch(source, /备份容器[^\n]*danger/)
  }

  // The tab routes the key and renders exactly one dialog for it.
  assert.match(tab, /key === 'backup'\) openDialog\(backupTarget, backupVisible, container\)/)
  assert.match(
    tab,
    /<ContainerBackupExportModal v-model:visible="backupVisible" :container="backupTarget" \/>/,
  )
  assert.equal((tab.match(/<ContainerBackupExportModal /g) ?? []).length, 1)
  // The other actions and their dialogs are unchanged.
  assert.match(tab, /key === 'terminal'\) openDialog\(terminalTarget, terminalVisible, container\)/)
  assert.match(tab, /key === 'remove'\) openRemove\(container\)/)
  assert.match(tab, /<ContainerTerminalModal v-model:visible="terminalVisible" :container="terminalTarget" \/>/)
  assert.doesNotMatch(tab, /<UiButton[^>]*>\s*备份容器/)

  // Body: the container route, the row's id as the target, stop always sent.
  assert.match(modal, /exportContainerBundle\(container\.id, \{/)
  assert.match(modal, /password: password\.value,/)
  assert.match(modal, /stop: stopContainer\.value,/)
  assert.match(modal, /const stopContainer = ref\(true\)/)

  // Password optional: empty keeps .tar.gz, non-empty encrypts as .tar.gz.enc.
  assert.match(modal, /<UiInputPassword/)
  assert.match(modal, /v-model="password"/)
  assert.match(modal, /留空 = 明文 \.tar\.gz；填写 = 加密 \.tar\.gz\.enc/)
  assert.doesNotMatch(modal, /后端未提供/)

  // Stopping is the default and is explained; unchecking is a warning.
  assert.match(modal, /导出前停止容器，导出完成后重新启动（默认）/)
  assert.match(modal, /<UiAlert v-if="!stopContainer" type="warning"/)
  assert.match(modal, /consistent=false/)
  assert.match(modal, /在线导出（未停止容器，数据可能不一致）/)
  // A spinner, never a percentage: the export has no progress stream.
  assert.match(modal, /<UiSpin \/>/)
  assert.doesNotMatch(modal, /<UiProgress/)

  // The summary counts what the archive carries and lists what it cannot.
  for (const fact of [
    'manifest.images.length',
    'manifest.volumes.length',
    'manifest.binds.length',
    'manifest.warnings',
    'manifest.unsupported',
  ]) {
    assert.match(modal, new RegExp(fact.replace(/\./g, '\\.')))
  }

  // The link uses the resolved name and the real filename, encrypted included.
  assert.match(modal, /containerBundleDownloadUrl\(result\.value\.container, result\.value\.name\)/)
  assert.match(modal, /:href="downloadUrl"/)
  assert.match(modal, /:download="result\.name"/)
  assert.match(modal, /result\.encrypted/)
  assert.match(modal, /\.tar\.gz\.enc/)
  assert.match(modal, /已加密/)

  // Import stays the existing compose-project import; this slice adds no
  // container import dialog or button.
  assert.match(modal, /恢复沿用现有 Compose 备份导入/)
  assert.doesNotMatch(modal, /ContainerBackupImport|accept="\.tar\.gz/)
})

test('P12 import dialog stages in chunks, prompts for a password and previews the manifest', () => {
  const modal = read('src/views/docker/components/BackupImportModal.vue')
  const panel = read('src/views/docker/components/DockerBackupPanel.vue')
  const detail = read('src/views/docker/components/ComposeDetail.vue')
  const machine = read('src/views/docker/useBundleImport.ts')

  assert.match(panel, /导入项目包/)
  assert.match(
    panel,
    /<BackupImportModal v-model:visible="importVisible" @restored="emit\('changed'\)" \/>/,
  )
  assert.match(detail, /<DockerBackupPanel @changed="emit\('changed'\)" \/>/)

  assert.match(modal, /accept="\.tar\.gz,\.tgz,\.enc,application\/gzip,application\/octet-stream"/)
  // Arco's progress `percent` is a 0–1 ratio, so the percentage is converted.
  assert.match(modal, /<UiProgress\s+:percent="[^"]*percent \/ 100[^"]*"/)
  assert.match(modal, /取消上传/)
  assert.match(modal, /phase === 'password'/)
  assert.match(modal, /<UiInputPassword/)
  assert.match(modal, /<BackupManifestPreview :manifest="manifest" \/>/)
  // The form receives the bundle's own ports and the last submitted overrides,
  // so a retry keeps the choices instead of asking again.
  assert.match(modal, /:published="result\?\.published_ports \?\? \[\]"/)
  assert.match(modal, /:applied="pending\?\.portOverrides \?\? \[\]"/)

  // The state machine keeps the session when only the password was wrong...
  assert.match(machine, /e instanceof ApiError && e\.code === 'docker_backup_encrypted'/)
  assert.match(machine, /phase\.value = 'password'/)
  // ...and re-stages the file when a refused restore ended the session.
  assert.match(machine, /e instanceof ApiError && e\.code === 'docker_backup_conflict'/)
  assert.match(machine, /conflicts\.value = fresh\?\.conflicts \?\? \[\]/)
  assert.match(machine, /retryAfterStage\.value = true/)
  assert.match(machine, /void stage\(file\.value\)/)
  // A wrong file is refused before any request: the agent's own name rule.
  assert.match(machine, /const BUNDLE_FILENAME =/)
  assert.match(machine, /BUNDLE_FILENAME\.test\(chosen\.name\)/)
  // A `.tar.gz.enc` pick is accepted and declared to the agent as `.tar.gz`.
  assert.match(machine, /openBackupImport\(chosen, declaredName\(chosen\.name\), local\.signal\)/)
  // The restore payload is every option the agent accepts and nothing else.
  assert.match(machine, /project: opts\.project\.trim\(\) \|\| undefined/)
  assert.match(machine, /volume_policy: opts\.volumePolicy/)
  assert.match(machine, /port_overrides: opts\.portOverrides/)
  assert.match(machine, /uid: opts\.uid/)
  assert.match(machine, /bind_ownership: opts\.bindOwnership/)
  assert.match(machine, /volume_ownership: opts\.volumeOwnership/)
  // Closing the dialog releases an upload that never validated, and keeps a
  // validated session so reopening does not re-upload the archive.
  assert.match(machine, /if \(phase\.value !== 'staging' && phase\.value !== 'verifying'\) return/)
  assert.match(machine, /void cancelBackupImport\(sessionId\.value\)/)
})

test('P12 restore form gates on conflicts and carries port and ownership options', () => {
  const form = read('src/views/docker/components/BackupRestoreForm.vue')
  const list = read('src/views/docker/components/BackupConflictList.vue')
  const owners = read('src/views/docker/components/BackupOwnershipFields.vue')
  const options = read('src/views/docker/backupOptions.ts')

  assert.match(form, /导入为项目/)
  assert.match(form, /label: '拒绝覆盖（默认）', value: 'reject'/)
  assert.match(form, /label: '跳过已存在的卷（保留原数据）', value: 'skip'/)
  assert.match(form, /const startAfter = ref\(false\)/)
  assert.match(form, /typed\.value\.trim\(\) === target\.value/)
  assert.match(form, /const ready = computed/)
  assert.match(form, /defineExpose\(\{ ready, submit, retryOptions, currentOptions \}\)/)
  const imports = read('src/views/docker/components/BackupImportModal.vue')
  assert.match(imports, /@click="formRef\?\.submit\(\)"/)
  assert.match(imports, /:disabled="!restoreReady \|\| busy"/)
  assert.match(imports, /用这些设置重新上传并恢复/)

  // Conflicts become options: port rewrites, ownership, and a hard gate.
  assert.match(form, /v-model:drafts="drafts"/)
  assert.match(form, /<BackupOwnershipFields v-model:drafts="owners"/)
  assert.match(form, /portOverrides: portPlan\.value\.overrides/)
  assert.match(form, /uid: ownerPlan\.value\.uid/)
  assert.match(form, /gid: ownerPlan\.value\.gid/)
  assert.match(form, /bindOwnership: ownerPlan\.value\.bind_ownership \?\? \[\]/)
  assert.match(form, /volumeOwnership: ownerPlan\.value\.volume_ownership \?\? \[\]/)
  assert.match(form, /blockers\.value\.length === 0/)
  assert.match(form, /restoreBlockers\(/)
  assert.match(form, /还不能恢复/)

  // Port conflicts are editable, with a random suggestion and the honest limit.
  assert.match(list, /随机可用端口/)
  assert.match(list, /randomPortToken/)
  assert.match(list, /@update:model-value="\(value: string\) => update\(row\.key, value\)"/)
  assert.match(list, /port_overrides/)
  assert.match(list, /最终以节点预检为准/)
  assert.doesNotMatch(list, /DOCKER_BACKUP_PORT_REWRITE_SUPPORTED/)
  assert.doesNotMatch(list, /后端未提供：恢复只能提交/)

  // Ownership defaults to the bundle's values, and 0 is not "unset".
  assert.match(owners, /按归档原样/)
  assert.match(owners, /0 表示 root/)
  assert.match(options, /export function ownershipPayload/)
  assert.match(options, /MAX_OWNER_ID/)
})

test('P12 restore result reports ports, ownership, rollback and what was skipped', () => {
  const result = read('src/views/docker/components/BackupRestoreResult.vue')
  assert.match(result, /result\.rolled_back/)
  assert.match(result, /rollback_errors/)
  assert.match(result, /result\.images/)
  assert.match(result, /result\.volumes/)
  assert.match(result, /result\.binds/)
  assert.match(result, /镜像保留（可直接复用）/)
  assert.match(result, /result\.published_ports/)
  assert.match(result, /result\.port_changes/)
  assert.match(result, /result\.ownership/)
  assert.match(result, /归档发布的端口/)
  assert.match(result, /端口改写/)
  assert.match(result, /按归档原样/)
})

// The state machine is tested against stubs of vue's reactivity and the API
// module: password retry and re-stage are sequences, not single calls.
const VUE_STUB = `export function ref(value) { return { value } }
export function computed(read) { return { get value() { return read() } } }
`

const BUNDLE_API_STUB = `export class ApiError extends Error {
  constructor(status, code, message) {
    super(message)
    this.status = status
    this.code = code
  }
}
const api = () => globalThis.__bundleApi
export const cancelBackupImport = (...args) => api().cancelBackupImport(...args)
export const completeBackupImport = (...args) => api().completeBackupImport(...args)
export const describeDockerError = (error) => api().describeDockerError(error)
export const getBackupImport = (...args) => api().getBackupImport(...args)
export const openBackupImport = (...args) => api().openBackupImport(...args)
export const restoreBackupImport = (...args) => api().restoreBackupImport(...args)
export const uploadBackupChunks = (...args) => api().uploadBackupChunks(...args)
`

async function loadBundleImport() {
  let source = read('src/views/docker/useBundleImport.ts')
  source = source.replace(/^import\s*\{[\s\S]*?\}\s*from\s*'\.\.\/\.\.\/api'\s*$/m, '')
  source = source.replace(/^import\s*\{[\s\S]*?\}\s*from\s*'\.\.\/\.\.\/api\/docker'\s*$/m, '')
  source = source.replace(/^import\s*\{[\s\S]*?\}\s*from\s*'vue'\s*$/m, '')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m)
  const url = `data:text/javascript;base64,${Buffer.from(VUE_STUB + BUNDLE_API_STUB + outputText).toString('base64')}`
  return import(url)
}

const IMPORT_SESSION = {
  import_id: 'abc123',
  upload_url: '/v1/docker/backups/imports/abc123',
  filename: 'demo.tar.gz',
  size: 20,
  chunk_size: 8,
  chunks: 3,
  max_bytes: 0,
  expires_at: '2026-12-13T00:00:00Z',
}

function readyStatus(extra = {}) {
  return {
    import_id: 'abc123',
    state: 'ready',
    filename: 'demo.tar.gz',
    size: 20,
    received: 20,
    encrypted: true,
    created_at: '2026-12-12T00:00:00Z',
    expires_at: '2026-12-13T00:00:00Z',
    ...extra,
  }
}

test('P12 encrypted import keeps the session and retries complete with a password', async () => {
  const calls = []
  globalThis.__bundleApi = {
    openBackupImport: async (_file, name) => {
      calls.push(['init', name])
      return IMPORT_SESSION
    },
    uploadBackupChunks: async (_session, _file, onProgress) => {
      calls.push(['chunks'])
      onProgress?.(99)
    },
    completeBackupImport: async (_id, password) => {
      calls.push(['complete', password])
      if (password !== 'right') {
        throw new globalThis.__bundleApi.ApiError(
          422,
          'docker_backup_encrypted',
          '备份包需要密码，或密码不正确',
        )
      }
      return readyStatus()
    },
    getBackupImport: async () => {
      throw new Error('unused')
    },
    restoreBackupImport: async () => {
      throw new Error('unused')
    },
    cancelBackupImport: async () => {
      calls.push(['cancel'])
    },
    describeDockerError: (error) => error.message,
  }
  const mod = await loadBundleImport()
  globalThis.__bundleApi.ApiError = mod.ApiError

  const machine = mod.useBundleImport({})
  await machine.stage({ name: 'demo.tar.gz.enc', size: 20, slice: () => ({}) })

  // The encrypted pick is declared as .tar.gz, and complete asks for a password.
  assert.equal(machine.phase.value, 'password')
  assert.match(machine.passwordError.value, /需要密码/)
  assert.deepEqual(calls, [['init', 'demo.tar.gz'], ['chunks'], ['complete', '']])

  // A wrong password keeps the session and its bytes: no cancel, no re-upload.
  machine.password.value = 'wrong'
  await machine.submitPassword()
  assert.equal(machine.phase.value, 'password')
  machine.password.value = 'right'
  await machine.submitPassword()
  assert.equal(machine.phase.value, 'ready')
  assert.equal(machine.status.value.encrypted, true)
  assert.equal(calls.filter((call) => call[0] === 'chunks').length, 1)
  assert.equal(calls.filter((call) => call[0] === 'init').length, 1)
  assert.doesNotMatch(JSON.stringify(calls), /cancel/)

  delete globalThis.__bundleApi
})

test('P12 refused restore re-stages once and keeps the submitted options', async () => {
  const calls = []
  const conflicts = [
    {
      kind: 'port',
      name: '0.0.0.0:8090/tcp',
      detail: '被占用',
      ports: [
        {
          file: 'compose.yaml',
          service: 'web',
          host: '0.0.0.0',
          port: 8090,
          proto: 'tcp',
          container: '80',
          raw: '8090:80',
        },
      ],
    },
  ]
  const status = readyStatus()
  globalThis.__bundleApi = {
    openBackupImport: async () => {
      calls.push(['init'])
      return IMPORT_SESSION
    },
    uploadBackupChunks: async () => {
      calls.push(['chunks'])
    },
    completeBackupImport: async () => {
      calls.push(['complete'])
      return status
    },
    getBackupImport: async () => {
      calls.push(['status'])
      return readyStatus({ conflicts, restore: { conflict: true } })
    },
    restoreBackupImport: async (_id, payload) => {
      calls.push(['restore', payload])
      throw new globalThis.__bundleApi.ApiError(409, 'docker_backup_conflict', '冲突')
    },
    cancelBackupImport: async () => {
      calls.push(['cancel'])
    },
    describeDockerError: (error) => error.message,
  }
  const mod = await loadBundleImport()
  globalThis.__bundleApi.ApiError = mod.ApiError

  const machine = mod.useBundleImport({})
  await machine.stage({ name: 'demo.tar.gz', size: 20, slice: () => ({}) })
  assert.equal(machine.phase.value, 'ready')

  const options = {
    project: 'shop2',
    start: true,
    volumePolicy: 'skip',
    portOverrides: [{ file: 'compose.yaml', service: 'web', old: '8090', new: '18090' }],
    uid: 0,
    gid: 1000,
    bindOwnership: [{ name: './data', uid: 1001 }],
    volumeOwnership: [{ name: 'demo_dbdata', gid: 1002 }],
  }
  await machine.restore(options)

  assert.equal(machine.phase.value, 'conflict')
  assert.equal(machine.conflicts.value.length, 1)
  // The session is gone after a refused restore; the payload was the full set.
  assert.deepEqual(calls.find((call) => call[0] === 'restore')[1], {
    project: 'shop2',
    start: true,
    volume_policy: 'skip',
    port_overrides: [{ file: 'compose.yaml', service: 'web', old: '8090', new: '18090' }],
    uid: 0,
    gid: 1000,
    bind_ownership: [{ name: './data', uid: 1001 }],
    volume_ownership: [{ name: 'demo_dbdata', gid: 1002 }],
  })
  // The session is gone, so a direct retry sends nothing until it re-stages.
  calls.length = 0
  await machine.restore(options)
  assert.deepEqual(calls, [])

  // Retry re-stages the same file once and replays the same options.
  calls.length = 0
  machine.retry()
  await new Promise((resolve) => setTimeout(resolve, 0))
  assert.deepEqual(
    calls.filter((call) => call[0] === 'init' || call[0] === 'chunks').map((call) => call[0]),
    ['init', 'chunks'],
  )
  const restores = calls.filter((call) => call[0] === 'restore')
  assert.equal(restores.length, 1)
  assert.equal(restores[0][1].port_overrides[0].new, '18090')

  delete globalThis.__bundleApi
})

// --- P12 restore options (pure decisions) ----------------------------------

// The option module has no Vue import, so the rules themselves are testable.
async function loadBackupOptions() {
  const source = read('src/views/docker/backupOptions.ts').replace(
    /^import\s+type\s[\s\S]*?from\s+['"][^'"]+['"]\s*$/gm,
    '',
  )
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m)
  const url = `data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`
  return import(url)
}

const PORT_CONFLICTS = [
  {
    kind: 'port',
    name: '0.0.0.0:8090/tcp',
    detail: '服务 web 在 compose.yaml 发布 8090:80（0.0.0.0:8090/tcp）已被占用；可用 port_overrides 改写',
    ports: [
      {
        file: 'compose.yaml',
        service: 'web',
        host: '0.0.0.0',
        port: 8090,
        proto: 'tcp',
        container: '80',
        raw: '8090:80',
      },
    ],
  },
  {
    kind: 'port',
    name: '0.0.0.0:8091/tcp',
    detail: '服务 api 在 compose.yaml 发布 127.0.0.1:8091:8080 已被占用',
    ports: [
      {
        file: 'compose.yaml',
        service: 'api',
        host: '0.0.0.0',
        port: 8091,
        proto: 'tcp',
        container: '8080',
        raw: '127.0.0.1:8091:8080',
      },
    ],
  },
  {
    kind: 'port',
    name: '0.0.0.0:8000/tcp',
    detail: '服务 db 在 compose.override.yaml 发布 8000-8002:8000-8002 已被占用',
    ports: [
      {
        file: 'compose.override.yaml',
        service: 'db',
        host: '0.0.0.0',
        port: 8000,
        proto: 'tcp',
        container: '8000-8002',
        raw: '8000-8002:8000-8002',
      },
      {
        file: 'compose.override.yaml',
        service: 'db',
        host: '0.0.0.0',
        port: 8001,
        proto: 'tcp',
        container: '8000-8002',
        raw: '8000-8002:8000-8002',
      },
    ],
  },
]

test('P12 port conflicts become one editable row per compose mapping', async () => {
  const options = await loadBackupOptions()
  const rows = options.portConflictRows(PORT_CONFLICTS)

  assert.equal(rows.length, 3)
  const byService = Object.fromEntries(rows.map((row) => [row.service, row]))
  assert.equal(byService.web.old, '8090')
  assert.deepEqual(byService.web.occupied, [8090])
  // A range is one mapping with two busy numbers, not two rewrites.
  assert.equal(byService.db.old, '8000-8002')
  assert.deepEqual(byService.db.occupied, [8000, 8001])
  // The bind address prefix is kept out of the token, and the host token is
  // still read from the compose spelling.
  assert.equal(byService.api.old, '8091')

  // The long form reports "published: 8090" instead of a colon mapping.
  assert.equal(
    options.hostTokenOf({
      file: 'compose.yaml',
      service: 'web',
      host: '0.0.0.0',
      port: 9000,
      proto: 'tcp',
      container: '80',
      raw: 'published: 9000',
    }),
    '9000',
  )
  // An unreadable spelling is not guessed into an override.
  assert.equal(
    options.hostTokenOf({ file: 'compose.yaml', service: 'x', host: '0.0.0.0', port: 7, proto: 'tcp' }),
    '',
  )

  assert.deepEqual(
    options.busyPorts(PORT_CONFLICTS).map((item) => `${item.host}:${item.port}/${item.proto}`),
    ['0.0.0.0:8090/tcp', '0.0.0.0:8091/tcp', '0.0.0.0:8000/tcp', '0.0.0.0:8001/tcp'],
  )

  // A conflict introduced by the previous attempt's own rewrite still names the
  // original mapping: the preflight probed 18090, but Raw is "8090:80", so the
  // next override has to say old=8090 to reach the same mapping again.
  const rewritten = options.portConflictRows([
    {
      kind: 'port',
      name: '0.0.0.0:18090/tcp',
      detail: 'port_overrides 改写后的端口已被占用：服务 web 0.0.0.0:18090/tcp；请换一个 new 端口',
      ports: [
        {
          file: 'compose.yaml',
          service: 'web',
          host: '0.0.0.0',
          port: 18090,
          proto: 'tcp',
          container: '80',
          raw: '8090:80',
        },
      ],
    },
  ])
  assert.equal(rewritten[0].old, '8090')
  assert.deepEqual(rewritten[0].occupied, [18090])
  const retry = options.planPortOverrides({
    rows: rewritten,
    drafts: { [rewritten[0].key]: '18091' },
    published: [],
    busy: [{ host: '0.0.0.0', port: 18090, proto: 'tcp' }],
  })
  assert.deepEqual(retry.errors, {})
  assert.equal(retry.overrides.length, 1)
  assert.equal(retry.overrides[0].old, '8090')
  assert.equal(retry.overrides[0].new, '18091')

  // A retried restore keeps the port choices it already sent.
  const webRow = rows.find((row) => row.service === 'web')
  assert.deepEqual(
    options.seedPortDrafts(rows, [
      { file: 'compose.yaml', service: 'web', old: '8090', new: '18090' },
    ]),
    { [webRow.key]: '18090' },
  )
})

test('P12 port drafts turn into port_overrides only when they are valid', async () => {
  const options = await loadBackupOptions()
  const rows = options.portConflictRows(PORT_CONFLICTS)
  const [web, api, db] = ['web', 'api', 'db'].map((name) =>
    rows.find((row) => row.service === name),
  )
  const published = PORT_CONFLICTS.flatMap((conflict) => conflict.ports)

  const empty = options.planPortOverrides({ rows, drafts: {}, published })
  assert.deepEqual(empty.missing.sort(), [api.key, db.key, web.key].sort())
  assert.deepEqual(empty.overrides, [])
  assert.deepEqual(empty.errors, {})

  const ok = options.planPortOverrides({
    rows,
    drafts: { [web.key]: '18090', [api.key]: '18091', [db.key]: '18000-18002' },
    published,
  })
  assert.deepEqual(ok.errors, {})
  assert.equal(ok.overrides.length, 3)
  const overrides = Object.fromEntries(ok.overrides.map((item) => [item.service, item]))
  assert.deepEqual(overrides.web, {
    file: 'compose.yaml',
    service: 'web',
    old: '8090',
    new: '18090',
  })
  assert.deepEqual(overrides.api, {
    file: 'compose.yaml',
    service: 'api',
    old: '8091',
    new: '18091',
  })
  // A range mapping keeps its width and moves as one override.
  assert.deepEqual(overrides.db, {
    file: 'compose.override.yaml',
    service: 'db',
    old: '8000-8002',
    new: '18000-18002',
  })

  // Every rule below mirrors an agent check; each would otherwise cost a
  // whole re-upload after the session was claimed.
  const reject = (drafts) =>
    options.planPortOverrides({
      rows,
      drafts: { [web.key]: '18090', [api.key]: '18091', ...drafts },
      published,
    })
  assert.match(reject({ [web.key]: 'abc' }).errors[web.key], /1-65535/)
  assert.match(reject({ [web.key]: '70000' }).errors[web.key], /1-65535/)
  assert.match(reject({ [web.key]: '18090-18091' }).errors[web.key], /长度必须一致/)
  assert.match(reject({ [web.key]: '8090' }).errors[web.key], /不需要改写/)
  // Another mapping of the bundle publishes 8091: rewriting web into it would
  // introduce a duplicate the preflight refuses.
  assert.match(reject({ [web.key]: '8091' }).errors[web.key], /已发布的端口冲突/)
  // 8090 is a port the bundle publishes elsewhere and the preflight found busy.
  assert.match(
    reject({ [web.key]: '18090', [api.key]: '8090' }).errors[api.key],
    /已发布的端口冲突|已被占用/,
  )
  // With no published set, a known busy port is still refused.
  const busyPlan = options.planPortOverrides({
    rows,
    drafts: { [web.key]: '18090', [api.key]: '18090', [db.key]: '18000-18002' },
    published: [],
    busy: options.busyPorts(PORT_CONFLICTS),
  })
  assert.match(busyPlan.errors[api.key], /另一条改写|已被占用/)
  assert.match(reject({ [web.key]: '18090', [api.key]: '18090' }).errors[api.key], /另一条改写/)

  // A range keeps its width when it is the only rewrite.
  const rangePlan = options.planPortOverrides({
    rows,
    drafts: { [web.key]: '18090', [api.key]: '18091', [db.key]: '18000-18001' },
    published,
  })
  assert.match(rangePlan.errors[db.key], /长度必须一致（3 个端口）/)
})

test('P12 random port suggestion stays in range and avoids known ports', async () => {
  const options = await loadBackupOptions()
  const rows = options.portConflictRows(PORT_CONFLICTS)
  const published = PORT_CONFLICTS.flatMap((conflict) => conflict.ports)
  const db = rows.find((row) => row.service === 'db')
  const web = rows.find((row) => row.service === 'web')
  const input = { rows, drafts: {}, published }

  // A seeded pick is deterministic: the lowest candidate that passes the same
  // validation the manual field uses.
  assert.equal(options.randomPortToken(web, input, () => 0), '10000')
  assert.equal(options.randomPortToken(db, input, () => 0), '10000-10002')

  for (let index = 0; index < 200; index += 1) {
    const single = options.randomPortToken(web, input, Math.random)
    const range = options.randomPortToken(db, input, Math.random)
    const singleRange = options.parsePortToken(single)
    const rangeRange = options.parsePortToken(range)
    assert.ok(singleRange, `single suggestion ${single}`)
    assert.equal(singleRange.end, singleRange.start)
    assert.ok(singleRange.start >= 10000 && singleRange.start <= 65535)
    assert.ok(rangeRange, `range suggestion ${range}`)
    assert.equal(rangeRange.end - rangeRange.start, 2)
    assert.ok(rangeRange.start >= 10000 && rangeRange.end <= 65535)
    assert.equal(options.validatePortDraft(web, single, input), '')
    assert.equal(options.validatePortDraft(db, range, input), '')
  }
})

test('P12 conflict gating blocks restore until every conflict is resolvable', async () => {
  const options = await loadBackupOptions()
  const rows = options.portConflictRows(PORT_CONFLICTS)
  const published = PORT_CONFLICTS.flatMap((conflict) => conflict.ports)
  const base = {
    conflicts: PORT_CONFLICTS,
    rows,
    drafts: {},
    published,
    project: 'shop',
    volumePolicy: 'reject',
  }

  const missing = options.restoreBlockers(base)
  assert.equal(missing.length, 3)
  assert.ok(missing.every((item) => /需要填一个新宿主端口/.test(item)))

  const drafts = {}
  for (const row of rows) drafts[row.key] = row.service === 'db' ? '18000-18002' : '18090'
  // Resolve the other rows properly: web/ api get distinct ports.
  drafts[rows.find((row) => row.service === 'web').key] = '18090'
  drafts[rows.find((row) => row.service === 'api').key] = '18091'
  assert.deepEqual(options.restoreBlockers({ ...base, drafts }), [])

  // A volume conflict is only resolved by the skip policy.
  const volume = { kind: 'volume', name: 'demo_dbdata', detail: '卷已存在：demo_dbdata' }
  assert.match(
    options.restoreBlockers({ ...base, drafts, conflicts: [...PORT_CONFLICTS, volume] })[0],
    /跳过已存在的卷/,
  )
  assert.deepEqual(
    options.restoreBlockers({
      ...base,
      drafts,
      volumePolicy: 'skip',
      conflicts: [...PORT_CONFLICTS, volume],
    }),
    [],
  )

  // A project conflict needs a different target name.
  const project = { kind: 'project', name: 'shop', detail: '目标项目目录已存在' }
  assert.match(
    options.restoreBlockers({ ...base, drafts, conflicts: [...PORT_CONFLICTS, project] })[0],
    /换一个名字/,
  )
  assert.deepEqual(
    options.restoreBlockers({ ...base, drafts, project: 'shop2', conflicts: [...PORT_CONFLICTS, project] }),
    [],
  )

  // bind/image/arch cannot be fixed from this form: they stay blockers.
  for (const kind of ['bind', 'image', 'arch']) {
    const other = { kind, name: './data', detail: '目标已存在' }
    const blockers = options.restoreBlockers({ ...base, drafts, conflicts: [...PORT_CONFLICTS, other] })
    assert.equal(blockers.length, 1)
    assert.match(blockers[0], /需要在目标主机手工处理/)
  }

  // Ownership problems block too.
  assert.match(
    options.restoreBlockers({ ...base, drafts, ownershipErrors: ['全局 UID：只能填 0-2147483647 的整数'] })[0],
    /全局 UID/,
  )
})

test('P12 ownership payload carries the global pair and per-target rows', async () => {
  const options = await loadBackupOptions()
  const empty = { uid: '', gid: '' }
  const drafts = {
    global: { uid: '1000', gid: '0' },
    binds: { './data': { uid: '1001', gid: '' }, './empty': { uid: '', gid: '' } },
    volumes: { demo_dbdata: { uid: '', gid: '1002' } },
  }
  const payload = options.ownershipPayload(drafts)
  assert.deepEqual(payload.errors, [])
  // 0 is root, and it is sent; an empty field is absent.
  assert.equal(payload.uid, 1000)
  assert.equal(payload.gid, 0)
  assert.deepEqual(payload.bind_ownership, [{ name: './data', uid: 1001 }])
  assert.deepEqual(payload.volume_ownership, [{ name: 'demo_dbdata', gid: 1002 }])

  // "按归档原样" sends no ownership field at all.
  assert.deepEqual(options.ownershipPayload({ global: empty, binds: {}, volumes: {} }), {
    errors: [],
  })

  const bad = options.ownershipPayload({
    global: { uid: 'abc', gid: '2147483648' },
    binds: {},
    volumes: {},
  })
  assert.equal(bad.uid, undefined)
  assert.equal(bad.gid, undefined)
  assert.equal(bad.errors.length, 2)
  assert.match(bad.errors[0], /0-2147483647/)

  assert.deepEqual(
    options.ownershipDraftsFor({
      binds: [{ source: './data' }],
      volumes: [{ name: 'demo_dbdata' }],
    }),
    {
      global: { uid: '', gid: '' },
      binds: { './data': { uid: '', gid: '' } },
      volumes: { demo_dbdata: { uid: '', gid: '' } },
    },
  )
})

test('docker note, install plan and uninstall result are Arco collapse and steps', () => {
  // The <details> note is an Arco collapse; its header answers Enter and Space
  // the way a <summary> did, because the wrapper adds the key handler Arco
  // 2.59 does not ship.
  const note = read('src/views/docker/components/DockerNote.vue')
  const item = read('src/components/ui/UiCollapseItem.vue')
  assert.match(note, /<UiCollapse class="note">/)
  assert.match(note, /<UiCollapseItem value="note">/)
  assert.doesNotMatch(note, /<details|<summary/)
  assert.match(item, /event\.key !== 'Enter' && event\.key !== ' '/)
  assert.match(item, /header\.click\(\)/)
  assert.match(item, /'aria-controls'/)
  assert.match(item, /'aria-labelledby'/)

  // Both step lists are Arco steps; UiSteps adds the list roles and the
  // current step the <ol> reported by itself.
  const host = read('src/views/docker/components/DockerHostPanel.vue')
  const uninstall = read('src/views/docker/components/DockerUninstallCard.vue')
  const steps = read('src/components/ui/UiSteps.vue')
  for (const source of [host, uninstall]) {
    assert.match(source, /<UiSteps class="steps" direction="vertical" :current="currentStep"/)
    assert.match(source, /:status="STEP_STATUS\[step\.state\] \?\? 'wait'"/)
    assert.match(source, /#description>/)
    assert.doesNotMatch(source, /<ol class="steps">/)
  }
  // The state of a step stays readable: Arco draws it as colour and icon only.
  assert.match(host, /\{\{ step\.state \}\}/)
  assert.match(uninstall, /stepTone\[step\.state\]/)
  assert.match(steps, /'role', 'list'/)
  assert.match(steps, /'role', 'listitem'/)
  assert.match(steps, /'aria-current', 'step'/)
})
// --- 2026-12-13 audit fixes (web-containers) --------------------------------

const TS_ES2020 = { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 }

async function loadCatalog() {
  const { outputText } = ts.transpileModule(read('src/views/docker/catalog.ts'), {
    compilerOptions: TS_ES2020,
  })
  return import(`data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`)
}

// The last path segment of a reference carries at most one colon, and the tag
// after it may not contain one: `nginx:alpine:1.27-alpine` is the shape the
// daemon answers with "invalid reference format".
function assertImageReference(reference, label) {
  const parts = reference.split('@')
  assert.ok(parts.length <= 2, `${label}: at most one digest`)
  if (parts.length === 2) assert.match(parts[1], /^sha256:[0-9a-f]{64}$/, `${label}: digest shape`)
  assert.doesNotMatch(parts[0], /\s/, `${label}: no whitespace`)
  const lastSegment = parts[0].slice(parts[0].lastIndexOf('/') + 1)
  const colons = (lastSegment.match(/:/g) || []).length
  assert.ok(colons <= 1, `${label}: one tag at most in "${lastSegment}"`)
  if (colons === 1) {
    assert.match(lastSegment.slice(lastSegment.indexOf(':') + 1), /^[\w][\w.-]{0,127}$/, `${label}: tag shape`)
  }
}

test('every catalogue pull reference is one the daemon can parse', async () => {
  const { DOCKER_CATALOG, searchCatalog } = await loadCatalog()
  assert.ok(DOCKER_CATALOG.length > 50)
  for (const entry of DOCKER_CATALOG) assertImageReference(entry.pull, entry.name)
  assert.equal(searchCatalog('').length, DOCKER_CATALOG.length)
  assert.equal(searchCatalog('nginx').length > 0, true)
})

test('every catalogue source filter has entries and the dead one is gone', async () => {
  const { DOCKER_CATALOG } = await loadCatalog()
  const tab = read('src/views/docker/components/DockerOnlineImagesTab.vue')
  const sources = [...tab.matchAll(/\{ label: '[^']+', value: '(官方|第三方)' \}/g)].map((m) => m[1])
  assert.equal(sources.length, 2)
  for (const source of sources) {
    assert.ok(DOCKER_CATALOG.some((entry) => entry.source === source), `source ${source} has entries`)
  }
  assert.doesNotMatch(tab, /常用/)
})

test('a catalogue row prefills the pull dialog', () => {
  const modal = read('src/views/docker/components/ImagePullModal.vue')
  const tab = read('src/views/docker/components/DockerOnlineImagesTab.vue')
  assert.match(modal, /initialReference\?: string/)
  assert.match(modal, /if \(open\) reference\.value = props\.initialReference \?\? ''/)
  assert.match(tab, /pullTarget\.value = entry\.pull/)
  assert.match(tab, /:initial-reference="pullTarget"/)
})

test('the overview reloads its host snapshot with the page token', () => {
  const overview = read('src/views/docker/components/DockerOverviewTab.vue')
  const panels = read('src/views/docker/DockerTabPanels.vue')
  assert.match(overview, /refreshToken\?: number/)
  assert.match(overview, /watch\(\s*\(\) => props\.refreshToken,\s*\(\) => retryCounts\(\),\s*\)/)
  assert.match(panels, /<DockerOverviewTab[\s\S]*?:refresh-token="refreshToken"/)
  // The refresh control is not hidden inside the error-only template any more.
  const start = overview.indexOf('<template v-if="countError">')
  const end = overview.indexOf('</template>', start)
  assert.ok(start >= 0 && end > start)
  assert.doesNotMatch(overview.slice(start, end), /retryCounts/)
  assert.match(overview, /countError \? '重试' : '刷新'/)
})

test('build and load stop polling and uploads on unmount and never start afterwards', () => {
  const build = read('src/views/docker/components/ImageBuildEntry.vue')
  const load = read('src/views/docker/components/ImageLoadEntry.vue')
  const push = read('src/views/docker/components/ImagePushModal.vue')
  for (const source of [build, load]) {
    assert.match(source, /onBeforeUnmount\(\(\) => \{/)
    assert.match(source, /unmounted = true/)
    assert.match(source, /controller\?\.abort\(\)/)
  }
  assert.match(build, /stopTimer\(\)\s*controller\?\.abort\(\)/)
  assert.match(build, /if \(unmounted\) return\s*progress\.value = await buildImage\(/)
  assert.match(load, /if \(unmounted\) return\s*phase\.value = 'loading'/)
  // Reopening re-attaches to a job the agent is still running.
  assert.match(build, /async function attachRunning/)
  assert.match(build, /const status = await getBuildStatus\(\)/)
  assert.match(build, /if \(!status\.running\) return/)
  assert.match(push, /async function attachRunning/)
  assert.match(push, /const status = await getPushStatus\(\)/)
  assert.match(push, /if \(!status\.running\) return/)
  assert.match(push, /onBeforeUnmount\(stopTimer\)/)
})

test('image export, import and stats wait at least as long as the panel', () => {
  const api = read('src/api/docker.ts')
  assert.match(api, /const IMAGE_IO_TIMEOUT_MS = 6 \* 60_000/)
  assert.match(api, /const STATS_TIMEOUT_MS = 40_000/)
  assert.match(
    api,
    /'\/api\/v1\/images\/save',\s*\{ method: 'POST', body: JSON\.stringify\(\{ reference \}\) \},\s*IMAGE_IO_TIMEOUT_MS,/,
  )
  assert.match(api, /'\/api\/docker\/images\/load',[\s\S]*?IMAGE_IO_TIMEOUT_MS,/)
  assert.match(api, /\$\{encodeURIComponent\(id\)\}\/stats\$\{query\}`,\s*\{\},\s*STATS_TIMEOUT_MS,/)
  // The dialogs say what the wait really is.
  assert.match(read('src/views/docker/components/ImageLoadEntry.vue'), /最长约 5 分钟/)
  assert.match(read('src/views/docker/components/ImageRowMenu.vue'), /最长约 5 分钟/)
})

test('stats refresh bypasses the agent cache and proxy failures are explained', async () => {
  const calls = []
  globalThis.__dockerApiCalls = calls
  const mod = await loadDockerApi(`export function request(path, init, timeoutMs) {
  globalThis.__dockerApiCalls.push({ path, init, timeoutMs })
  return Promise.resolve({ ok: true, data: {} })
}`)
  await mod.getContainerStats('abc')
  await mod.getContainerStats('abc', true)
  assert.equal(calls[0].path, '/api/v1/containers/abc/stats')
  assert.equal(calls[1].path, '/api/v1/containers/abc/stats?refresh=1')
  assert.equal(calls[0].timeoutMs, 40_000)

  const modal = read('src/views/docker/components/ContainerStatsModal.vue')
  assert.match(modal, /getContainerStats\(container\.id, refresh\)/)
  assert.match(modal, /@click="load\(true\)"/)
  assert.match(modal, /强制重新采样/)

  const timeout = mod.describeDockerError(
    new mod.ApiError(504, 'upstream_timeout', 'the node agent did not answer in time'),
  )
  assert.match(timeout, /面板等待节点 agent 超时/)
  assert.match(timeout, /the node agent did not answer in time/)
  assert.match(mod.describeDockerError(new mod.ApiError(502, 'proxy_failed', 'boom')), /转发/)
  assert.match(mod.describeDockerError(new mod.ApiError(503, 'agent_api_unavailable', 'boom')), /agent API 不可用/)
})

const BULK_VUE_STUB = `export function ref(value) { return { value } }
export function computed(read) { return { get value() { return read() } } }
export function watch() {}
`

const BULK_API_STUB = `export function describeDockerError(error) { return String((error && error.message) || error) }
export const runContainerAction = (...args) => globalThis.__bulkApi.runContainerAction(...args)
`

const BULK_UI_STUB = `export const toast = {
  success: (text) => globalThis.__bulkToasts.push(['success', text]),
  warning: (text) => globalThis.__bulkToasts.push(['warning', text]),
}
`

async function loadBulk() {
  let source = read('src/views/docker/useContainerBulk.ts')
  source = source.replace(/^import[\s\S]*?from\s*'vue'\s*$/m, '')
  source = source.replace(/^import[\s\S]*?from\s*'\.\.\/\.\.\/api\/docker'\s*$/m, '')
  source = source.replace(/^import[\s\S]*?from\s*'\.\.\/\.\.\/components\/ui'\s*$/m, '')
  const { outputText } = ts.transpileModule(source, { compilerOptions: TS_ES2020 })
  assert.doesNotMatch(outputText, /^\s*import\s/m)
  const code = BULK_VUE_STUB + BULK_API_STUB + BULK_UI_STUB + outputText
  return import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
}

test('a canceled bulk run reports only what it really dispatched', async () => {
  const mod = await loadBulk()
  const toasts = []
  globalThis.__bulkToasts = toasts
  const containers = {
    value: Array.from({ length: 10 }, (_, index) => ({
      id: `c${index}`,
      name: `web-${index}`,
      state: 'exited',
    })),
  }
  let calls = 0
  const bulk = mod.useContainerBulk({ containers, reload: async () => {}, onChanged: () => {} })
  globalThis.__bulkApi = {
    runContainerAction: async (id, action) => {
      calls += 1
      if (calls === 2) throw new Error('boom')
      // 停止剩余 is clicked while the fourth request is in flight.
      if (calls === 4) bulk.cancelRequested.value = true
      return { id, action }
    },
  }
  bulk.selected.value = containers.value.map((item) => item.id)
  await bulk.run('start')

  assert.equal(calls, 4, 'nothing is dispatched after the cancel')
  assert.equal(bulk.succeeded.value, 3)
  assert.equal(bulk.failed.value, 1)
  assert.equal(bulk.done.value, 4)
  assert.equal(bulk.canceled.value, true)
  assert.deepEqual(toasts, [['warning', '启动完成：成功 3，失败 1，跳过 0，未处理 6']])
  assert.equal(bulk.selected.value.length, 10, 'the selection survives so the bar shows what is left')
})

const PULL_VUE_STUB = `export function ref(value) { return { value } }
export function onBeforeUnmount() {}
`

const PULL_API_STUB = `export function describeDockerError(error) { return String((error && error.message) || error) }
export const startImagePull = (...args) => globalThis.__pullApi.startImagePull(...args)
export const getImagePullStatus = (...args) => globalThis.__pullApi.getImagePullStatus(...args)
export const cancelImagePull = (...args) => globalThis.__pullApi.cancelImagePull(...args)
`

async function loadPull() {
  let source = read('src/views/docker/useImagePull.ts')
  source = source.replace(/^import[\s\S]*?from\s*'vue'\s*$/m, '')
  source = source.replace(/^import[\s\S]*?from\s*'\.\.\/\.\.\/api\/docker'\s*$/m, '')
  const { outputText } = ts.transpileModule(source, { compilerOptions: TS_ES2020 })
  assert.doesNotMatch(outputText, /^\s*import\s/m)
  const code = PULL_VUE_STUB + PULL_API_STUB + outputText
  return import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
}

test('a failed pull status read never leaves only a cancel button', async () => {
  const mod = await loadPull()
  // The composable polls through window.setInterval; fire the first tick now.
  globalThis.window = {
    setInterval: (fn) => {
      void fn()
      return 1
    },
    clearInterval: () => {},
  }
  globalThis.__pullApi = {
    startImagePull: async () => ({
      reference: 'nginx:1',
      running: true,
      done: false,
      failed: false,
      canceled: false,
      phase: 'downloading',
      percent: 10,
      layers_total: 1,
      layers_done: 0,
      bytes_current: 0,
      bytes_total: 0,
    }),
    getImagePullStatus: async () => {
      throw new Error('network down')
    },
  }
  try {
    const pull = mod.useImagePull(() => {})
    await pull.start('nginx:1')
    await new Promise((resolve) => setTimeout(resolve, 0))
    assert.equal(pull.busy.value, false)
    assert.equal(pull.progress.value.running, false, 'the stale running flag is cleared')
    assert.match(pull.error.value, /network down/)
  } finally {
    delete globalThis.window
  }
})

test('a dialog that stays open reports a failure once', () => {
  for (const file of [
    'ContainerRenameModal.vue',
    'CreateContainerModal.vue',
    'DockerPruneEntry.vue',
    'ImageRowMenu.vue',
    'ImagePushModal.vue',
    'ImageBuildEntry.vue',
    'ImageLoadEntry.vue',
    'DockerImagesTab.vue',
    'DockerOnlineImagesTab.vue',
  ]) {
    const source = read(`src/views/docker/components/${file}`)
    assert.doesNotMatch(source, /toast\.error/, `${file} keeps the inline alert only`)
  }
  // The container tab keeps its row-level toast and drops the dialog one.
  const tab = read('src/views/docker/components/DockerContainersTab.vue')
  assert.match(tab, /toast\.error\(`操作容器失败/)
  assert.doesNotMatch(tab, /removeError\.value = describeDockerError\(e\)\s*toast\.error/)
  // Success toasts are untouched.
  assert.match(read('src/views/docker/components/ContainerRenameModal.vue'), /toast\.success/)
  assert.match(read('src/views/docker/components/DockerPruneEntry.vue'), /toast\.success/)
})

test('a multi-tag image lets the operator choose the tag to delete', () => {
  const rows = read('src/views/docker/components/ImageRowMenu.vue')
  assert.match(rows, /const removeTarget = ref\(''\)/)
  assert.match(rows, /const tagOptions = computed\(/)
  assert.match(rows, /v-if="tagOptions\.length > 1"/)
  assert.match(rows, /@change="\(v\) => chooseRemoveTarget\(String\(v\)\)"/)
  assert.match(rows, /removeTarget\.value = reference\.value/)
  assert.match(rows, /removeDockerImage\(target, typedValue\.trim\(\), force\)/)
  assert.match(rows, /:expected="removeTarget"/)
  assert.match(rows, /typedValue\.trim\(\) !== target/)
})

test('async progress and log panes are announced and keyboard reachable', () => {
  const logs = read('src/views/docker/components/ContainerLogsModal.vue')
  assert.match(
    logs,
    /class="log-shell"\s*role="log"\s*aria-live="polite"\s*aria-label="容器日志"\s*tabindex="0"/,
  )
  assert.match(logs, /<div class="meta" aria-live="polite">/)
  for (const file of ['ImagePullModal.vue', 'ImagePushModal.vue', 'ImageBuildEntry.vue', 'ImageLoadEntry.vue']) {
    const source = read(`src/views/docker/components/${file}`)
    assert.match(source, /aria-live="polite"/, file)
  }
  assert.match(read('src/views/docker/components/ImageBuildEntry.vue'), /<pre class="log" tabindex="0">/)
  assert.match(
    read('src/views/docker/components/ImageLoadEntry.vue'),
    /<pre v-if="result\?\.output" class="log" tabindex="0">/,
  )
})

test('a catalogue pull tells the page the image list changed', () => {
  const tab = read('src/views/docker/components/DockerOnlineImagesTab.vue')
  const panels = read('src/views/docker/DockerTabPanels.vue')
  assert.match(tab, /defineEmits<\{ \(e: 'changed'\): void \}>\(\)/)
  assert.match(tab, /resetPull\(\)[\s\S]*?emit\('changed'\)/)
  assert.match(panels, /<DockerOnlineImagesTab @changed="emit\('changed'\)" \/>/)
})

test('the create form says why an out-of-range limit disables submit', () => {
  const form = read('src/views/docker/components/SingleContainerForm.vue')
  assert.match(form, /const memoryError = computed/)
  assert.match(form, /const cpuError = computed/)
  assert.match(form, /内存上限至少 6 MiB/)
  assert.match(form, /内存上限最大 1 TiB/)
  assert.match(form, /CPU 上限至少 0\.01 核/)
  assert.match(form, /CPU 上限最大 64 核/)
  assert.match(form, /:validate-status="memoryError \|\| !limitsPaired \? 'error' : undefined"/)
  assert.match(form, /:validate-status="cpuError \|\| !limitsPaired \? 'error' : undefined"/)
  assert.match(form, /limitsPaired\.value && memoryError\.value === '' && cpuError\.value === ''/)
})

test('the push dialog drops a saved registry when the target host changes', async () => {
  const push = read('src/views/docker/components/ImagePushModal.vue')
  assert.match(push, /const hostMismatch = computed/)
  assert.match(push, /referenceHost\(pushRef\.value\) !== savedRegistryHost\(item\)/)
  assert.match(push, /watch\(hostMismatch, \(mismatch\) => \{[\s\S]*?registryId\.value = ''/)
  assert.match(push, /if \(!ref \|\| busy\.value \|\| hostMismatch\.value\) return/)
  assert.match(push, /:disabled="!pushRef\.trim\(\) \|\| hostMismatch"/)
  assert.match(push, /reselectNotice/)

  // The comparison is the same host normalization the preselect uses.
  const source = read('src/api/dockerRegistries.ts').replace(
    /import\s*\{[^}]*\}\s*from\s*'\.\.\/api'/,
    'export function request() { throw new Error("not used") }',
  )
  const { outputText } = ts.transpileModule(source, { compilerOptions: TS_ES2020 })
  assert.doesNotMatch(outputText, /^\s*import\s/m)
  const mod = await import(`data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`)
  const saved = 'registry.example.com'
  assert.equal(mod.registryHost('registry.example.com/team/app:1.0'), saved)
  assert.equal(mod.registryHost(saved), saved)
  assert.notEqual(mod.registryHost('other.example.com/team/app:1.0'), saved)
  assert.equal(mod.registryHost('index.docker.io/library/nginx:1'), 'docker.io')
})

// The two sides of the push credential check live in ImagePushModal: a
// reference's real host (Hub short names resolve to docker.io) and a saved
// row's own host (a single-label row matches nothing). Both are pure, so the
// component's script runs here against vue stubs next to the real
// dockerRegistries helper.
const PUSH_VUE_STUB = `export function defineProps() { return { image: '' } }
export function defineModel() { return { value: false } }
export function defineEmits() { return () => {} }
export function ref(value) { return { value } }
export function computed(read) { return { get value() { return read() } } }
export function watch() {}
export function onBeforeUnmount() {}
`

async function loadPushHelpers() {
  const compile = (code) => ts.transpileModule(code, { compilerOptions: TS_ES2020 }).outputText
  const registries = compile(
    read('src/api/dockerRegistries.ts').replace(
      /import\s*\{[^}]*\}\s*from\s*'\.\.\/api'/,
      'export function request() { throw new Error("not used") }',
    ),
  )
  const source = read('src/views/docker/components/ImagePushModal.vue')
  const open = source.indexOf('<script setup lang="ts">') + '<script setup lang="ts">'.length
  const close = source.indexOf('</script>')
  assert.ok(open > 0 && close > open, 'the push dialog has a script block')
  const body = source
    .slice(open, close)
    .replace(/^import[\s\S]*?from\s*'vue'\s*$/m, '')
    .replace(/^import[\s\S]*?from\s*'\.\.\/\.\.\/\.\.\/api\/docker'\s*$/m, '')
    .replace(/^import[\s\S]*?from\s*'\.\.\/\.\.\/\.\.\/api\/dockerRegistries'\s*$/m, '')
    .replace(/^import[\s\S]*?from\s*'\.\.\/\.\.\/\.\.\/components\/ui'\s*$/m, '')
  const compiled = compile(body)
  assert.doesNotMatch(compiled, /^\s*import\s/m)
  const code = `${PUSH_VUE_STUB}${registries}${compiled}\nexport { referenceHost, savedRegistryHost }\n`
  return import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
}

test('push credentials compare the reference host with the saved registry host', async () => {
  const { referenceHost, savedRegistryHost } = await loadPushHelpers()
  const hub = { id: 'hub', url: 'docker.io', name: 'Hub', username: 'u', has_password: true }
  const example = { id: 'ex', url: 'registry.example.com', name: 'ex', username: 'u', has_password: true }
  const single = { id: 'one', url: 'myregistry', name: 'one', username: 'u', has_password: true }

  // A Docker Hub short name reaches docker.io, so a saved Hub row matches it
  // (preselectable, never dropped).
  assert.equal(referenceHost('myuser/app:1.0'), 'docker.io')
  assert.equal(savedRegistryHost(hub), 'docker.io')
  assert.equal(referenceHost('myuser/app:1.0'), savedRegistryHost(hub))
  // The same reference must not pick up another registry's credential.
  assert.notEqual(referenceHost('myuser/app:1.0'), savedRegistryHost(example))

  // Qualified references and Hub aliases keep registryHost's normalization.
  assert.equal(referenceHost('registry.example.com/team/app:1.0'), 'registry.example.com')
  assert.equal(referenceHost('registry.example.com/team/app:1.0'), savedRegistryHost(example))
  assert.equal(referenceHost('index.docker.io/library/nginx:1'), 'docker.io')
  assert.equal(referenceHost('localhost:5000/app:1'), 'localhost:5000')
  // No slash at all is a Hub name plus a tag, never a host.
  assert.equal(referenceHost('nginx:1.27'), 'docker.io')
  assert.equal(savedRegistryHost({ ...example, url: 'https://registry.example.com' }), 'registry.example.com')

  // A single-label registry row keeps '': it matches no reference, so its
  // credential is never injected.
  assert.equal(savedRegistryHost(single), '')
  for (const reference of [
    'myuser/app:1.0',
    'nginx:1.27',
    'registry.example.com/team/app:1.0',
    'localhost:5000/app:1',
  ]) {
    assert.notEqual(referenceHost(reference), savedRegistryHost(single), reference)
  }

  // Both the preselect and the guard use the two sides.
  const push = read('src/views/docker/components/ImagePushModal.vue')
  assert.match(push, /const host = referenceHost\(pushRef\.value\)/)
  assert.match(push, /savedRegistryHost\(item\) === host/)
  assert.match(push, /referenceHost\(pushRef\.value\) !== savedRegistryHost\(item\)/)
})
