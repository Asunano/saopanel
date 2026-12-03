<script setup lang="ts">
import { computed, ref } from 'vue'
import type { FileRoot } from '../../../api/file'
import { UiButton, UiInput, UiSelect } from '../../../components/ui'
import FileMoreMenu from './FileMoreMenu.vue'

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
      <UiButton
        class="compress-btn"
        :disabled="!selectedCount || busy"
        @click="emit('compress')"
      >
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
      <FileMoreMenu
        :selected-count="selectedCount"
        :busy="busy"
        :view="view"
        @compress="emit('compress')"
        @trash="emit('trash')"
        @view="emit('view', $event)"
      />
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
      <UiButton class="trash-btn" size="small" @click="emit('trash')">回收站</UiButton>
      <input ref="fileInput" type="file" class="hidden-input" multiple @change="pick" />
    </div>
  </div>
</template>

<style scoped src="./FileToolbar.css"></style>
