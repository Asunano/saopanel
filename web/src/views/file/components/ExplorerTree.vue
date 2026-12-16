<script setup lang="ts">
// The left pane: one "This server" root plus the trash entry point. The tree
// itself is Arco's, through UiTree: a node is data, opening one asks Arco's
// load-more hook for its subfolders, and the current directory is the tree's
// selected key. UiTree owns the treeitem roles, the roving tabindex and the
// arrow-key map, so this file only decides what the tree knows and what a
// click, a drop or a navigation means.
import { onMounted, ref, watch } from 'vue'
import { listFiles } from '../../../api/file'
import { UiButton, UiTree } from '../../../components/ui'

// One directory. `isLeaf` is what Arco reads to decide whether a node has a
// switcher: until a folder is loaded nobody knows, so it is left out and the
// node offers to open; a folder that turned out to hold no subfolders gets it.
interface DirNode {
  key: string
  title: string
  children?: DirNode[]
  isLeaf?: boolean
  loaded?: boolean
  failed?: string
}

const props = defineProps<{ currentDir: string; hidden: boolean }>()
const emit = defineEmits<{
  (e: 'navigate', path: string): void
  (e: 'trash'): void
  (e: 'drop-paths', dest: string, paths: string[]): void
  (e: 'drop-files', dest: string, files: File[]): void
}>()

const tree = ref<InstanceType<typeof UiTree> | null>(null)
const data = ref<DirNode[]>([{ key: '/', title: '根目录' }])
const expanded = ref<string[]>([])

// Arco's load-more: the node it hands over is the very object in `data`, so
// filling its children re-renders the tree. A folder is read once — toggling
// "hidden files" reloads the listing, not the tree, exactly as before.
async function loadMore(node: { key?: string | number }): Promise<void> {
  const dir = node as DirNode
  if (!dir.key || dir.loaded) return
  dir.failed = ''
  try {
    const res = await listFiles(dir.key, { hidden: props.hidden, limit: 500 })
    dir.children = res.entries
      .filter((entry) => entry.dir)
      .map((entry) => ({ key: entry.path, title: entry.name }))
    dir.loaded = true
    // A folder with no subfolders is a leaf: Arco then draws no switcher for
    // it, and there is nothing left to expand.
    if (!dir.children.length) dir.isLeaf = true
  } catch {
    // Resolved, not thrown: Arco logs a rejected load-more as a console
    // error. The folder still opens, and the row says why it is empty.
    dir.failed = '无法展开'
  }
}

// Opening a folder is what a click on a closed one does, and what the tree
// does when the page arrives at a directory below it.
function openNode(path: string) {
  if (!path || expanded.value.includes(path)) return
  void tree.value?.loadNode(path)
}

function onExpanded(keys: (string | number)[]) {
  expanded.value = keys.map(String)
}

function onSelect(_keys: (string | number)[], info: { node?: { key?: string | number } }) {
  const path = String(info.node?.key ?? '')
  if (!path) return
  emit('navigate', path)
  // A label click never collapses a folder; it opens a closed one.
  openNode(path)
}

// Keep the path to the current directory open as the page navigates. The
// ancestors are opened in order, root first, because each one's children have
// to exist before the next one is a node of the tree.
async function reveal(dir: string) {
  if (dir === '/') return
  const parts = dir.split('/').filter(Boolean)
  let path = ''
  for (const part of parts) {
    const ancestor = path || '/'
    if (!expanded.value.includes(ancestor)) await tree.value?.loadNode(ancestor)
    // The chain stops at the first ancestor the tree does not know: nothing
    // below it has been loaded, so there is no node to open.
    if (!expanded.value.includes(ancestor)) return
    path = `${path}/${part}`
  }
}

function hasInternal(event: DragEvent): boolean {
  return Array.from(event.dataTransfer?.types ?? []).includes('application/x-saopanel-paths')
}

// Dropping internal paths on a folder moves them there. External file drops
// are not accepted here: the tree is a place for moving, and the listing owns
// uploads.
function onNodeDragOver({ event }: { event: DragEvent }) {
  if (!hasInternal(event)) return
  event.preventDefault()
  if (event.dataTransfer) event.dataTransfer.dropEffect = 'move'
}

function onNodeDrop({ key, event }: { key: string | number; event: DragEvent }) {
  const dest = String(key)
  const raw = event.dataTransfer?.getData('application/x-saopanel-paths')
  const files = Array.from(event.dataTransfer?.files ?? [])
  if (raw) {
    event.preventDefault()
    event.stopPropagation()
    const paths = JSON.parse(raw) as string[]
    emit('drop-paths', dest, paths.filter((path) => path !== dest))
    return
  }
  if (files.length) {
    event.preventDefault()
    event.stopPropagation()
    emit('drop-files', dest, files)
  }
}

onMounted(() => {
  void reveal(props.currentDir)
})
watch(() => props.currentDir, (dir) => {
  void reveal(dir)
})
</script>

<template>
  <aside class="tree" aria-label="目录树">
    <header class="head">
      <span class="title">服务器</span>
      <span class="hint mono">/</span>
    </header>
    <UiTree
      ref="tree"
      class="roots"
      :data="data"
      :expanded-keys="expanded"
      :selected-keys="[currentDir]"
      :default-expand-all="false"
      :load-more="loadMore"
      block-node
      aria-label="服务器目录"
      @update:expanded-keys="onExpanded"
      @select="onSelect"
      @node-dragover="onNodeDragOver"
      @node-drop="onNodeDrop"
    >
      <!-- The folder glyph is decoration: the treeitem is named by its title. -->
      <template #icon><span aria-hidden="true">📁</span></template>
      <!-- A failed expansion has no other way to reach a screen reader. -->
      <template #extra="{ node }"><span v-if="node.failed" class="hint">{{ node.failed }}</span></template>
    </UiTree>
    <div class="foot">
      <UiButton size="small" long @click="emit('trash')">回收站</UiButton>
    </div>
  </aside>
</template>

<style scoped>
/* The pane sits on the card's bg-2 body: only the divider between the tree and
   the listing is this component's, not a background of its own. */
.tree {
  display: flex;
  width: var(--size-260);
  flex: 0 0 auto;
  flex-direction: column;
  min-height: 0;
  border-right: 1px solid var(--color-border-2);
}
.head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  padding: var(--sp-12) var(--sp-12) var(--sp-8);
  border-bottom: 1px solid var(--color-border-2);
}
.title { font-weight: 600; }
/* Layout only: the tree's own look is Arco's. */
.roots { flex: 1; min-height: 0; padding: var(--sp-8); overflow: auto; }
.foot { padding: var(--sp-8); border-top: 1px solid var(--color-border-2); }
@media (max-width: 900px) {
  /* Stacked above the listing, the tree owns the full width and a bounded
     height so it cannot push the table off screen. */
  .tree {
    width: 100%;
    max-height: 38vh;
    border-right: 0;
    border-bottom: 1px solid var(--color-border-2);
  }
}

@media (max-width: 720px) {
  /* On a phone the breadcrumb, the up button and the trash action already cover
     navigation; a tree pane above the files is 160px of chrome for one root. */
  .tree {
    display: none;
  }
}
</style>
