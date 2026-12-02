// Directory tabs for the file workspace. Only directories the operator has
// actually opened in this page session are kept; nothing is restored from
// storage, so a tab can never point at a stale or revoked root.
import { computed, ref, watch, type Ref } from 'vue'
import type { FileRoot } from '../../api/file'
import { baseName } from './components/tree'

const MAX_TABS = 8

export function useFileWorkspaceTabs(
  currentDir: Ref<string>,
  roots: Ref<FileRoot[]>,
  currentRoot: Ref<FileRoot | null>,
  navigate: (path: string) => void,
) {
  const paths = ref<string[]>([])

  const tabs = computed(() =>
    paths.value.map((path) => ({ path, name: baseName(path) || path })),
  )

  watch(
    currentDir,
    (dir) => {
      if (!dir || paths.value.includes(dir)) return
      paths.value.push(dir)
      if (paths.value.length > MAX_TABS) {
        const stale = paths.value.findIndex((path) => path !== dir)
        if (stale >= 0) paths.value.splice(stale, 1)
      }
    },
    { immediate: true },
  )

  function close(path: string) {
    const index = paths.value.indexOf(path)
    if (index < 0 || paths.value.length <= 1) return
    paths.value.splice(index, 1)
    if (path !== currentDir.value) return
    const fallback = paths.value[Math.min(index, paths.value.length - 1)]
    if (fallback) navigate(fallback)
  }

  function openRoot() {
    const root = currentRoot.value?.path ?? roots.value[0]?.path ?? ''
    if (root) navigate(root)
  }

  return { tabs, close, openRoot }
}
