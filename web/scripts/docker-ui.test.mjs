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

  assert.match(api, /request<DockerStatus>\('\/api\/docker\/status'/)
  assert.match(api, /new URLSearchParams\(\{ all: all \? '1' : '0' \}\)/)
  assert.match(api, /\/api\/docker\/containers\?\$\{query\.toString\(\)\}/)
  assert.match(api, /\/api\/docker\/containers\/\$\{encodeURIComponent\(id\)\}/)
  assert.match(api, /\/api\/docker\/containers\/\$\{encodeURIComponent\(id\)\}\/\$\{action\}/)
  assert.match(api, /\/api\/docker\/containers\/\$\{encodeURIComponent\(id\)\}\/logs\?\$\{query\.toString\(\)\}/)
  assert.match(api, /\/api\/docker\/containers\/\$\{encodeURIComponent\(id\)\}\/stats/)
  assert.match(api, /request<DockerImageList>\('\/api\/docker\/images'/)
  assert.match(api, /'\/api\/docker\/images\/pull'/)
  assert.match(api, /JSON\.stringify\(\{ reference \}\)/)
  assert.match(api, /\/api\/docker\/images\/\$\{encodeURIComponent\(reference\)\}\?\$\{query\.toString\(\)\}/)
  assert.match(api, /\/api\/docker\/images\/prune\?\$\{query\.toString\(\)\}/)
  assert.match(api, /request<DockerNetworkList>\('\/api\/docker\/networks'/)
  assert.match(api, /request<DockerComposeList>\('\/api\/docker\/compose'/)
  assert.match(api, /\/api\/docker\/compose\/\$\{encodeURIComponent\(project\)\}\/\$\{action\}\?\$\{query\.toString\(\)\}/)

  assert.match(api, /method: 'POST'/)
  assert.match(api, /method: 'DELETE'/)
  assert.match(api, /query\.set\('force', '1'\)/)
  assert.match(api, /new URLSearchParams\(\{ confirm \}\)/)
  assert.match(api, /new URLSearchParams\(\{ tail: String\(tail\) \}\)/)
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
  assert.match(confirm, /typed\.value\.trim\(\) === props\.expected/)
  assert.match(confirm, /:disabled="!ready"/)
  assert.match(confirm, /emit\('confirm', force\.value, typed\.value\.trim\(\)\)/)
  assert.match(confirm, /此操作不可撤销/)

  const containers = read('src/views/docker/components/DockerContainersTab.vue')
  assert.match(containers, /:expected="removeTarget\?\.name \?\? ''"/)
  assert.match(containers, /removeContainer\(target\.id, typedValue, force\)/)
  assert.match(containers, /:error="removeError"/)

  const images = read('src/views/docker/components/DockerImagesTab.vue')
  assert.match(images, /:expected="removeReference"/)
  assert.match(images, /removeImage\(removeReference\.value, typedValue, force\)/)
  assert.match(images, /expected="PRUNE"/)
  assert.match(images, /pruneImages\(confirm\)/)
  assert.match(images, /submitPrune\(_force: boolean, confirm: string\)/)

  const compose = read('src/views/docker/components/DockerComposeTab.vue')
  assert.match(compose, /:expected="confirmTarget\?\.name \?\? ''"/)
  assert.match(compose, /composeAction\(project\.name, confirmAction\.value, typedValue\)/)
})

test('docker page has four URL-backed tabs, status gates and disabled setup', () => {
  const page = read('src/views/docker/index.vue')
  for (const key of ['overview', 'containers', 'images', 'networks', 'compose']) {
    assert.match(page, new RegExp(`key: '${key}'`))
  }
  assert.match(page, /route\.query\.tab/)
  assert.match(page, /<UiPageTabs/)
  assert.match(page, /main-content/)
  assert.match(page, /session\.user\?\.role === 'admin'/)
  assert.match(page, /async function loadStatus\(\) \{\s*if \(!isAdmin\.value[^{]*return/)
  assert.match(page, /if \(!admin\) \{[\s\S]*?return/)
  assert.match(page, /当前账号不会发起任何\s*Docker 请求/)
  assert.match(page, /v-if="!status\.enabled"/)
  assert.match(page, /Docker 管理默认关闭/)
  assert.match(page, /panel\.yaml/)
  assert.match(page, /SAOPANEL_DOCKER_ENABLED/)
  assert.match(page, /SAOPANEL_DOCKER_SOCKET/)
  assert.match(page, /SAOPANEL_DOCKER_ALLOW_ALL/)
  assert.match(page, /v-else-if="!status\.available"/)
  assert.match(page, /status\.reason_code/)
  assert.match(page, /status\.reason/)
  assert.doesNotMatch(page, /listContainers|listImages|listNetworks|listComposeProjects/)
})

test('docker overview is a dense resource workbench', () => {
  const overview = read('src/views/docker/components/DockerOverviewTab.vue')
  const containers = read('src/views/docker/components/DockerContainersTab.vue')
  const card = read('src/views/docker/components/ContainerCard.vue')

  assert.match(overview, /<section class="resource-section"/)
  assert.match(overview, /label: '运行中'/)
  assert.match(overview, /label: '已停止'/)
  assert.match(overview, /grid-template-columns: repeat\(auto-fit, minmax\(156px, 1fr\)\)/)
  assert.match(overview, /overflow: hidden/)
  assert.match(containers, /repeat\(auto-fill, minmax\(250px, 1fr\)\)/)
  assert.match(card, /padding: var\(--sp-12\)/)
})

test('container table switches to priority columns on a phone', () => {
  const table = read('src/views/docker/components/ContainerTable.vue')
  const more = read('src/views/docker/components/ContainerMoreModal.vue')

  assert.match(table, /mobileColumns/)
  assert.match(table, /title: '容器'[\s\S]*?title: '状态'[\s\S]*?title: '操作'/)
  assert.match(table, /scrollX/)
  assert.match(table, /v-if="compact"[\s\S]*?管理/)
  assert.match(more, /emit\('logs'/)
  assert.match(more, /emit\('lifecycle'/)
  assert.match(more, /停止容器/)
  assert.match(more, /启动容器/)
})

test('all containers keep log and resource entries; 403 shows inside each modal', () => {
  const table = read('src/views/docker/components/ContainerTable.vue')
  assert.match(table, /@click="emit\('logs', record\)"/)
  assert.match(table, /@click="emit\('more', record\)"/)
  assert.match(table, /container\.state === 'paused'/)
  assert.doesNotMatch(table, /allowlist|permission_denied/i)

  const more = read('src/views/docker/components/ContainerMoreModal.vue')
  assert.match(more, /查看详情/)
  assert.match(more, /资源占用/)
  assert.match(more, /删除容器/)

  for (const file of ['ContainerLogsModal.vue', 'ContainerStatsModal.vue']) {
    const modal = read(`src/views/docker/components/${file}`)
    assert.match(modal, /isDockerPermissionDenied/)
    assert.match(modal, /describeDockerError/)
    assert.match(modal, /容器不在白名单内/)
    assert.match(modal, /docker\.allowed_containers/)
    assert.match(modal, /写操作受 docker\.allowed_containers|限制。请管理员/)
  }

  const actions = read('src/views/docker/components/DockerContainersTab.vue')
  assert.match(actions, /actionError\.value = `\$\{container\.name\}：\$\{describeDockerError\(e\)\}`/)
  assert.match(actions, /toast\.error\(`操作容器失败/)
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
    /<div class="filter-field">\s*<UiSelect v-model="stateFilter" :options="filterOptions" \/>/,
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
    /<div class="tail-field">\s*<UiSelect v-model="tail" :options="tailOptions" \/>/,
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

test('container, image and network lists are server-paged and searched', () => {
  const api = read('src/api/docker.ts')
  assert.match(api, /export interface DockerListOptions/)
  assert.match(api, /query\.set\('q', q\)/)
  assert.match(api, /query\.set\('state', options\.state\)/)
  assert.match(api, /query\.set\('limit', String\(options\.limit\)\)/)
  assert.match(api, /query\.set\('offset', String\(options\.offset\)\)/)
  assert.match(api, /has_more: boolean/)
  assert.match(api, /total: number/)
  assert.match(api, /listImagesPage/)
  assert.match(api, /listNetworksPage/)

  const containers = read('src/views/docker/components/DockerContainersTab.vue')
  assert.match(containers, /useContainerList\(\)/)
  assert.match(containers, /loadMore/)
  assert.match(containers, /搜索名称、镜像或 Compose/)
  assert.match(containers, /state: stateFilter/)
  assert.doesNotMatch(containers, /const filtered = computed\(\(\) => \{\s*const needle/)

  const images = read('src/views/docker/components/DockerImagesTab.vue')
  assert.match(images, /listImagesPage/)
  assert.match(images, /加载更多/)

  const networks = read('src/views/docker/components/DockerNetworksTab.vue')
  assert.match(networks, /listNetworksPage/)
  assert.match(networks, /加载更多/)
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
