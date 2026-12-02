<script setup lang="ts">
import { ref, watch } from 'vue'
import { describeFileError, listFiles } from '../../../api/file'
import { UiIcon } from '../../../components/ui'
import { under, type TreeNode } from './tree'

const props = defineProps<{
  node: TreeNode
  currentDir: string
}>()
const emit = defineEmits<{ (e: 'select', path: string): void }>()

const busy = ref(false)

async function open(select = true) {
  if (select) emit('select', props.node.path)
  if (props.node.children !== null || busy.value) {
    props.node.expanded = true
    return
  }
  busy.value = true
  props.node.expanded = true
  props.node.error = ''
  try {
    const listing = await listFiles(props.node.path)
    props.node.children = listing.entries
      .filter((entry) => entry.dir)
      .map((entry) => ({
        path: entry.path,
        name: entry.name,
        children: null,
        expanded: false,
        loading: false,
        error: '',
      }))
  } catch (e) {
    props.node.error = describeFileError(e)
  } finally {
    busy.value = false
  }
}

function toggle() {
  if (props.node.expanded && props.node.children !== null) props.node.expanded = false
  else void open(false)
}

watch(
  () => props.currentDir,
  (dir) => {
    if (under(dir, props.node.path) && !props.node.expanded) {
      void open(false)
    }
  },
  { immediate: true },
)
</script>

<template>
  <li>
    <div class="node" :class="{ active: node.path === currentDir }">
      <button
        type="button"
        class="chevron"
        :aria-label="node.expanded ? '折叠' : '展开'"
        @click="toggle"
      >
        {{ node.expanded ? '▾' : '▸' }}
      </button>
      <button type="button" class="label" :title="node.path" @click="open()">
        <UiIcon name="folder" :size="14" />
        <span class="name">{{ node.name }}</span>
        <span v-if="node.zone" class="zone">{{ node.zone }}</span>
      </button>
    </div>
    <p v-if="busy" class="hint indent">读取中…</p>
    <p v-else-if="node.error" class="hint indent error">{{ node.error }}</p>
    <ul v-else-if="node.expanded && node.children" class="tree-list indent">
      <FileTreeNode
        v-for="child in node.children"
        :key="child.path"
        :node="child"
        :current-dir="currentDir"
        @select="emit('select', $event)"
      />
      <li v-if="node.children.length === 0" class="hint indent">没有子目录</li>
    </ul>
  </li>
</template>

<style scoped>
.tree-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: 0;
  padding: 0;
  list-style: none;
}

.indent {
  margin-top: var(--sp-4);
  padding-left: var(--sp-16);
}

.node {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: var(--sp-4);
  border-radius: var(--border-radius-small);
}

.node:hover,
.node.active {
  background: var(--color-fill-1);
}

.node.active .name {
  color: rgb(var(--primary-6));
  font-weight: 600;
}

.chevron {
  display: grid;
  width: var(--size-18);
  height: 24px;
  flex: 0 0 18px;
  place-items: center;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--color-text-3);
  cursor: pointer;
  font-size: var(--fs-hint);
}

.label {
  display: flex;
  min-width: 0;
  flex: 1;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-4) var(--sp-8) var(--sp-4) 0;
  border: 0;
  background: transparent;
  color: var(--color-text-2);
  cursor: pointer;
  font: inherit;
  font-size: var(--fs-hint);
  text-align: left;
}

.name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.zone {
  margin-left: auto;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.hint {
  margin: var(--sp-4) 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  overflow-wrap: anywhere;
}

.error {
  color: rgb(var(--danger-6));
}
</style>
