<script setup lang="ts">
// Root list for the lazy directory tree. Child folders load only when opened;
// files stay in the table so the tree is an outline, not a second listing.
import { ref, watch } from 'vue'
import type { FileRoot } from '../../../api/file'
import { makeNode, under, type TreeNode } from './tree'
import FileTreeNode from './FileTreeNode.vue'

const props = defineProps<{
  roots: FileRoot[]
  currentDir: string
}>()
const emit = defineEmits<{ (e: 'select', path: string): void }>()

const nodes = ref<TreeNode[]>([])

watch(
  () => props.roots,
  (roots) => {
    nodes.value = roots.map((root) => {
      const node = makeNode(root.path, root.zone, root.write)
      if (props.currentDir && under(props.currentDir, root.path)) node.expanded = true
      return node
    })
  },
  { immediate: true, deep: true },
)
</script>

<template>
  <nav class="tree" aria-label="目录树">
    <p v-if="nodes.length === 0" class="hint">还没有可浏览的根目录。</p>
    <ul v-else class="tree-list">
      <FileTreeNode
        v-for="node in nodes"
        :key="node.path"
        :node="node"
        :current-dir="currentDir"
        @select="emit('select', $event)"
      />
    </ul>
  </nav>
</template>

<style scoped>
.tree {
  min-width: 0;
  height: 100%;
  overflow: auto;
  padding: var(--sp-8);
}

.tree-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: 0;
  padding: 0;
  list-style: none;
}

.hint {
  margin: var(--sp-4) 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
