// State and actions behind the file page. The page only wires components to
// this composable; the logic lives outside the SFC so the view stays inside
// its 200-line script budget and the path arithmetic is unit-testable.

import { computed, ref } from 'vue'
import {
  chmodPath,
  chownPath,
  copyPath,
  compressPaths,
  createDir,
  deletePath,
  describeFileError,
  extractArchive,
  getFileRoots,
  listFiles,
  movePath,
  renamePath,
  searchFiles,
  uploadFile,
  type FileEntry,
  type FileRoot,
  type FileSearch,
} from '../../api/file'
import { toast } from '../../components/ui'

export function joinPath(dir: string, name: string): string {
  if (!dir || dir === '/') return `/${name}`
  return dir.endsWith('/') ? `${dir}${name}` : `${dir}/${name}`
}

export function parentDir(path: string): string {
  const index = path.lastIndexOf('/')
  if (index < 0) return path
  return index === 0 ? '/' : path.slice(0, index)
}

// insideRoot compares whole components: /srv/wwwx is not inside /srv/www.
export function insideRoot(path: string, root: string): boolean {
  if (path === root) return true
  const prefix = root.endsWith('/') ? root : `${root}/`
  return path.startsWith(prefix)
}

export type PathDialogKind = 'mkdir' | 'rename' | 'copy' | 'move'

export interface PathDialogState {
  kind: PathDialogKind
  entry: FileEntry | null
}

