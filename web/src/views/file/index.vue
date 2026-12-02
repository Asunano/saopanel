<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { FileEntry } from '../../api/file'
import { EmptyState, PageHeader, PageShell, UiAlert, UiButton, toast } from '../../components/ui'
import { session } from '../../state'
import FileCompressModal from './components/FileCompressModal.vue'
import FileDeleteModal from './components/FileDeleteModal.vue'
import FileEditorModal from './components/FileEditorModal.vue'
import FileExtractModal from './components/FileExtractModal.vue'
import FilePermissionModal from './components/FilePermissionModal.vue'
import FileSearchBar from './components/FileSearchBar.vue'
import FileSearchResults from './components/FileSearchResults.vue'
import FileTable from './components/FileTable.vue'
import FileTree from './components/FileTree.vue'
import FileToolbar from './components/FileToolbar.vue'
import FileTrashModal from './components/FileTrashModal.vue'
import FileWorkspaceTabs from './components/FileWorkspaceTabs.vue'
import PathDialog from './components/PathDialog.vue'
import { useFileBrowser, type PathDialogKind } from './useFileBrowser'
import { useFileTrash } from './useFileTrash'
import { useFileWorkspaceTabs } from './useFileWorkspaceTabs'
import './index.css'

const isAdmin = computed(() => session.user?.role === 'admin')
const browser = useFileBrowser()
const route = useRoute()
const router = useRouter()
const initialPath = typeof route.query.path === 'string' ? route.query.path : ''
let initialSync = true
const {
  roots,
  rootsLoaded,
  rootsError,
  currentDir,
  pathInput,
  entries,
  loading,
  error,
  busy,
  writable,
  breadcrumbs,
  currentRoot,
  uploadProgress,
  uploadName,
  uploadIndex,
  uploadCount,
  searchRoot,
  searchQuery,
  searchResult,
  searchLoading,
  searchError,
  editing,
  dialog,
  deleting,
  selected,
} = browser
const trash = useFileTrash(() => browser.refresh())
const workspaceTabs = useFileWorkspaceTabs(currentDir, roots, currentRoot, navigateTo)
const dialogOpen = ref(false)
const editorOpen = ref(false)
const deleteOpen = ref(false)
const permissionOpen = ref(false)
const permissionEntry = ref<FileEntry | null>(null)
const compressOpen = ref(false)
const extractOpen = ref(false)
const extractTarget = ref<FileEntry | null>(null)
const trashOpen = ref(false)
const fileView = ref<'list' | 'grid'>('list')
const emptyUpload = ref<HTMLInputElement | null>(null)
const editingWritable = computed(() => !!editing.value && browser.writableAt(editing.value.path))
onMounted(() => {
  if (!isAdmin.value) return
  void browser.start(initialPath).finally(() => {
    initialSync = false
  })
})
watch(currentDir, (dir) => {
  if (!dir) return
  searchRoot.value = dir
  if (route.query.path === dir) return
  const update = { query: { ...route.query, path: dir } }
  void (initialSync ? router.replace(update) : router.push(update))
})
watch(
  () => route.query.path,
  (value) => {
    if (!isAdmin.value) return
    const path = typeof value === 'string' ? value : ''
    if (!path) {
      const root = roots.value.find((item) => item.write) ?? roots.value[0]
      if (root && root.path !== currentDir.value) void browser.load(root.path)
      return
    }
    if (path === currentDir.value) return
    void browser.load(path)
  },
)
function navigateTo(path: string) {
  if (path === currentDir.value && route.query.path === path) return
  void browser.load(path)
}

function dropFiles(files: File[]) {
  if (writable.value) void browser.uploadMany(files)
}

function uploadFiles(files: File[]) {
  if (writable.value) void browser.uploadMany(files)
}

function requestUpload() {
  if (writable.value) emptyUpload.value?.click()
}

function onEmptyUpload(event: Event) {
  const input = event.target as HTMLInputElement
  uploadFiles(Array.from(input.files ?? []))
  input.value = ''
}

function navigate() {
  navigateTo(pathInput.value)
}

function openEntry(entry: FileEntry) {
  if (entry.dir) {
    navigateTo(entry.path)
    return
  }
  editing.value = entry
  editorOpen.value = true
}

