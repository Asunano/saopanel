<script setup lang="ts">
// The operator's node context: one chip in the topbar, one popover on desktop
// and one dialog on a phone. The chip never hides an error: an unknown or
// offline selection stays visible instead of silently falling back.

import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { StatusTag, UiIcon, UiModal } from './ui'
import {
  currentNode,
  loadNodes,
  nodeList,
  nodeState,
  selectNode,
} from '../composables/useNodeContext'

const open = ref(false)
const sheet = ref(false)
const wrap = ref<HTMLElement | null>(null)

const label = computed(() => {
  if (!nodeState.nodeId) return '自动（最近活跃）'
  return currentNode.value?.name || nodeState.nodeId
})
const status = computed(() => currentNode.value?.status ?? '')
const phone = () => window.matchMedia('(max-width: 720px)').matches

function toggle() {
  void loadNodes(true)
  if (phone()) {
    sheet.value = true
    return
  }
  open.value = !open.value
}

function choose(id: string) {
  if (!selectNode(id)) return
  open.value = false
  sheet.value = false
}

function onPointer(event: PointerEvent) {
  if (!open.value) return
  if (!wrap.value?.contains(event.target as Node)) open.value = false
}

function onKey(event: KeyboardEvent) {
  if (event.key === 'Escape') open.value = false
}

onMounted(() => {
  document.addEventListener('pointerdown', onPointer)
  document.addEventListener('keydown', onKey)
})
onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onPointer)
  document.removeEventListener('keydown', onKey)
})
</script>

<template>
  <div ref="wrap" class="node-picker">
    <button
      type="button"
      class="node-chip"
      :class="{ 'node-chip-error': !!nodeState.error }"
      :aria-expanded="open || sheet"
      aria-haspopup="listbox"
      :aria-label="`当前节点：${label}，点击切换`"
      @click="toggle"
    >
      <UiIcon name="cpu" :size="14" />
      <span class="node-chip-label">{{ label }}</span>
      <StatusTag
        v-if="status"
        :tone="status === 'online' ? 'success' : 'neutral'"
        :text="status === 'online' ? '在线' : '离线'"
        dot
      />
      <UiIcon name="menu-unfold" :size="12" />
    </button>

    <div v-if="open" class="node-pop" role="listbox" aria-label="选择节点">
      <p v-if="nodeState.error" class="node-issue">{{ nodeState.error }}</p>
      <button
        type="button"
        class="node-option"
        role="option"
        :aria-selected="!nodeState.nodeId"
        @click="choose('')"
      >
        <span>自动（最近活跃）</span>
        <span class="node-option-hint">不指定节点</span>
      </button>
      <button
        v-for="node in nodeList"
        :key="node.id"
        type="button"
        class="node-option"
        role="option"
        :aria-selected="node.id === nodeState.nodeId"
        @click="choose(node.id)"
      >
        <span class="node-option-name">{{ node.name || node.id }}</span>
        <StatusTag
          :tone="node.status === 'online' ? 'success' : 'neutral'"
          :text="node.status === 'online' ? '在线' : '离线'"
          dot
        />
      </button>
      <p v-if="!nodeList.length" class="node-empty">还没有节点接入</p>
    </div>
  </div>

  <UiModal
    :visible="sheet"
    title="选择节点"
    :footer="false"
    :mask-closable="true"
    @cancel="sheet = false"
  >
    <div class="node-sheet" role="listbox" aria-label="选择节点">
      <p v-if="nodeState.error" class="node-issue">{{ nodeState.error }}</p>
      <button
        type="button"
        class="node-option"
        role="option"
        :aria-selected="!nodeState.nodeId"
        @click="choose('')"
      >
        <span>自动（最近活跃）</span>
      </button>
      <button
        v-for="node in nodeList"
        :key="node.id"
        type="button"
        class="node-option"
        role="option"
        :aria-selected="node.id === nodeState.nodeId"
        @click="choose(node.id)"
      >
        <span>{{ node.name || node.id }}</span>
        <StatusTag
          :tone="node.status === 'online' ? 'success' : 'neutral'"
          :text="node.status === 'online' ? '在线' : '离线'"
          dot
        />
      </button>
    </div>
  </UiModal>
</template>

<style scoped>
.node-picker {
  position: relative;
  min-width: 0;
}

.node-chip {
  display: inline-flex;
  align-items: center;
  gap: var(--sp-4);
  min-height: var(--control-height-sm);
  max-width: var(--size-260);
  padding: var(--sp-4) var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-2);
  color: var(--color-text-1);
  font-size: var(--fs-hint);
  cursor: pointer;
}

.node-chip:hover {
  border-color: rgb(var(--primary-6));
}

.node-chip:focus-visible {
  outline: 2px solid rgb(var(--primary-6));
  outline-offset: 2px;
}

.node-chip-error {
  border-color: rgb(var(--warning-6));
}

.node-chip-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.node-pop {
  position: absolute;
  top: calc(100% + var(--sp-8));
  right: 0;
  z-index: var(--z-popover);
  display: flex;
  flex-direction: column;
  min-width: var(--size-240);
  max-height: var(--size-320);
  overflow-y: auto;
  padding: var(--sp-4);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-popup);
  box-shadow: var(--shadow-card-hover);
}

.node-option {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
  width: 100%;
  padding: var(--sp-8);
  border: 0;
  border-radius: var(--border-radius-small);
  background: transparent;
  color: var(--color-text-1);
  font-size: var(--fs-body);
  text-align: left;
  cursor: pointer;
}

.node-option:hover,
.node-option[aria-selected='true'] {
  background: var(--color-fill-1);
}

.node-option-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.node-option-hint,
.node-empty {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.node-issue {
  margin: var(--sp-4) var(--sp-8);
  color: rgb(var(--warning-6));
  font-size: var(--fs-hint);
}

.node-empty {
  margin: var(--sp-8);
  text-align: center;
}

.node-sheet {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

@media (max-width: 720px) {
  .node-chip {
    max-width: var(--size-150);
  }
}
</style>
