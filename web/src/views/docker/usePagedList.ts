import { onMounted, onUnmounted, ref, watch, type Ref } from 'vue'
import { describeDockerError, type DockerListOptions } from '../../api/docker'

const PAGE_SIZE = 50

export interface PagedRows<T> {
  rows: T[]
  total: number
  hasMore: boolean
}

// Shared server-side search/pagination for the image and network tabs.
export function usePagedList<T>(
  fetchPage: (options: DockerListOptions) => Promise<PagedRows<T>>,
) {
  const items = ref([]) as Ref<T[]>
  const total = ref(0)
  const hasMore = ref(false)
  const search = ref('')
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
      const result = await fetchPage({ q: search.value.trim(), limit: PAGE_SIZE, offset })
      if (id !== requestId) return
      items.value = reset ? result.rows : [...items.value, ...result.rows]
      total.value = result.total
      hasMore.value = result.hasMore
    } catch (e) {
      if (id === requestId) error.value = describeDockerError(e)
    } finally {
      if (id === requestId) {
        loading.value = false
        loadingMore.value = false
      }
    }
  }

  watch(search, () => {
    if (timer) window.clearTimeout(timer)
    timer = window.setTimeout(() => void load(true), 300)
  })
  onMounted(() => void load(true))
  onUnmounted(() => {
    if (timer) window.clearTimeout(timer)
  })

  return {
    items,
    total,
    hasMore,
    search,
    loading,
    loadingMore,
    error,
    reload: () => load(true),
    loadMore: () => load(false),
  }
}