function openDialog(kind: PathDialogKind, entry: FileEntry | null) {
  browser.openDialog(kind, entry)
  dialogOpen.value = true
}

function startDelete(entry: FileEntry) {
  deleting.value = entry
  deleteOpen.value = true
}

function openPermission(entry: FileEntry) {
  permissionEntry.value = entry
  permissionOpen.value = true
}

function openExtract(entry: FileEntry) {
  extractTarget.value = entry
  extractOpen.value = true
}

async function submitPermission(value: { mode: string; user: string; group: string }) {
  const entry = permissionEntry.value
  if (!entry) return
  if (!(await browser.chmod(entry, value.mode))) return
  if (value.user || value.group) {
    if (!(await browser.chown(entry, value.user, value.group))) return
  }
  permissionOpen.value = false
}

async function submitCompress(value: { dest: string; format: string }) {
  if (!(await browser.compressSelected(value.dest, value.format))) return
  compressOpen.value = false
  browser.clearSelection()
}

async function submitExtract(dest: string) {
  const entry = extractTarget.value
  if (!entry || !(await browser.extract(entry, dest))) return
  extractOpen.value = false
  extractTarget.value = null
}

async function submitDialog(value: string) {
  const { kind, entry } = dialog.value
  let ok = false
  if (kind === 'mkdir') ok = await browser.mkdir(value)
  else if (kind === 'rename' && entry) ok = await browser.rename(entry, value)
  else if (kind === 'copy' && entry) ok = await browser.copy(entry, value)
  else if (kind === 'move' && entry) ok = await browser.move(entry, value)
  if (ok) dialogOpen.value = false
}

async function submitDelete() {
  if (deleting.value && (await browser.remove(deleting.value))) deleteOpen.value = false
}

function closeEditor() {
  editorOpen.value = false
  editing.value = null
}

function onSaved() {
  toast.success('保存成功')
  closeEditor()
  void browser.refresh()
}
</script>

