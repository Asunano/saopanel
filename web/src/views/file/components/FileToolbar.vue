<script setup lang="ts">
import { computed, ref } from 'vue'
import type { FileRoot } from '../../../api/file'
import { UiButton, UiInput, UiSelect } from '../../../components/ui'

const props = defineProps<{
  roots: FileRoot[]
  currentDir: string
  rootPath: string
  breadcrumbs: { name: string; path: string }[]
  writable: boolean
  loading: boolean
  busy: boolean
  uploadProgress: number
  uploadName: string
  uploadIndex: number
  uploadCount: number
  selectedCount: number
  view: 'list' | 'grid'
  treeOpen: boolean
}>()
const path = defineModel<string>('path', { required: true })
const emit = defineEmits<{
  (e: 'navigate'): void
  (e: 'up'): void
  (e: 'refresh'): void
  (e: 'mkdir'): void
  (e: 'upload', files: File[]): void
  (e: 'root', path: string): void
  (e: 'crumb', path: string): void
  (e: 'compress'): void
  (e: 'trash'): void
  (e: 'view', view: 'list' | 'grid'): void
  (e: 'toggle-tree'): void
}>()
const fileInput = ref<HTMLInputElement | null>(null)

const rootOptions = computed(() =>
  props.roots.map((root) => ({
    label: `${root.path}${root.write ? '' : '（只读）'}`,
    value: root.path,
  })),
)
const canGoUp = computed(() => !!props.currentDir && props.currentDir !== '/')

function onRoot(value: unknown) {
  if (typeof value === 'string' && value) emit('root', value)
}

function pick(event: Event) {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files ?? [])
  if (files.length) emit('upload', files)
  input.value = ''
}
</script>

<template>
  <div class="toolbar">
    <div class="row nav-row">
      <UiButton
        class="tree-toggle"
        size="small"
        :aria-expanded="treeOpen"
        @click="emit('toggle-tree')"
      >
        目录
      </UiButton>
      <UiButton size="small" :disabled="!canGoUp" @click="emit('up')">上一级</UiButton>
      <nav v-if="breadcrumbs.length > 1" class="crumbs" aria-label="当前路径">
        <template v-for="(crumb, index) in breadcrumbs" :key="crumb.path">
          <span v-if="index > 0" class="sep">/</span>
          <button type="button" class="crumb" @click="emit('crumb', crumb.path)">
            {{ crumb.name }}
          </button>
        </template>
      </nav>
      <details class="jump">
        <summary class="jump-trigger">跳转</summary>
        <div class="jump-pop">
          <div class="roots-wrap">
            <UiSelect
              :model-value="rootPath"
              :options="rootOptions"
              placeholder="允许访问的目录"
              @change="onRoot"
            />
          </div>
          <div class="jump-path">
            <UiInput
              v-model="path"
              class="path"
              allow-clear
              placeholder="输入绝对路径后回车跳转"
              autocomplete="off"
              @keyup.enter="emit('navigate')"
            />
            <UiButton size="small" type="primary" @click="emit('navigate')">跳转</UiButton>
          </div>
        </div>
      </details>
      <UiButton size="small" :loading="loading" @click="emit('refresh')">刷新</UiButton>
      <span class="spacer" />
      <div class="search-slot">
        <slot name="search" />
      </div>
    </div>

    <div class="row action-row">
      <UiButton type="primary" :disabled="!writable || busy" @click="fileInput?.click()">
        上传文件
      </UiButton>
      <UiButton :disabled="!writable || busy" @click="emit('mkdir')">新建文件夹</UiButton>
      <UiButton :disabled="!selectedCount || busy" @click="emit('compress')">
        压缩所选<span v-if="selectedCount">（{{ selectedCount }}）</span>
      </UiButton>
      <span v-if="selectedCount" class="hint">已选 {{ selectedCount }} 项</span>
      <span v-if="writable && uploadProgress < 0" class="hint">
        可拖拽文件到列表上传，写操作经审批并保留快照
      </span>
      <span v-if="uploadProgress >= 0" class="upload-state" role="status">
        <span>正在上传 {{ uploadIndex }}/{{ uploadCount }}</span>
        <span class="upload-name" :title="uploadName">{{ uploadName }}</span>
        <span>{{ uploadProgress }}%</span>
      </span>
      <span class="spacer" />
      <div class="view-toggle" role="group" aria-label="文件视图">
        <button
          type="button"
          :class="{ active: view === 'list' }"
          :aria-pressed="view === 'list'"
          @click="emit('view', 'list')"
        >
          列表
        </button>
        <button
          type="button"
          :class="{ active: view === 'grid' }"
          :aria-pressed="view === 'grid'"
          @click="emit('view', 'grid')"
        >
          卡片
        </button>
      </div>
      <UiButton size="small" @click="emit('trash')">回收站</UiButton>
      <input ref="fileInput" type="file" class="hidden-input" multiple @change="pick" />
    </div>
  </div>
</template>

<style scoped>
.toolbar {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.row {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.spacer {
  flex: 1 1 var(--sp-16);
}

.tree-toggle {
  display: none;
}

.crumbs {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.crumb {
  padding: 0;
  border: 0;
  background: none;
  color: rgb(var(--primary-6));
  cursor: pointer;
  font: inherit;
}

.crumb:hover {
  text-decoration: underline;
}

.sep {
  color: var(--color-text-4);
}

.jump {
  position: relative;
}

.jump-trigger {
  padding: 0 var(--sp-4);
  color: rgb(var(--primary-6));
  cursor: pointer;
  font-size: var(--fs-hint);
  list-style: none;
  white-space: nowrap;
}

.jump-trigger::-webkit-details-marker {
  display: none;
}

.jump-pop {
  position: absolute;
  top: calc(100% + var(--sp-8));
  left: 0;
  z-index: var(--z-popover);
  display: flex;
  width: min(var(--size-560), calc(100vw - var(--sp-32)));
  flex-direction: column;
  gap: var(--sp-8);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-popup);
  box-shadow: var(--shadow-menu);
}

.roots-wrap {
  width: var(--size-280);
  max-width: 100%;
}

.roots-wrap > * {
  width: 100%;
}

.jump-path {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: var(--sp-4);
}

.path {
  min-width: 0;
  flex: 1;
}

.search-slot {
  min-width: 0;
  flex: 1 1 var(--size-220);
  max-width: var(--size-420);
}

.view-toggle {
  display: inline-flex;
  overflow: hidden;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
}

.view-toggle button {
  min-height: var(--control-height-sm);
  padding: 0 var(--sp-8);
  border: 0;
  background: var(--color-bg-2);
  color: var(--color-text-2);
  cursor: pointer;
  font: inherit;
  font-size: var(--fs-hint);
}

.view-toggle button + button {
  border-left: 1px solid var(--color-border-2);
}

.view-toggle button.active {
  background: rgba(var(--primary-6), 0.1);
  color: rgb(var(--primary-6));
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.upload-state {
  display: inline-flex;
  min-width: 0;
  max-width: 100%;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.upload-name {
  flex: 0 1 var(--size-220);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.hidden-input {
  display: none;
}

@media (max-width: 900px) {
  .tree-toggle {
    display: inline-flex;
  }

  .spacer {
    display: none;
  }

  .search-slot {
    max-width: none;
    flex: 1 1 100%;
    order: 5;
  }

  .action-row {
    align-items: flex-start;
  }

  .jump-pop {
    left: auto;
    right: 0;
  }
}
</style>
