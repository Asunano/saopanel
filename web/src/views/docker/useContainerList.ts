import { onMounted, onUnmounted, ref, watch } from 'vue'
import {
  describeDockerError,
  listContainers,
  type DockerContainer,
} from '../../api/docker'

const PAGE_SIZE = 50

// Server-side search plus append-only pagination: the table never renders a
// daemon's full 200-row answer, and a keystroke does not filter only the page
// that happened to be loaded.
export function useContainerList() {
  const items = ref<DockerContainer[]>([])
  const total = ref(0)
  const hasMore = ref(false)
  const search = ref('')
  const state = ref<'all' | 'running' | 'stopped'>('all')
  const loading = ref(false)
  const loadingMore = ref(false)
  const error = ref('')
  let timer: number | undefined
  let requestId = 0

  async function load(reset: boolean) {
    if (!reset && (loading.value || loadingMore.value)) return
    if (reset) loadingMore.value = false
    const id = ++requestId
    if (reset) {
      loading.value = true
      error.value = ''
    } else {
      loadingMore.value = true
    }
    const offset = reset ? 0 : items.value.length
    try {
      const result = await listContainers(true, {
        q: search.value.trim(),
        state: state.value,
        limit: PAGE_SIZE,
        offset,
      })
      if (id !== requestId) return
      const rows = result.containers ?? []
      items.value = reset ? rows : [...items.value, ...rows]
      total.value = result.total ?? result.count ?? items.value.length
      hasMore.value = !!result.has_more
    } catch (e) {
      if (id === requestId) error.value = describeDockerError(e)
    } finally {
      if (id === requestId) {
        loading.value = false
        loadingMore.value = false
      }
    }
  }

  function reload() {
    return load(true)
  }

  function loadMore() {
    return load(false)
  }

  watch([search, state], () => {
    if (timer) window.clearTimeout(timer)
    timer = window.setTimeout(() => void load(true), 300)
  })

  onMounted(() => void load(true))
  onUnmounted(() => {
    if (timer) window.clearTimeout(timer)
  })

  return { items, total, hasMore, search, state, loading, loadingMore, error, reload, loadMore }
}
