// The page controller: dialogs, context menu, keyboard map and route/node sync.
// Extracted from index.vue so that SFC stays inside the 200-line script budget;
// the template keeps only markup and `page.*` bindings.

import { computed, onBeforeUnmount, onMounted, ref, watch, type ComputedRef, type Ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { FileEntry } from '../../api/file'
import { toast } from '../../components/ui'
import { loadNodes, nodeList, nodeState, selectNode } from '../../composables/useNodeContext'
import { useNarrow } from '../../composables/useNarrow'
import { session } from '../../state'
import { useFileExplorer } from './useFileExplorer'
import { useFileTrash } from './useFileTrash'

export interface ExplorerPage {
  browser: ReturnType<typeof useFileExplorer>
  trash: ReturnType<typeof useFileTrash>
  isAdmin: ComputedRef<boolean>
  editorOpen: Ref<boolean>
  editing: Ref<FileEntry | null>
  nameOpen: Ref<boolean>
  deleteOpen: Ref<boolean>
  deleteTargets: Ref<FileEntry[]>
  permissionOpen: Ref<boolean>
  permissionEntry: Ref<FileEntry | null>
  compressOpen: Ref<boolean>
  extractOpen: Ref<boolean>
  extractTarget: Ref<FileEntry | null>
  propertiesOpen: Ref<boolean>
  conflictOpen: Ref<boolean>
  conflictNames: Ref<string[]>
  trashOpen: Ref<boolean>
  contextOpen: Ref<boolean>
  contextX: Ref<number>
  contextY: Ref<number>
  contextEntry: Ref<FileEntry | null>
  contextSheet: Ref<boolean>
  uploadInput: Ref<HTMLInputElement | null>
  nameMeta: ComputedRef<{ title: string; label: string; hint: string; initial: string }>
  singleTarget: ComputedRef<FileEntry | null>
  nodeOptions: ComputedRef<{ label: string; value: string }[]>
  statusLine: ComputedRef<string>
  editWritable: ComputedRef<boolean>
  onNodeChange: (value: unknown) => void
  openEntry: (entry: FileEntry) => void
  startNew: (kind: 'folder' | 'file') => void
  startRename: () => void
  submitName: (name: string) => Promise<void>
  requestDelete: () => void
  submitDelete: (value: { permanent: boolean }) => Promise<void>
  requestProperties: (entry?: FileEntry | null) => void
  requestPermissions: (entry?: FileEntry | null) => void
  submitPermission: (value: { mode: string; user: string; group: string }) => Promise<void>
  requestCompress: () => void
  submitCompress: (value: { dest: string; format: string }) => Promise<void>
  requestExtract: (entry?: FileEntry | null) => void
  submitExtract: (dest: string) => Promise<void>
  askPaste: () => void
  chooseConflict: (choice: 'overwrite' | 'skip' | 'rename' | 'cancel') => Promise<void>
  copySelection: (mode: 'copy' | 'cut') => void
  onContext: (entry: FileEntry | null, event: MouseEvent) => void
  openRowMenu: (entry: FileEntry, rect: { left: number; right: number; top: number; bottom: number }) => void
  withContext: (action: (entry: FileEntry) => void) => void
  upload: (files: File[], dest?: string) => void
  requestUpload: () => void
  onUploadChange: (event: Event) => void
  onDropPaths: (dest: string, paths: string[]) => void
  onDropFiles: (dest: string, files: File[]) => void
}

export function useExplorerPage(): ExplorerPage {
  const browser = useFileExplorer()
  const trash = useFileTrash(() => browser.refresh())
  const route = useRoute()
  const router = useRouter()
  const isAdmin = computed(() => session.user?.role === 'admin')
  const initialPath = typeof route.query.path === 'string' ? route.query.path : ''
  let initialSync = true
  let started = false

  const editorOpen = ref(false)
  const editing = ref<FileEntry | null>(null)
  const nameOpen = ref(false)
  const nameKind = ref<'folder' | 'file' | 'rename'>('folder')
  const nameTarget = ref<FileEntry | null>(null)
  const deleteOpen = ref(false)
  const deleteTargets = ref<FileEntry[]>([])
  const permissionOpen = ref(false)
  const permissionEntry = ref<FileEntry | null>(null)
  const compressOpen = ref(false)
  const extractOpen = ref(false)
  const extractTarget = ref<FileEntry | null>(null)
  const propertiesOpen = ref(false)
  const conflictOpen = ref(false)
  const conflictNames = ref<string[]>([])
  const trashOpen = ref(false)
  const contextOpen = ref(false)
  const contextX = ref(0)
  const contextY = ref(0)
  const contextEntry = ref<FileEntry | null>(null)
  const contextSheet = useNarrow()
  const uploadInput = ref<HTMLInputElement | null>(null)

  const nameMeta = computed(() => {
    if (nameKind.value === 'folder') return { title: '新建文件夹', label: '文件夹名称', hint: `在 ${browser.currentDir.value} 下创建`, initial: '' }
    if (nameKind.value === 'file') return { title: '新建文件', label: '文件名', hint: `在 ${browser.currentDir.value} 下创建空文件`, initial: '' }
    return { title: '重命名', label: '新名称', hint: '仅在同一目录内改名；目标已存在时会被拒绝', initial: nameTarget.value?.name ?? '' }
  })
  const singleTarget = computed(() =>
    browser.selectedEntries.value.length === 1
      ? browser.selectedEntries.value[0]
      : contextEntry.value && browser.selectedEntries.value.length === 0 ? contextEntry.value : null,
  )
  const nodeOptions = computed(() => [
    { label: '自动（最近活跃）', value: '' },
    ...nodeList.value.map((node) => ({ label: node.name || node.id, value: node.id })),
  ])
  const statusLine = computed(() => browser.statusText.value)
  const editWritable = computed(() => !!editing.value && browser.writable.value)

  onMounted(() => {
    if (!isAdmin.value) return
    void loadNodes()
    void browser.start(initialPath).finally(() => { initialSync = false; started = true })
    window.addEventListener('keydown', onKey)
  })
  onBeforeUnmount(() => window.removeEventListener('keydown', onKey))

  watch(browser.currentDir, (dir) => {
    if (!dir) return
    if (route.query.path === dir) return
    const update = { query: { ...route.query, path: dir } }
    void (initialSync ? router.replace(update) : router.push(update))
  })
  watch(() => route.query.path, (value) => {
    if (!isAdmin.value || !started) return
    const path = typeof value === 'string' ? value : ''
    if (path && path !== browser.currentDir.value) void browser.load(path)
  })
  watch(() => nodeState.epoch, () => {
    if (!started) return
    void browser.load(browser.currentDir.value, false)
  })

  function onNodeChange(value: unknown) {
    // The epoch watcher reloads the listing for the new node.
    selectNode(String(value ?? ''))
  }

  function openEntry(entry: FileEntry) {
    contextOpen.value = false
    if (entry.dir) {
      void browser.load(entry.path)
      return
    }
    editing.value = entry
    editorOpen.value = true
  }

  function startNew(kind: 'folder' | 'file') {
    nameKind.value = kind
    nameTarget.value = null
    nameOpen.value = true
    contextOpen.value = false
  }

  function startRename() {
    const target = singleTarget.value
    if (!target) {
      toast.info('请选择一个项目')
      return
    }
    nameKind.value = 'rename'
    nameTarget.value = target
    nameOpen.value = true
    contextOpen.value = false
  }

  async function submitName(name: string) {
    if (nameKind.value === 'folder') {
      if (await browser.createFolder(name)) nameOpen.value = false
      return
    }
    if (nameKind.value === 'file') {
      const entry = await browser.createEmptyFile(name)
      if (entry) {
        nameOpen.value = false
        editing.value = entry
        editorOpen.value = true
      }
      return
    }
    if (nameTarget.value && (await browser.rename(nameTarget.value, name))) nameOpen.value = false
  }

  function requestDelete() {
    const targets = contextEntry.value && !browser.selection.value.includes(contextEntry.value.path)
      ? [contextEntry.value]
      : browser.selectedEntries.value
    if (!targets.length) {
      toast.info('请选择要删除的项目')
      return
    }
    deleteTargets.value = targets
    deleteOpen.value = true
    contextOpen.value = false
  }

  async function submitDelete(value: { permanent: boolean }) {
    if (await browser.removePaths(deleteTargets.value.map((entry) => entry.path), value.permanent)) deleteOpen.value = false
  }

  function requestProperties(entry?: FileEntry | null) {
    const target = entry ?? singleTarget.value
    if (!target) {
      toast.info('请选择一个项目')
      return
    }
    contextOpen.value = false
    void browser.openProperties(target).then(() => { if (browser.properties.value) propertiesOpen.value = true })
  }

  function requestPermissions(entry?: FileEntry | null) {
    const target = entry ?? singleTarget.value
    if (!target) {
      toast.info('请选择一个项目')
      return
    }
    contextOpen.value = false
    permissionEntry.value = target
    permissionOpen.value = true
  }

  async function submitPermission(value: { mode: string; user: string; group: string }) {
    const entry = permissionEntry.value
    if (!entry) return
    if (!(await browser.chmod(entry, value.mode))) return
    if (value.user && value.group && !(await browser.chown(entry, value.user, value.group))) return
    permissionOpen.value = false
  }

  function requestCompress() {
    if (!browser.selectedCount.value) {
      toast.info('请选择要压缩的项目')
      return
    }
    contextOpen.value = false
    compressOpen.value = true
  }

  async function submitCompress(value: { dest: string; format: string }) {
    if (await browser.compressSelection(value.dest, value.format)) compressOpen.value = false
  }

  function requestExtract(entry?: FileEntry | null) {
    const target = entry ?? singleTarget.value
    if (!target || target.dir || !/\.(zip|tar\.gz|tgz)$/i.test(target.name)) {
      toast.info('请选择一个 .zip / .tar.gz / .tgz 压缩包')
      return
    }
    contextOpen.value = false
    extractTarget.value = target
    extractOpen.value = true
  }

  async function submitExtract(dest: string) {
    if (!extractTarget.value || !(await browser.extract(extractTarget.value, dest))) return
    extractOpen.value = false
    extractTarget.value = null
  }

  function askPaste() {
    contextOpen.value = false
    const conflicts = browser.pasteConflicts()
    if (conflicts.length) {
      conflictNames.value = conflicts
      conflictOpen.value = true
      return
    }
    void browser.paste('error')
  }

  async function chooseConflict(choice: 'overwrite' | 'skip' | 'rename' | 'cancel') {
    if (choice === 'cancel') {
      conflictOpen.value = false
      return
    }
    conflictOpen.value = false
    await browser.paste(choice)
  }

  function copySelection(mode: 'copy' | 'cut') {
    if (browser.setClipboard(mode)) contextOpen.value = false
  }

  function onContext(entry: FileEntry | null, event: MouseEvent) {
    if (entry && !browser.selection.value.includes(entry.path)) browser.select(entry)
    contextEntry.value = entry
    contextX.value = Math.min(event.clientX, window.innerWidth - 230)
    contextY.value = Math.min(event.clientY, Math.max(8, window.innerHeight - 460))
    contextOpen.value = true
  }

  // The per-row "⋯" opens the same menu as the right-click, anchored to the
  // button; on a phone it becomes a bottom sheet instead of a floating popover.
  function openRowMenu(
    entry: FileEntry,
    rect: { left: number; right: number; top: number; bottom: number },
  ) {
    if (!browser.selection.value.includes(entry.path)) browser.select(entry)
    contextEntry.value = entry
    const width = 220
    const height = 460
    contextX.value = Math.min(Math.max(8, rect.right - width), window.innerWidth - width - 8)
    contextY.value = Math.min(rect.bottom + 4, Math.max(8, window.innerHeight - height))
    contextOpen.value = true
  }

  function withContext(action: (entry: FileEntry) => void) {
    const entry = contextEntry.value
    contextOpen.value = false
    if (entry) action(entry)
  }

  function upload(files: File[], dest = browser.currentDir.value) {
    if (!files.length) return
    void browser.uploadFiles(files, dest)
  }

  function requestUpload() {
    uploadInput.value?.click()
    contextOpen.value = false
  }

  function onUploadChange(event: Event) {
    const input = event.target as HTMLInputElement
    upload(Array.from(input.files ?? []))
    input.value = ''
  }

  function onDropPaths(dest: string, paths: string[]) {
    void browser.moveInto(paths, dest)
  }

  function onDropFiles(dest: string, files: File[]) {
    upload(files, dest)
  }

  // A dialog or menu owns the keyboard while it is open. The page shortcuts
  // (F2/Delete/Ctrl+A/Ctrl+C/X/V, Enter-open, Backspace-up) must not fire
  // behind a modal or a menu, and Escape belongs to the topmost layer: the
  // context menu closes itself, a modal is closed by UiModal/useModalFocus.
  function dialogOpen(): boolean {
    return (
      editorOpen.value ||
      nameOpen.value ||
      deleteOpen.value ||
      permissionOpen.value ||
      compressOpen.value ||
      extractOpen.value ||
      propertiesOpen.value ||
      conflictOpen.value ||
      trashOpen.value
    )
  }

  function overlayOpen(): boolean {
    if (dialogOpen() || contextOpen.value) return true
    if (typeof document === 'undefined') return false
    return Array.from(
      document.querySelectorAll<HTMLElement>(
        '[data-ui-modal], [aria-modal="true"], [role="dialog"], [role="menu"], [role="listbox"]',
      ),
    ).some((element) => element.getClientRects().length > 0)
  }

  function onKey(event: KeyboardEvent) {
    const target = event.target as HTMLElement | null
    const tag = target?.tagName ?? ''
    if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || target?.isContentEditable) return
    if (overlayOpen()) {
      if (event.key === 'Escape' && contextOpen.value && !dialogOpen()) {
        event.preventDefault()
        contextOpen.value = false
      }
      return
    }
    const mod = event.ctrlKey || event.metaKey
    const key = event.key
    // Enter is the activation key of whatever control has the focus — a row's
    // name or menu button, a toolbar button, a tree node, a context-menu item.
    // Those handle it themselves, so the page shortcut must not open the
    // selected row on top of them.
    if (key === 'Enter' && target?.closest('button, a[href], [role="button"], [role="treeitem"], [role="menuitem"], [role="tab"]')) return
    if (key === 'F2') {
      event.preventDefault()
      startRename()
    } else if (key === 'Delete') {
      event.preventDefault()
      requestDelete()
    } else if (mod && key.toLowerCase() === 'c') {
      event.preventDefault()
      copySelection('copy')
    } else if (mod && key.toLowerCase() === 'x') {
      event.preventDefault()
      copySelection('cut')
    } else if (mod && key.toLowerCase() === 'v') {
      event.preventDefault()
      askPaste()
    } else if (mod && key.toLowerCase() === 'a') {
      event.preventDefault()
      browser.selectAll()
    } else if (key === 'F5') {
      event.preventDefault()
      void browser.refresh()
    } else if (key === 'Backspace' && browser.canUp.value) {
      event.preventDefault()
      void browser.goUp()
    } else if (key === 'Escape') {
      contextOpen.value = false
      browser.clearSelection()
    } else if (key === 'Enter' && singleTarget.value) {
      openEntry(singleTarget.value)
    }
  }

  return {
    browser, trash, isAdmin, editorOpen, editing, nameOpen, deleteOpen, deleteTargets,
    permissionOpen, permissionEntry, compressOpen, extractOpen, extractTarget, propertiesOpen,
    conflictOpen, conflictNames, trashOpen, contextOpen, contextX, contextY, contextEntry,
    contextSheet, uploadInput, nameMeta, singleTarget, nodeOptions, statusLine, editWritable,
    onNodeChange, openEntry, startNew, startRename, submitName, requestDelete, submitDelete,
    requestProperties, requestPermissions, submitPermission, requestCompress, submitCompress,
    requestExtract, submitExtract, askPaste, chooseConflict, copySelection, onContext, openRowMenu,
    withContext, upload, requestUpload, onUploadChange, onDropPaths, onDropFiles,
  }
}