<template>
  <PageShell fill>
    <PageHeader compact title="文件" description="浏览、预览、编辑面板允许范围内的文件；写操作经审批与快照，可审计、可回溯。" />

    <UiAlert v-if="!isAdmin" type="warning" title="仅管理员可用">
      文件管理只对管理员开放；当前账号不会发起任何文件请求。
    </UiAlert>

    <template v-else>
      <FileWorkspaceTabs v-if="workspaceTabs.tabs.value.length" :tabs="workspaceTabs.tabs.value" :active="currentDir"
        @select="navigateTo" @close="workspaceTabs.close" @add="workspaceTabs.openRoot" />
      <div class="file-workspace">
        <aside class="file-tree-pane" aria-label="目录树">
          <FileTree :roots="roots" :current-dir="currentDir" @select="navigateTo" />
        </aside>

        <div class="file-main">
          <section class="file-toolbar-panel" aria-label="文件工具栏">
            <FileToolbar
              v-model:path="pathInput"
              :roots="roots"
              :current-dir="currentDir"
              :root-path="currentRoot?.path ?? ''"
              :breadcrumbs="breadcrumbs"
              :writable="writable"
              :loading="loading"
              :busy="busy"
              :upload-progress="uploadProgress"
              :upload-name="uploadName"
              :upload-index="uploadIndex"
              :upload-count="uploadCount"
              :selected-count="selected.length"
              :view="fileView"
              @navigate="navigate"
              @up="browser.goUp()"
              @refresh="browser.refresh()"
              @mkdir="openDialog('mkdir', null)"
              @upload="uploadFiles"
              @root="navigateTo($event)"
              @crumb="navigateTo($event)"
              @compress="compressOpen = true"
              @trash="trashOpen = true"
              @view="fileView = $event"
            >
              <template #search>
                <FileSearchBar
                  v-model:root="searchRoot"
                  v-model:query="searchQuery"
                  :loading="searchLoading"
                  @search="browser.search()"
                  @clear="browser.clearSearch()"
                  @use-current="searchRoot = currentDir"
                />
              </template>
            </FileToolbar>
          </section>

          <UiAlert v-if="rootsError" type="error" title="无法读取允许访问的目录">
            <div class="roots-error">
              <span>{{ rootsError }}</span>
              <UiButton size="small" @click="browser.retryRoots()">重新读取目录</UiButton>
            </div>
          </UiAlert>
          <UiAlert v-else-if="rootsLoaded && roots.length === 0 && !rootsError" type="warning">
            <div class="roots-error">
              <span>安全策略没有配置可浏览的目录，请检查 panel.yaml 的 policy 段落。</span>
              <UiButton size="small" @click="browser.retryRoots()">重新读取目录</UiButton>
            </div>
          </UiAlert>

          <section class="file-list-panel" :aria-label="searchResult || searchError ? '搜索结果' : '文件列表'">
            <header class="file-list-head">
              <h2 class="file-list-title">
                {{ searchResult || searchError ? '搜索结果' : currentDir || '目录' }}
              </h2>
              <span v-if="!searchResult && !searchError" class="hint">{{ entries.length }} 项</span>
            </header>
            <div class="file-list-body">
              <UiAlert v-if="searchError" type="error">{{ searchError }}</UiAlert>
              <FileSearchResults
                v-else-if="searchResult"
                :result="searchResult"
                @open="openEntry"
                @clear="browser.clearSearch()"
              />
              <template v-else>
                <UiAlert v-if="error && entries.length" type="error" title="读取目录失败">
                  {{ error }}
                </UiAlert>
                <EmptyState
                  v-else-if="error"
                  kind="error"
                  title="读取目录失败"
                  :reason="error"
                  next="检查目录是否存在以及面板进程是否有权限，然后重试。"
                >
                  <template #actions>
                    <UiButton type="primary" @click="browser.refresh()">重试</UiButton>
                  </template>
                </EmptyState>
                <FileTable
                  v-else
                  :entries="entries"
                  :unavailable="!!rootsError || (rootsLoaded && roots.length === 0)"
                  :loading="loading"
                  :writable="writable"
                  :busy="busy"
                  :view="fileView"
                  v-model:selected="selected"
                  @open="openEntry"
                  @drop="dropFiles"
                  @edit="openEntry"
                  @rename="openDialog('rename', $event)"
                  @copy="openDialog('copy', $event)"
                  @move="openDialog('move', $event)"
                  @delete="startDelete"
                  @permission="openPermission"
                  @extract="openExtract"
                  @upload-request="requestUpload"
                  @mkdir-request="openDialog('mkdir', null)"
                  @compress="compressOpen = true"
                />
              </template>
            </div>
          </section>
        </div>
      </div>

      <input
        ref="emptyUpload"
        type="file"
        class="hidden-input"
        multiple
        @change="onEmptyUpload"
      />

      <PathDialog
        v-model:visible="dialogOpen"
        :kind="dialog.kind"
        :entry="dialog.entry"
        :current-dir="currentDir"
        :busy="busy"
        @submit="submitDialog"
      />
      <FileDeleteModal
        v-model:visible="deleteOpen"
        :entry="deleting"
        :busy="busy"
        @confirm="submitDelete"
      />
      <FileEditorModal
        v-model:visible="editorOpen"
        :entry="editing"
        :busy="busy"
        :writable="editingWritable"
        @saved="onSaved"
        @cancel="closeEditor"
      />
      <FilePermissionModal
        v-model:visible="permissionOpen"
        :entry="permissionEntry"
        :busy="busy"
        @submit="submitPermission"
      />
      <FileCompressModal
        v-model:visible="compressOpen"
        :current-dir="currentDir"
        :count="selected.length"
        :busy="busy"
        @submit="submitCompress"
      />
      <FileExtractModal
        v-model:visible="extractOpen"
        :entry="extractTarget"
        :current-dir="currentDir"
        :busy="busy"
        @submit="submitExtract"
      />
      <FileTrashModal
        v-model:visible="trashOpen"
        :entries="trash.entries.value"
        :keep-days="trash.keepDays.value"
        :root="trash.root.value"
        :loading="trash.loading.value"
        :busy="trash.busy.value"
        :error="trash.error.value"
        @refresh="trash.load()"
        @restore="trash.restore($event)"
        @purge="trash.purge($event)"
        @clear="trash.clearAll()"
      />
    </template>
  </PageShell>
</template>

