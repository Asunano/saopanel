<script setup lang="ts">
import type { FileRoot } from '../../../api/file'
import { UiButton } from '../../../components/ui'
import FileTree from './FileTree.vue'

defineProps<{
  roots: FileRoot[]
  currentDir: string
  open: boolean
}>()
const emit = defineEmits<{
  (e: 'select', path: string): void
  (e: 'close'): void
}>()
</script>

<template>
  <button
    v-if="open"
    type="button"
    class="tree-backdrop"
    aria-label="关闭目录树"
    @click="emit('close')"
  />
  <aside class="file-tree-pane" :class="{ 'is-open': open }" aria-label="目录树">
    <header class="file-tree-head">
      <strong>目录</strong>
      <UiButton class="tree-close" size="small" @click="emit('close')">关闭</UiButton>
    </header>
    <div class="file-tree-scroll">
      <FileTree
        class="file-tree-fill"
        :roots="roots"
        :current-dir="currentDir"
        @select="emit('select', $event)"
      />
    </div>
  </aside>
</template>

<style scoped>
.file-tree-pane {
  display: flex;
  width: 232px;
  min-height: 0;
  flex: 0 0 232px;
  flex-direction: column;
  overflow: hidden;
  border-right: 1px solid var(--color-border-2);
  background: var(--color-fill-1);
}

.file-tree-head {
  display: flex;
  min-height: var(--table-header-height);
  flex: 0 0 auto;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
  padding: 0 var(--sp-12);
  border-bottom: 1px solid var(--color-border-2);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.file-tree-scroll {
  display: flex;
  min-height: 0;
  flex: 1;
  overflow: hidden;
}

/* FileTree's own root carries the scrolling, so the pane only has to let it
   grow; the class is passed in instead of reaching for its .tree class. */
.file-tree-fill {
  min-height: 0;
  flex: 1;
}

.tree-close,
.tree-backdrop {
  display: none;
}

@media (max-width: 900px) {
  .tree-close {
    display: inline-flex;
  }

  .tree-backdrop {
    position: absolute;
    inset: 0;
    z-index: var(--z-popover);
    display: block;
    padding: 0;
    border: 0;
    background: rgba(0, 0, 0, 0.32);
    cursor: pointer;
  }

  .file-tree-pane {
    position: absolute;
    inset: 0 auto 0 0;
    z-index: var(--z-popover-top);
    display: none;
    width: min(var(--size-320), 86vw);
    flex-basis: auto;
    border-right: 1px solid var(--color-border-2);
    box-shadow: var(--shadow-overlay);
  }

  .file-tree-pane.is-open {
    display: flex;
  }

  .file-tree-head {
    background: var(--color-bg-2);
  }
}
</style>