export function useFileBrowser() {
  const roots = ref<FileRoot[]>([])
  // False until the first roots answer arrives, so the page cannot show
  // "no roots configured" while the request is still in flight.
  const rootsLoaded = ref(false)
  const rootsError = ref('')
  const currentDir = ref('')
  const pathInput = ref('')
  const entries = ref<FileEntry[]>([])
  const loading = ref(false)
  let loadId = 0
  const error = ref('')
  const busy = ref(false)
  const uploadProgress = ref(-1)
  const uploadName = ref('')
  const uploadIndex = ref(0)
  const uploadCount = ref(0)

  const searchRoot = ref('')
  const searchQuery = ref('')
  const searchResult = ref<FileSearch | null>(null)
  const searchLoading = ref(false)
  const searchError = ref('')

  const editing = ref<FileEntry | null>(null)
  const dialog = ref<PathDialogState>({ kind: 'mkdir', entry: null })
  const deleting = ref<FileEntry | null>(null)
  const selected = ref<(string | number)[]>([])

  // The deepest root containing the current directory decides whether the
  // toolbar offers write actions: a read-only grant nested inside a writable
  // one must win, exactly as it does on the server.
  const currentRoot = computed<FileRoot | null>(() => {
    let best: FileRoot | null = null
    for (const root of roots.value) {
      if (insideRoot(currentDir.value, root.path) && (!best || root.path.length > best.path.length)) {
        best = root
      }
    }
    return best
  })
  const writable = computed(() => !!currentRoot.value?.write)
  const canGoUp = computed(() => !!currentDir.value && currentDir.value !== '/')

  // The editor can be opened from search hits outside the current directory,
  // so writeability must follow the entry's own deepest grant, not the folder
  // that happened to be visible when the search ran.
  function writableAt(path: string): boolean {
    let best: FileRoot | null = null
    for (const root of roots.value) {
      if (insideRoot(path, root.path) && (!best || root.path.length > best.path.length)) {
        best = root
      }
    }
    return !!best?.write
  }

  const selectedEntries = computed(() =>
    entries.value.filter((entry) => selected.value.includes(entry.path)),
  )

  const breadcrumbs = computed(() => {
    const start = currentRoot.value?.path ?? ''
    const rest = start && currentDir.value.startsWith(start) ? currentDir.value.slice(start.length) : currentDir.value
    const out = [{ name: start || '/', path: start || '/' }]
    let acc = start
    for (const part of rest.split('/').filter(Boolean)) {
      acc = joinPath(acc, part)
      out.push({ name: part, path: acc })
    }
    return out
  })

  async function loadRoots(): Promise<void> {
    rootsError.value = ''
    try {
      roots.value = (await getFileRoots()).roots ?? []
      rootsLoaded.value = true
    } catch (e) {
      roots.value = []
      rootsError.value = describeFileError(e)
      rootsLoaded.value = true
    }
  }

  async function load(path: string): Promise<void> {
    const target = path.trim()
    if (!target) return
    const request = ++loadId
    // A directory navigation while search results are open must reveal the
    // listing, not leave the old hits on screen under a new path.
    searchResult.value = null
    searchError.value = ''
    loading.value = true
    error.value = ''
    try {
      const res = await listFiles(target)
      if (request !== loadId) return
      entries.value = [...res.entries].sort(
        (a, b) => Number(b.dir) - Number(a.dir) || a.name.localeCompare(b.name),
      )
      const present = new Set(entries.value.map((item) => item.path))
      selected.value = selected.value.filter((key) => present.has(String(key)))
      currentDir.value = res.path
      pathInput.value = res.path
    } catch (e) {
      if (request !== loadId) return
      error.value = describeFileError(e)
    } finally {
      if (request === loadId) loading.value = false
    }
  }

  async function start(initialPath = ''): Promise<void> {
    await loadRoots()
    if (initialPath.trim()) {
      await load(initialPath)
      return
    }
    const first = roots.value.find((root) => root.write) ?? roots.value[0]
    if (first) await load(first.path)
  }

  // Retry after a roots failure. If the page never reached a directory, pick
  // the first usable root so the operator does not have to reload the panel.
  async function retryRoots(): Promise<void> {
    await loadRoots()
    if (currentDir.value) return
    const first = roots.value.find((root) => root.write) ?? roots.value[0]
    if (first) await load(first.path)
  }

  function goUp(): Promise<void> {
    return load(parentDir(currentDir.value))
  }

  function refresh(): Promise<void> {
    return load(currentDir.value)
  }

  // run wraps a write: one toast, one refresh, one busy flag. The approval
  // is minted inside the api layer; this only decides what happens after.
  async function run(label: string, action: () => Promise<unknown>, after = currentDir.value): Promise<boolean> {
    busy.value = true
    try {
      await action()
      toast.success(`${label}成功`)
      await load(after)
      return true
    } catch (e) {
      toast.error(`${label}失败：${describeFileError(e)}`)
      return false
    } finally {
      busy.value = false
    }
  }

  function mkdir(name: string): Promise<boolean> {
    return run('新建文件夹', () => createDir(joinPath(currentDir.value, name)))
  }

  function rename(entry: FileEntry, name: string): Promise<boolean> {
    const dest = joinPath(parentDir(entry.path), name)
    return run('重命名', () => renamePath(entry.path, dest))
  }

  function copy(entry: FileEntry, dest: string): Promise<boolean> {
    return run('复制', () => copyPath(entry.path, dest))
  }

  function move(entry: FileEntry, dest: string): Promise<boolean> {
    return run('移动', () => movePath(entry.path, dest))
  }

  function remove(entry: FileEntry): Promise<boolean> {
    return run('删除', () => deletePath(entry.path))
  }

  function chmod(entry: FileEntry, mode: string): Promise<boolean> {
    return run('修改权限', () => chmodPath(entry.path, mode))
  }

  function chown(entry: FileEntry, user: string, group: string): Promise<boolean> {
    return run('修改所有者', () => chownPath(entry.path, user, group))
  }

  function compressSelected(dest: string, format: string): Promise<boolean> {
    const paths = selectedEntries.value.map((entry) => entry.path)
    if (!paths.length) return Promise.resolve(false)
    return run('压缩', () => compressPaths(paths, dest, format), currentDir.value)
  }

  function extract(entry: FileEntry, dest: string): Promise<boolean> {
    return run('解压', () => extractArchive(entry.path, dest), currentDir.value)
  }

  // uploadMany keeps the existing one-request uploadFile contract and runs the
  // selected files in order. Progress is byte-weighted across the batch, so a
  // large file is not counted the same as a one-line config file.
  async function uploadMany(files: File[]): Promise<boolean> {
    const picked = files.filter((file) => file.name !== '')
    const dir = currentDir.value
    if (!picked.length || !dir || !writable.value) return false
    const total = picked.reduce((sum, file) => sum + Math.max(file.size, 1), 0)
    let completed = 0
    let succeeded = 0
    const failures: string[] = []
    busy.value = true
    uploadProgress.value = 0
    uploadCount.value = picked.length
    try {
      for (const [index, file] of picked.entries()) {
        const weight = Math.max(file.size, 1)
        uploadIndex.value = index + 1
        uploadName.value = file.name
        try {
          await uploadFile(joinPath(dir, file.name), file, (pct) => {
            uploadProgress.value = Math.min(
              99,
              Math.round(((completed + (weight * pct) / 100) / total) * 100),
            )
          })
          succeeded += 1
        } catch (e) {
          failures.push(`${file.name}：${describeFileError(e)}`)
        }
        completed += weight
        uploadProgress.value = Math.round((completed / total) * 100)
      }
      if (succeeded > 0 && currentDir.value === dir) await load(dir)
      if (failures.length) {
        const rest = failures.length > 1 ? `；另有 ${failures.length - 1} 个失败` : ''
        toast.error(`上传完成：成功 ${succeeded} 个，失败 ${failures.length} 个。${failures[0]}${rest}`)
        return false
      }
      toast.success(picked.length === 1 ? `上传 ${picked[0].name} 成功` : `已上传 ${succeeded} 个文件`)
      return true
    } finally {
      busy.value = false
      uploadProgress.value = -1
      uploadName.value = ''
      uploadIndex.value = 0
      uploadCount.value = 0
    }
  }

  function upload(file: File): Promise<boolean> {
    return uploadMany([file])
  }

  async function search(): Promise<void> {
    const root = searchRoot.value.trim() || currentDir.value
    const query = searchQuery.value.trim()
    if (!root || !query) {
      searchError.value = '请填写搜索目录和关键词'
      return
    }
    searchLoading.value = true
    searchError.value = ''
    try {
      searchResult.value = await searchFiles(root, query)
    } catch (e) {
      searchResult.value = null
      searchError.value = describeFileError(e)
    } finally {
      searchLoading.value = false
    }
  }

  function clearSearch(): void {
    searchResult.value = null
    searchError.value = ''
    searchQuery.value = ''
  }

  function clearSelection(): void {
    selected.value = []
  }

  function openDialog(kind: PathDialogKind, entry: FileEntry | null): void {
    dialog.value = { kind, entry }
  }

  return {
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
    canGoUp,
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
    selectedEntries,
    start,
    retryRoots,
    load,
    goUp,
    refresh,
    mkdir,
    rename,
    copy,
    move,
    remove,
    chmod,
    chown,
    compressSelected,
    extract,
    upload,
    uploadMany,
    search,
    clearSearch,
    clearSelection,
    openDialog,
    writableAt,
  }
}
