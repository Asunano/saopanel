// State and data flow for the Redis keyspace surface: DB selection, cursor
// SCAN with history, local pagination, row selection, per-visible-page key
// details and reload/reset for mutations and connection switches. Kept out of
// the SFC so the component script stays within the size budget.
import { computed, onMounted, ref, watch } from 'vue'
import {
  getRedisKey,
  scanRedisKeys,
  type RedisStatus,
  type RedisValue,
} from '../../../../api/redis'
import { describeApiError } from '../../../../errors'
import { toast } from '../../../../components/ui'
import { escapeGlob, previewValue, ttlLabel } from './redisFormat'

type DetailState = { status: 'loading' | 'ok' | 'error'; value?: RedisValue }
type HistoryMode = 'reset' | 'push' | 'pop' | 'keep'
type RowKey = string | number

export function useRedisKeyspace(
  status: () => RedisStatus | null,
  active: () => boolean,
  conn: () => string,
) {
  const selectedDB = ref(0)
  const prefix = ref('')
  const keys = ref<string[]>([])
  const skipped = ref(0)
  const currentCursor = ref('0')
  const nextCursor = ref('0')
  const history = ref<string[]>([])
  const scanLoading = ref(false)
  const scanError = ref('')
  const loaded = ref(false)
  const page = ref(1)
  const pageSize = ref(10)
  const details = ref<Record<string, DetailState>>({})
  const selectedKeys = ref<RowKey[]>([])

  const selectedKey = ref('')
  const detail = ref<RedisValue | null>(null)
  const detailLoading = ref(false)
  const detailError = ref('')
  const detailOpen = ref(false)

  let scanToken = 0
  let pageToken = 0
  let openToken = 0

  // DB0..DB15 always exist, and any higher DB reported by INFO is appended.
  const dbTabs = computed(() => {
    const dbs = status()?.dbs ?? []
    const counts = new Map(dbs.map((db) => [db.index, db.keys]))
    const max = Math.max(15, selectedDB.value, ...dbs.map((db) => db.index))
    const tabs: { index: number; keys: number }[] = []
    for (let index = 0; index <= max; index += 1) {
      tabs.push({ index, keys: counts.get(index) ?? 0 })
    }
    return tabs
  })

  const dbCount = computed(() => {
    const row = status()?.dbs?.find((db) => db.index === selectedDB.value)
    return row ? row.keys : keys.value.length
  })

  const match = computed(() => (prefix.value ? `${escapeGlob(prefix.value)}*` : '*'))
  const filtered = computed(() => prefix.value !== '')

  const pagedKeys = computed(() => {
    const start = (page.value - 1) * pageSize.value
    return keys.value.slice(start, start + pageSize.value)
  })

  const rows = computed(() =>
    pagedKeys.value.map((key) => {
      const state = details.value[key]
      const value = state?.status === 'ok' ? state.value : null
      return {
        key,
        loading: state?.status === 'loading',
        preview: value ? previewValue(value) : '—',
        type: value?.type ?? '—',
        length: value ? String(value.length) : '—',
        ttl: value ? ttlLabel(value.ttl) : '—',
      }
    }),
  )

  async function loadVisibleDetails() {
    const token = ++pageToken
    const visible = pagedKeys.value
    const initial: Record<string, DetailState> = {}
    for (const key of visible) initial[key] = { status: 'loading' }
    details.value = initial
    const failures: string[] = []
    await Promise.all(
      visible.map(async (key) => {
        try {
          const value = await getRedisKey(key, selectedDB.value, conn())
          if (token !== pageToken) return
          details.value = { ...details.value, [key]: { status: 'ok', value } }
        } catch (e) {
          if (token !== pageToken) return
          details.value = { ...details.value, [key]: { status: 'error' } }
          failures.push(describeApiError(e))
        }
      }),
    )
    if (token !== pageToken) return
    if (failures.length && active()) {
      toast.error(`部分 key 详情读取失败：${failures[0]}`)
    }
  }

  async function loadPage(at: string, mode: HistoryMode, explicit: boolean): Promise<boolean> {
    const token = ++scanToken
    scanLoading.value = true
    selectedKeys.value = []
    try {
      const result = await scanRedisKeys(match.value, at, selectedDB.value, conn())
      if (token !== scanToken) return false
      if (mode === 'push') history.value = [...history.value, currentCursor.value]
      else if (mode === 'pop') history.value = history.value.slice(0, -1)
      else if (mode === 'reset') history.value = []
      keys.value = result.keys ?? []
      skipped.value = result.skipped ?? 0
      currentCursor.value = at
      nextCursor.value = result.cursor || '0'
      scanError.value = ''
      loaded.value = true
      page.value = 1
      selectedKeys.value = []
      void loadVisibleDetails()
      return true
    } catch (e) {
      if (token !== scanToken) return false
      const message = describeApiError(e)
      scanError.value = message
      if (explicit || active()) toast.error(`读取 keyspace 失败：${message}`)
      return false
    } finally {
      if (token === scanToken) scanLoading.value = false
    }
  }

  function closeDetail() {
    openToken += 1
    detailOpen.value = false
    selectedKey.value = ''
    detail.value = null
    detailError.value = ''
    detailLoading.value = false
  }

  function resetState(index: number) {
    selectedDB.value = index
    prefix.value = ''
    keys.value = []
    skipped.value = 0
    currentCursor.value = '0'
    nextCursor.value = '0'
    history.value = []
    page.value = 1
    pageToken += 1
    details.value = {}
    selectedKeys.value = []
    loaded.value = false
    scanError.value = ''
    closeDetail()
  }

  function search() {
    closeDetail()
    void loadPage('0', 'reset', true)
  }

  function showAllKeys() {
    prefix.value = ''
    search()
  }

  function reload(explicit = true) {
    return loadPage(currentCursor.value, 'keep', explicit)
  }

  function refreshFromStart() {
    page.value = 1
    currentCursor.value = '0'
    nextCursor.value = '0'
    history.value = []
    keys.value = []
    skipped.value = 0
    pageToken += 1
    details.value = {}
    selectedKeys.value = []
    loaded.value = false
    scanError.value = ''
    closeDetail()
    return loadPage('0', 'reset', true)
  }

  function selectDB(index: number) {
    if (index === selectedDB.value) return
    resetState(index)
    void loadPage('0', 'reset', true)
  }

  function next() {
    if (nextCursor.value === '0' || scanLoading.value) return
    closeDetail()
    void loadPage(nextCursor.value, 'push', true)
  }

  function previous() {
    if (!history.value.length || scanLoading.value) return
    closeDetail()
    void loadPage(history.value[history.value.length - 1], 'pop', true)
  }

  function onPageChange(nextPage: number) {
    if (nextPage === page.value) return
    page.value = nextPage
    selectedKeys.value = []
    void loadVisibleDetails()
  }

  function onPageSizeChange(size: number) {
    pageSize.value = size
    page.value = 1
    selectedKeys.value = []
    void loadVisibleDetails()
  }

  function emptyAction() {
    if (scanError.value && !loaded.value) {
      void loadPage('0', 'reset', true)
    } else if (filtered.value) {
      showAllKeys()
    } else {
      search()
    }
  }

  async function openKey(key: string) {
    if (detailOpen.value && selectedKey.value === key && detailLoading.value) return
    selectedKey.value = key
    detail.value = null
    detailError.value = ''
    detailLoading.value = true
    detailOpen.value = true
    const token = ++openToken
    try {
      const value = await getRedisKey(key, selectedDB.value, conn())
      if (token !== openToken) return
      detail.value = value
    } catch (e) {
      if (token !== openToken) return
      const message = describeApiError(e)
      detailError.value = message
      if (active()) toast.error(`读取 key 详情失败：${message}`)
    } finally {
      if (token === openToken) detailLoading.value = false
    }
  }

  watch(active, (isActive, was) => {
    if (isActive && was === false && scanError.value && !loaded.value) {
      toast.error(`读取 keyspace 失败：${scanError.value}`)
    }
  })

  watch(conn, () => {
    resetState(0)
    void loadPage('0', 'reset', active())
  })

  onMounted(() => {
    void loadPage('0', 'reset', false)
  })

  return {
    selectedDB,
    prefix,
    keys,
    skipped,
    currentCursor,
    nextCursor,
    history,
    scanLoading,
    scanError,
    page,
    pageSize,
    dbTabs,
    dbCount,
    filtered,
    rows,
    selectedKeys,
    search,
    showAllKeys,
    reload,
    refreshFromStart,
    selectDB,
    next,
    previous,
    onPageChange,
    onPageSizeChange,
    emptyAction,
    openKey,
    closeDetail,
    selectedKey,
    detail,
    detailLoading,
    detailError,
    detailOpen,
  }
}
