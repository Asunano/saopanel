// State and actions behind the P9-5 Explorer. The page owns dialogs and
// keyboard wiring; navigation, selection, clipboard and batch transfers live
// here so the SFC stays inside its script budget.

import { computed, ref } from 'vue'
import {
  chmodPath,
  chownPath,
  compressPaths,
  copyPaths,
  createDir,
  createFile,
  deletePaths,
  describeFileError,
  downloadUrl,
  extractArchive,
  getFileProperties,
  getFileRoots,
  listFiles,
  movePaths,
  renamePath,
  searchFiles,
  statFile,
  uploadFile,
  type ConflictPolicy,
  type FileBatchResult,
  type FileEntry,
  type FileProperties,
  type FileRoot,
  type FileSearch,
} from '../../api/file'
import { toast } from '../../components/ui'

export function joinPath(dir: string, name: string): string {
  if (!dir || dir === '/') return `/${name}`
  return dir.endsWith('/') ? `${dir}${name}` : `${dir}/${name}`
}

export function parentDir(path: string): string {
  const trimmed = path.replace(/\/+$/, '') || '/'
  if (trimmed === '/') return '/'
  const index = trimmed.lastIndexOf('/')
  return index <= 0 ? '/' : trimmed.slice(0, index)
}

export function baseName(path: string): string {
  const trimmed = path.replace(/\/+$/, '')
  const index = trimmed.lastIndexOf('/')
  return index < 0 ? trimmed : trimmed.slice(index + 1)
}

export function insideRoot(path: string, root: string): boolean {
  if (path === root) return true
  const prefix = root.endsWith('/') ? root : `${root}/`
  return path.startsWith(prefix)
}

export type SortKey = 'name' | 'size' | 'mod_time' | 'perm' | 'type'
export type ClipboardMode = 'copy' | 'cut'

export function formatSize(bytes: number): string {
  if (bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit += 1
  }
  return `${value < 10 && unit > 0 ? value.toFixed(1) : Math.round(value)} ${units[unit]}`
}

export function formatTime(value?: string): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString('zh-CN', { hour12: false })
}

