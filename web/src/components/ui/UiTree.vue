<script setup lang="ts">
// Tree forwards to Arco's <a-tree> and adds what Arco 2.59 leaves out: the tree roles and state, a roving
// tabindex with the arrow / Home / End / Enter map, and drops that start outside the tree (Arco's
// drag-and-drop only moves its own nodes). None of it changes how the tree looks. The node slots (title,
// icon, extra, switcher-icon, loading-icon, drag-icon) reach the caller as { node }: Arco calls them with
// two arguments and a slot can bind only one; a caller reads the node's state from the keys it passes.
import { nextTick, onBeforeUnmount, onMounted, ref, watchEffect } from 'vue'
// Types by path: the package root would re-type every Arco tag globally.
import type { TreeInstance } from '@arco-design/web-vue/es/tree'

type TreeKey = string | number
defineOptions({ inheritAttrs: false })

const emit = defineEmits<{
  (e: 'node-dragover', payload: { key: TreeKey; event: DragEvent }): void
  (e: 'node-drop', payload: { key: TreeKey; event: DragEvent }): void
}>()

const tree = ref<TreeInstance | null>(null)
const focusKey = ref<TreeKey | null>(null)
let observer: MutationObserver | null = null
// The treeitem that last took the focus, while the focus has not left the tree.
let focused: HTMLElement | null = null
let scheduled = false
const host = (): HTMLElement | null => (tree.value?.$el as HTMLElement | undefined) ?? null
const context = () => tree.value?.treeContext
// Only the nodes that are drawn: Arco hides a node's transition copy (display: none) while it leaves.
const items = (): HTMLElement[] =>
  Array.from(host()?.querySelectorAll<HTMLElement>('.arco-tree-node') ?? []).filter((node) => node.getClientRects().length > 0)
