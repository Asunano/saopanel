// One node selection for the whole panel. The topbar chip, Dashboard, Monitor
// and the AI chat all read this store, so a switch is visible everywhere and
// every request that names a node names the same one.

import { computed, reactive, ref, watch } from 'vue'
import { useRoute, useRouter, type RouteLocationNormalizedLoaded, type Router } from 'vue-router'
import { api, type NodeView } from '../api'
import { toast } from '../components/ui'
import { describeApiError } from '../errors'

const STORAGE_KEY = 'saopanel.node_id'

export const nodeState = reactive({
  nodeId: '',
  loaded: false,
  loading: false,
  error: '',
  // epoch changes only when the effective node changes; pages watch it to
  // discard in-flight responses from the previous node.
  epoch: 0,
})

export const nodeList = ref<NodeView[]>([])

export const currentNode = computed(() =>
  nodeList.value.find((node) => node.id === nodeState.nodeId),
)

/** The node a read-only page should show: explicit selection, else first online. */
export const primaryNode = computed(
  () =>
    currentNode.value ??
    nodeList.value.find((node) => node.status === 'online') ??
    nodeList.value[0],
)

/** The selector sent with a request; empty means "most recently active". */
export function activeNodeId(): string {
  return nodeState.nodeId
}

let nav: { route: RouteLocationNormalizedLoaded; router: Router } | null = null
let inFlight: Promise<void> | null = null
let lastIssue = ''

function readStored(): string {
  try {
    return localStorage.getItem(STORAGE_KEY) ?? ''
  } catch {
    return ''
  }
}

function persist(id: string) {
  try {
    if (id) localStorage.setItem(STORAGE_KEY, id)
    else localStorage.removeItem(STORAGE_KEY)
  } catch {
    // A private window with storage disabled must still be able to switch.
  }
}

function queryNode(route: RouteLocationNormalizedLoaded): string {
  const raw = route.query.node
  return (Array.isArray(raw) ? raw[0] : raw)?.toString() ?? ''
}

function labelOf(id: string): string {
  return nodeList.value.find((node) => node.id === id)?.name || id
}

function apply(id: string) {
  if (id === nodeState.nodeId) return
  nodeState.nodeId = id
  nodeState.epoch += 1
}

function noteIssue(key: string, show: () => void) {
  if (lastIssue === key) return
  lastIssue = key
  show()
}

function validateSelection(announce: boolean): boolean {
  if (!nodeState.nodeId) {
    nodeState.error = ''
    lastIssue = ''
    return true
  }
  const node = currentNode.value
  if (!node) {
    nodeState.error = `节点 ${nodeState.nodeId} 尚未接入当前面板`
    if (announce) {
      noteIssue(`missing:${nodeState.nodeId}`, () =>
        toast.error(`节点 ${nodeState.nodeId} 不存在或尚未接入，未切换执行目标。`),
      )
    }
    return false
  }
  if (node.status !== 'online') {
    nodeState.error = `节点 ${labelOf(node.id)} 当前离线，工具调用会失败`
    if (announce) {
      noteIssue(`offline:${node.id}`, () =>
        toast.warning(`节点 ${labelOf(node.id)} 当前离线；可以继续查看，但操作会失败。`),
      )
    }
    return false
  }
  nodeState.error = ''
  lastIssue = ''
  return true
}

/** Refresh the roster once per call; concurrent callers share the request. */
export function loadNodes(force = false): Promise<void> {
  if (inFlight) return inFlight
  if (nodeState.loaded && !force) return Promise.resolve()
  nodeState.loading = true
  inFlight = api
    .nodes()
    .then((result) => {
      nodeList.value = result.nodes
      nodeState.loaded = true
      validateSelection(true)
    })
    .catch((error: unknown) => {
      nodeState.error = describeApiError(error)
    })
    .finally(() => {
      nodeState.loading = false
      inFlight = null
    })
  return inFlight
}

/**
 * Select a node. An empty id means "most recently active" and is a valid
 * choice. Unknown ids are refused; offline ids are allowed with a warning so
 * the operator can still inspect them.
 */
export function selectNode(id: string): boolean {
  const next = id.trim()
  if (next) {
    const node = nodeList.value.find((item) => item.id === next)
    if (!node) {
      toast.error(`节点 ${next} 不存在或尚未接入，未切换执行目标。`)
      return false
    }
    if (node.status !== 'online') {
      toast.warning(`节点 ${labelOf(next)} 当前离线；操作会失败，可稍后重试。`)
    }
  }
  apply(next)
  persist(next)
  validateSelection(false)
  if (nav) {
    const query = { ...nav.route.query }
    if (next) query.node = next
    else delete query.node
    void nav.router.replace({ query })
  }
  return true
}

/**
 * Wire the store to the router and load the roster. Call once from AppShell:
 * child components import the state and actions above instead of calling this
 * again, so one mount owns exactly one watcher.
 */
export function useNodeContext() {
  const route = useRoute()
  const router = useRouter()
  nav = { route, router }

  const initial = queryNode(route)
  if (initial) {
    apply(initial)
    persist(initial)
  } else if (!nodeState.loaded) {
    const stored = readStored()
    if (stored) apply(stored)
  }

  watch(
    () => queryNode(route),
    (id) => {
      if (!id || id === nodeState.nodeId) return
      apply(id)
      persist(id)
      // The first load may still be in flight; validateSelection runs again
      // when the roster arrives.
      if (nodeState.loaded) validateSelection(true)
    },
  )

  void loadNodes()

  return {
    state: nodeState,
    nodes: nodeList,
    currentNode,
    primaryNode,
    selectNode,
    loadNodes,
  }
}