/** Short form for the phone table: the year and seconds are noise there. */
export function formatTimeShort(value?: string): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  const pad = (part: number) => String(part).padStart(2, '0')
  return `${date.getMonth() + 1}/${date.getDate()} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}

export function useFileExplorer() {
  const roots = ref<FileRoot[]>([])
  const rootsError = ref('')
  const currentDir = ref('/')
  const entries = ref<FileEntry[]>([])
  const total = ref(0)
  const hiddenCount = ref(0)
  const hasMore = ref(false)
  const loading = ref(false)
  const loadingMore = ref(false)
  const error = ref('')
  const busy = ref(false)
  const hidden = ref(false)
  const view = ref<'details' | 'list'>('details')
  const sortKey = ref<SortKey>('name')
  const sortDir = ref<1 | -1>(1)
  const selection = ref<string[]>([])
  const anchor = ref('')
  const clipboard = ref<{ mode: ClipboardMode; paths: string[] } | null>(null)
  const transfer = ref<{ label: string; percent: number } | null>(null)
  // One controller per batch: it aborts the current chunk and makes the API
  // delete the agent session, so cancelling a large upload frees staging space.
  const uploadController = ref<AbortController | null>(null)
  const searchQuery = ref('')
  const searchResult = ref<FileSearch | null>(null)
  const searchLoading = ref(false)
  const searchError = ref('')
  const properties = ref<FileProperties | null>(null)
  let loadId = 0
  let searchSeq = 0

  const history = ref<string[]>([])
  const historyIndex = ref(-1)
  const canBack = computed(() => historyIndex.value > 0)
  const canForward = computed(() => historyIndex.value >= 0 && historyIndex.value < history.value.length - 1)
  const canUp = computed(() => currentDir.value !== '/')
  const writable = computed(() => roots.value.some((root) => root.write && insideRoot(currentDir.value, root.path)))
  const selectedSet = computed(() => new Set(selection.value))
  const selectedEntries = computed(() => entries.value.filter((entry) => selectedSet.value.has(entry.path)))
  const selectedCount = computed(() => selection.value.length)
  const sortedEntries = computed(() => {
    const key = sortKey.value
    const direction = sortDir.value
    return [...entries.value].sort((a, b) => {
      if (a.dir !== b.dir) return a.dir ? -1 : 1
      let result = 0
      if (key === 'size') result = a.size - b.size
      else if (key === 'mod_time') result = (a.mod_time ?? '').localeCompare(b.mod_time ?? '')
      else if (key === 'perm') result = (a.perm ?? '').localeCompare(b.perm ?? '')
      else if (key === 'type') result = (a.symlink ? 1 : 0) - (b.symlink ? 1 : 0) || (a.dir ? 0 : 1) - (b.dir ? 0 : 1)
      if (result === 0) result = a.name.localeCompare(b.name, 'zh-CN')
      return result * direction
    })
  })
  const breadcrumbs = computed(() => {
    const out = [{ name: '/', path: '/' }]
    let acc = ''
    for (const part of currentDir.value.split('/').filter(Boolean)) {
      acc = joinPath(acc, part)
      out.push({ name: part, path: acc })
    }
    return out
  })
  const statusText = computed(() => {
    if (loading.value) return '正在读取…'
    const suffix = hasMore.value ? `，已加载 ${entries.value.length}/${total.value}` : ''
    const hiddenNote = !hidden.value && hiddenCount.value > 0 ? `（另有 ${hiddenCount.value} 个隐藏项）` : ''
    return `${entries.value.filter((entry) => entry.dir).length} 个文件夹，${entries.value.filter((entry) => !entry.dir).length} 个文件${suffix}${hiddenNote}`
  })

  function pushHistory(path: string) {
    if (history.value[historyIndex.value] === path) return
    history.value = history.value.slice(0, historyIndex.value + 1)
    history.value.push(path)
    historyIndex.value = history.value.length - 1
  }

  async function load(path: string, record = true): Promise<void> {
    const target = path.trim() || '/'
    if (!target.startsWith('/')) {
      error.value = '路径必须是绝对路径'
      return
    }
    const request = ++loadId
    searchSeq += 1
    loading.value = true
    error.value = ''
    searchResult.value = null
    searchError.value = ''
    searchQuery.value = ''
    searchLoading.value = false
    try {
      const res = await listFiles(target, { hidden: hidden.value, limit: 1000 })
      if (request !== loadId) return
      entries.value = res.entries
      total.value = res.total
      hiddenCount.value = res.hiddenCount
      hasMore.value = res.hasMore
      currentDir.value = res.path.replace(/\/+$/, '') || '/'
      const present = new Set(entries.value.map((entry) => entry.path))
      selection.value = selection.value.filter((pathKey) => present.has(pathKey))
      anchor.value = ''
      if (record) pushHistory(currentDir.value)
    } catch (e) {
      if (request !== loadId) return
      error.value = describeFileError(e)
    } finally {
      if (request === loadId) loading.value = false
    }
  }

  async function loadMore(): Promise<void> {
    if (!hasMore.value || loadingMore.value || loading.value) return
    loadingMore.value = true
    try {
      const res = await listFiles(currentDir.value, {
        hidden: hidden.value,
        offset: entries.value.length,
        limit: 1000,
      })
      const seen = new Set(entries.value.map((entry) => entry.path))
      entries.value = [...entries.value, ...res.entries.filter((entry) => !seen.has(entry.path))]
      total.value = res.total
      hasMore.value = res.hasMore
    } catch (e) {
      toast.error(`加载更多失败：${describeFileError(e)}`)
    } finally {
      loadingMore.value = false
    }
  }

  async function start(initialPath = ''): Promise<void> {
    rootsError.value = ''
    try {
      roots.value = (await getFileRoots()).roots
    } catch (e) {
      roots.value = []
      rootsError.value = describeFileError(e)
    }
    await load(initialPath && initialPath.startsWith('/') ? initialPath : '/')
  }

  async function goBack(): Promise<void> {
    if (!canBack.value) return
    historyIndex.value -= 1
    await load(history.value[historyIndex.value], false)
  }

  async function goForward(): Promise<void> {
    if (!canForward.value) return
    historyIndex.value += 1
    await load(history.value[historyIndex.value], false)
  }

  function goUp(): Promise<void> {
    return load(parentDir(currentDir.value))
  }

  function refresh(): Promise<void> {
    return load(currentDir.value, false)
  }

  async function toggleHidden(): Promise<void> {
    hidden.value = !hidden.value
    await refresh()
  }

  function select(entry: FileEntry, event?: MouseEvent) {
    if (!event) {
      selection.value = [entry.path]
      anchor.value = entry.path
      return
    }
    if (event.shiftKey && anchor.value) {
      const list = sortedEntries.value.map((item) => item.path)
      const from = list.indexOf(anchor.value)
      const to = list.indexOf(entry.path)
      if (from >= 0 && to >= 0) {
        const [start, end] = from < to ? [from, to] : [to, from]
        selection.value = list.slice(start, end + 1)
        return
      }
    }
    if (event.ctrlKey || event.metaKey) {
      selection.value = selectedSet.value.has(entry.path)
        ? selection.value.filter((path) => path !== entry.path)
        : [...selection.value, entry.path]
      anchor.value = entry.path
      return
    }
    selection.value = [entry.path]
    anchor.value = entry.path
  }

  function selectAll(): void {
    selection.value = sortedEntries.value.map((entry) => entry.path)
  }

  function clearSelection(): void {
    selection.value = []
    anchor.value = ''
  }

  function sortBy(key: SortKey): void {
    if (sortKey.value === key) sortDir.value = sortDir.value === 1 ? -1 : 1
    else {
      sortKey.value = key
      sortDir.value = 1
    }
  }

  function setClipboard(mode: ClipboardMode): boolean {
    if (!selection.value.length) {
      toast.info('请先选择文件或文件夹')
      return false
    }
    clipboard.value = { mode, paths: [...selection.value] }
    toast.info(mode === 'copy' ? `已复制 ${selection.value.length} 项` : `已剪切 ${selection.value.length} 项`)
    return true
  }

  // pastePaths drops a cut source already in the destination: moving a file
  // to the folder it is already in is a no-op, not a conflict.
  function pastePaths(): string[] {
    const clip = clipboard.value
    if (!clip) return []
    if (clip.mode === 'copy') return clip.paths
    return clip.paths.filter((path) => parentDir(path) !== currentDir.value)
  }

  function pasteConflicts(): string[] {
    const paths = pastePaths()
    if (!paths.length) return []
    const names = new Set(entries.value.map((entry) => entry.name))
    return paths.map(baseName).filter((name) => names.has(name))
  }

  async function paste(conflict: ConflictPolicy = 'error'): Promise<boolean> {
    const clip = clipboard.value
    if (!clip) return false
    const paths = pastePaths()
    if (!paths.length) {
      toast.info('这些项目已经在这个目录中')
      clipboard.value = null
      return true
    }
    return run(clip.mode === 'copy' ? '粘贴' : '移动', async () => {
      const result = clip.mode === 'copy'
        ? await copyPaths(paths, currentDir.value, conflict)
        : await movePaths(paths, currentDir.value, conflict)
      reportBatch(result)
      if (clip.mode === 'cut' && result.failed === 0 && result.skipped === 0) clipboard.value = null
      await refresh()
    })
  }

  async function moveInto(paths: string[], destDir: string): Promise<boolean> {
    if (!paths.length || destDir === currentDir.value) return false
    return run('移动', async () => {
      reportBatch(await movePaths(paths, destDir, 'error'))
      await refresh()
      toast.success(`已移动到 ${destDir}`)
    })
  }

  async function createFolder(name: string): Promise<boolean> {
    return run('新建文件夹', async () => {
      await createDir(joinPath(currentDir.value, name))
      await refresh()
    })
  }

  async function createEmptyFile(name: string): Promise<FileEntry | null> {
    const path = joinPath(currentDir.value, name)
    let created: FileEntry | null = null
    const ok = await run('新建文件', async () => {
      await createFile(path)
      await refresh()
      created = await statFile(path)
    })
    return ok ? created : null
  }

  async function rename(entry: FileEntry, name: string): Promise<boolean> {
    return run('重命名', async () => {
      await renamePath(entry.path, joinPath(parentDir(entry.path), name))
      await refresh()
    })
  }

  async function removePaths(paths: string[], permanent = false): Promise<boolean> {
    return run(permanent ? '永久删除' : '删除', async () => {
      reportBatch(await deletePaths(paths, permanent, permanent ? 'DELETE' : ''))
      await refresh()
    })
  }

  function reportBatch(result: FileBatchResult) {
    if (result.failed) {
      const first = result.items.find((item) => !item.ok)
      toast.error(`完成 ${result.succeeded} 项，失败 ${result.failed} 项${first?.error ? `：${first.error}` : ''}`)
    } else if (result.skipped) {
      toast.info(`完成 ${result.succeeded} 项，跳过 ${result.skipped} 项`)
    } else {
      toast.success(`完成 ${result.succeeded} 项`)
    }
  }

  async function uploadFiles(files: File[], destDir = currentDir.value): Promise<boolean> {
    const picked = files.filter((file) => file.name !== '')
    if (!picked.length) return false
    const totalBytes = picked.reduce((sum, file) => sum + Math.max(file.size, 1), 0)
    const controller = new AbortController()
    uploadController.value = controller
    let completed = 0
    let succeeded = 0
    let cancelled = false
    busy.value = true
    try {
      for (const file of picked) {
        if (controller.signal.aborted) {
          cancelled = true
          break
        }
        transfer.value = { label: `上传 ${file.name}`, percent: 0 }
        try {
          await uploadFile(
            joinPath(destDir, file.name),
            file,
            (percent) => {
              const weighted = completed + (Math.max(file.size, 1) * percent) / 100
              transfer.value = {
                label: `上传 ${file.name}`,
                percent: Math.min(99, Math.round((weighted / totalBytes) * 100)),
              }
            },
            controller.signal,
          )
          succeeded += 1
        } catch (e) {
          if (controller.signal.aborted) {
            cancelled = true
            break
          }
          toast.error(`${file.name}：${describeFileError(e)}`)
        }
        completed += Math.max(file.size, 1)
      }
      if (succeeded && destDir === currentDir.value) await refresh()
      if (cancelled) toast.info(succeeded ? `已取消上传（已完成 ${succeeded} 个）` : '已取消上传')
      else if (succeeded) toast.success(`已上传 ${succeeded} 个文件`)
      return succeeded > 0
    } finally {
      if (uploadController.value === controller) uploadController.value = null
      transfer.value = null
      busy.value = false
    }
  }

  // cancelUpload aborts the batch; uploadFile turns the signal into the agent's
  // session DELETE, so a 10GB partial upload does not stay staged for 24h.
  function cancelUpload(): void {
    uploadController.value?.abort()
  }

  function downloadSelection(): void {
    const files = selectedEntries.value.filter((entry) => !entry.dir)
    if (!files.length) {
      toast.info('请选择要下载的文件')
      return
    }
    for (const entry of files) {
      const anchorEl = document.createElement('a')
      anchorEl.href = downloadUrl(entry.path)
      anchorEl.download = entry.name
      document.body.appendChild(anchorEl)
      anchorEl.click()
      anchorEl.remove()
    }
  }

  async function compressSelection(dest: string, format: string): Promise<boolean> {
    const paths = selection.value.slice()
    if (!paths.length) return false
    return run('压缩', async () => {
      await compressPaths(paths, dest, format)
      await refresh()
    })
  }

  function chmod(entry: FileEntry, mode: string): Promise<boolean> {
    return run('修改权限', async () => {
      await chmodPath(entry.path, mode)
      await refresh()
    })
  }

  function chown(entry: FileEntry, user: string, group: string): Promise<boolean> {
    return run('修改所有者', async () => {
      await chownPath(entry.path, user, group)
      await refresh()
    })
  }

  async function extract(entry: FileEntry, dest: string): Promise<boolean> {
    return run('解压', async () => {
      await extractArchive(entry.path, dest)
      await refresh()
    })
  }

  async function openProperties(entry: FileEntry): Promise<void> {
    try {
      properties.value = await getFileProperties(entry.path)
    } catch (e) {
      toast.error(`读取属性失败：${describeFileError(e)}`)
    }
  }

  async function search(): Promise<void> {
    const query = searchQuery.value.trim()
    if (!query) {
      searchError.value = '请输入搜索关键词'
      return
    }
    // A search result is an open action surface, not the directory listing:
    // drop the old selection before the query starts so no bulk action can
    // still target entries the search replaced.
    clearSelection()
    const token = ++searchSeq
    searchLoading.value = true
    searchError.value = ''
    try {
      const result = await searchFiles(currentDir.value, query, 300, hidden.value)
      if (token !== searchSeq) return
      searchResult.value = result
    } catch (e) {
      if (token !== searchSeq) return
      searchResult.value = null
      searchError.value = describeFileError(e)
    } finally {
      if (token === searchSeq) searchLoading.value = false
    }
  }

  function clearSearch(): void {
    searchSeq += 1
    searchLoading.value = false
    clearSelection()
    searchResult.value = null
    searchError.value = ''
    searchQuery.value = ''
  }

  async function run(label: string, action: () => Promise<void>): Promise<boolean> {
    busy.value = true
    try {
      await action()
      toast.success(`${label}成功`)
      return true
    } catch (e) {
      toast.error(`${label}失败：${describeFileError(e)}`)
      return false
    } finally {
      busy.value = false
    }
  }

  return {
    roots, rootsError, currentDir, entries, total, hiddenCount, hasMore, loading, loadingMore, error, busy,
    hidden, view, sortKey, sortDir, selection, clipboard, transfer, uploadController,
    searchQuery, searchResult,
    searchLoading, searchError, properties, canBack, canForward, canUp, writable, selectedSet,
    selectedEntries, selectedCount, sortedEntries, breadcrumbs, statusText,
    start, load, loadMore, goBack, goForward, goUp, refresh, toggleHidden, select, selectAll,
    clearSelection, sortBy, setClipboard, pasteConflicts, paste, moveInto, createFolder,
    createEmptyFile, rename, removePaths, uploadFiles, cancelUpload, downloadSelection,
    compressSelection,
    chmod, chown, extract, openProperties, search, clearSearch,
  }
}