function nodeOf(key: TreeKey | null | undefined) {
  const map = context()?.key2TreeNode
  if (!map || key === null || key === undefined) return undefined
  // data-key is a string in the DOM; a numeric key is matched by value.
  return map.get(key) ?? map.get(Number(key))
}
function keyOf(el: HTMLElement | null | undefined): TreeKey | null {
  const raw = el?.dataset.key
  return raw ? (nodeOf(raw) ? raw : nodeOf(Number(raw)) ? Number(raw) : raw) : null
}
function nodeFor(event: Event): HTMLElement | null {
  const el = host()
  const node = event.target instanceof Element ? event.target.closest<HTMLElement>('.arco-tree-node') : null
  return node && el?.contains(node) ? node : null
}
function attr(el: HTMLElement, name: string, value: string | null) {
  if (value === null) el.removeAttribute(name)
  else el.setAttribute(name, value)
}
function sync() {
  const el = host()
  const c = context()
  if (!el || !c) return
  const nodes = items()
  const present = new Set(nodes.map(keyOf).filter((key) => key !== null))
  // The tree never loses its only tab stop: a node that left the DOM hands it to the nearest ancestor still rendered.
  if (focusKey.value === null || !present.has(focusKey.value)) {
    const parents = focusKey.value === null ? [] : [...(nodeOf(focusKey.value)?.pathParentKeys ?? [])].reverse()
    focusKey.value = parents.find((key) => present.has(key)) ?? keyOf(nodes[0])
  }
  attr(el, 'role', 'tree')
  for (const node of nodes) {
    const key = keyOf(node) as TreeKey
    const data = nodeOf(key)
    // A flat tree states the hierarchy with aria-level, so it also states how many siblings a node has.
    const siblings = data?.parent?.children ?? c.flattenTreeData.filter((entry) => entry.parentKey === undefined)
    attr(node, 'role', 'treeitem')
    attr(node, 'tabindex', key === focusKey.value ? '0' : '-1')
    attr(node, 'aria-level', String(Number(node.dataset.level ?? 0) + 1))
    attr(node, 'aria-setsize', String(siblings.length))
    attr(node, 'aria-posinset', String(Math.max(1, siblings.findIndex((entry) => entry.key === data?.key) + 1)))
    // A leaf has no open state to report.
    attr(node, 'aria-expanded', data && !data.isLeaf ? String(c.expandedKeys.includes(key)) : null)
    attr(node, 'aria-selected', c.treeProps.selectable !== false ? String(c.selectedKeys.includes(key)) : null)
    attr(node, 'aria-busy', c.loadingKeys.includes(key) ? 'true' : null)
  }
  // Arco hides or re-creates a node while it animates; one that can no longer hold the focus hands it back to its tab stop.
  const lost = !!focused && !focused.getClientRects().length && document.activeElement === document.body
  const owner = lost ? nodes.find((node) => keyOf(node) === focusKey.value) : null
  if (owner) (focused = owner), owner.focus()
}
// What Arco's own switcher does: a node whose children are not loaded asks load-more first, and the tree expands
// it once that promise resolves. Arco drops a toggle that lands while that node's own transition runs.
function setExpanded(key: TreeKey, expanded: boolean, event: Event) {
  const c = context()
  const data = nodeOf(key)
  if (!c || !data || data.isLeaf) return
  if (c.currentExpandKeys.includes(key)) return void window.setTimeout(() => setExpanded(key, expanded, event), 260)
  if (expanded && !data.children?.length && c.onLoadMore) void c.onLoadMore(key)
  else c.onExpand(expanded, key, event)
}
// The switcher's click takes that path too, so a click inside the node's transition is asked again afterwards.
function onClick(event: MouseEvent) {
  if (!(event.target instanceof Element) || !event.target.closest('.arco-tree-node-switcher')) return
  const c = context()
  const key = keyOf(nodeFor(event))
  if (key === null || !c) return
  event.stopPropagation()
  setExpanded(key, !c.expandedKeys.includes(key), event)
}
function onKeydown(event: KeyboardEvent) {
  if (event.altKey || event.ctrlKey || event.metaKey) return
  const node = nodeFor(event)
  const key = keyOf(node)
  if (!node || key === null) return
  const pressed = event.key
  // Enter and Space belong to a control a slot put inside the node.
  if (event.target !== node && (pressed === 'Enter' || pressed === ' ')) return
  const c = context()
  const data = nodeOf(key)
  const nodes = items()
  const index = nodes.indexOf(node)
  if (!c || !data || index < 0) return
  const find = (target: TreeKey | undefined) =>
    target === undefined ? undefined : nodes.find((entry) => keyOf(entry) === target)
  let next: HTMLElement | undefined
  if (pressed === 'ArrowDown') next = nodes[index + 1]
  else if (pressed === 'ArrowUp') next = nodes[index - 1]
  else if (pressed === 'Home') next = nodes[0]
  else if (pressed === 'End') next = nodes[nodes.length - 1]
  else if (pressed === 'ArrowRight') {
    // Closed: open it, the focus stays. Open: step into the first child.
    if (!c.expandedKeys.includes(key)) setExpanded(key, true, event)
    else next = find(data.children?.[0]?.key)
  } else if (pressed === 'ArrowLeft') {
    // Open: close it. Closed: go back to the parent.
    if (c.expandedKeys.includes(key)) setExpanded(key, false, event)
    else next = find(data.parentKey)
  } else if (pressed === 'Enter') {
    // Activating a node is what a pointer click on its title is.
    node.querySelector<HTMLElement>('.arco-tree-node-title')?.click()
  } else return
  event.preventDefault()
  event.stopPropagation()
  next?.focus()
}
function onFocusIn(event: FocusEvent) {
  const node = nodeFor(event)
  focused = node
  const key = keyOf(node)
  if (key === null || key === focusKey.value) return
  focusKey.value = key
  schedule()
}
function onFocusOut() {
  const el = focused
  // A node that can still hold the focus lost it to the user; one Arco hid or re-created lost it to the page.
  void nextTick(() => {
    if (focused === el && !host()?.contains(document.activeElement) && (el?.getClientRects().length ?? 0) > 0) focused = null
  })
}
// Arco's own handlers are kept out of these drags: on a node that is not draggable its title latches the
// drag-over highlight (its dragleave and drop return early) and no dragend clears it. The page accepts a
// drag by calling preventDefault() on the dragover.
function onDragOver(event: DragEvent) {
  const key = delegated(event)
  if (key === null) return
  emit('node-dragover', { key, event })
  event.stopPropagation()
}
function onDrop(event: DragEvent) {
  const key = delegated(event)
  if (key !== null) emit('node-drop', { key, event })
}
function delegated(event: Event): TreeKey | null {
  const key = keyOf(nodeFor(event))
  // A draggable tree keeps Arco's own drag-and-drop.
  return context()?.treeProps.draggable ? null : key
}
function schedule() {
  if (scheduled) return
  scheduled = true
  void nextTick(sync).finally(() => (scheduled = false))
}
onMounted(() => {
  const el = host()
  if (!el) return
  el.addEventListener('keydown', onKeydown)
  el.addEventListener('focusin', onFocusIn)
  el.addEventListener('focusout', onFocusOut)
  el.addEventListener('click', onClick, true)
  // Capture: Arco's title handler stops dragover from bubbling to the root.
  el.addEventListener('dragover', onDragOver, true)
  el.addEventListener('drop', onDrop, true)
  observer = new MutationObserver(schedule)
  observer.observe(el, { childList: true, subtree: true, attributes: true, attributeFilter: ['class', 'data-key'] })
  sync()
})
onBeforeUnmount(() => observer?.disconnect())
watchEffect(() => {
  // Arco re-renders itself when its state changes, which does not re-render this wrapper.
  const c = context()
  if (c) void [c.expandedKeys, c.selectedKeys, c.loadingKeys, c.flattenTreeData]
  schedule()
  // A transition Arco abandoned (its list was re-created under it) never reports its end and leaves the node locked.
  const animating = [...(c?.currentExpandKeys ?? [])]
  if (animating.length) window.setTimeout(() => animating.forEach((key) => context()?.currentExpandKeys.includes(key) && context()?.onExpandEnd(key)), 600)
})
// Arco reaches its lazy loader only from its switcher; this is that entry point for a page.
defineExpose({ loadNode: (key: TreeKey): Promise<void> | undefined => context()?.onLoadMore?.(key) })
</script>

<template>
  <a-tree ref="tree" v-bind="$attrs">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="node">
      <slot :name="slotName" :node="node" />
    </template>
  </a-tree>
</template>
