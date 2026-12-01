<script setup lang="ts">
// Path bar, root picker and the write actions. Every action is emitted; the
// page decides what each one does, so the toolbar holds no file logic.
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
  // Reset so picking the same file twice still fires change.
  input.value = ''
}
</script>

<template>
  <div class="toolbar">
    <div class="row">
      <div class="roots-wrap">
        <UiSelect
          class="roots"
          :model-value="rootPath"
          :options="rootOptions"
          placeholder="允许访问的目录"
          @change="onRoot"
        />
      </div>
      <nav v-if="breadcrumbs.length > 1" class="crumbs" aria-label="当前路径">
        <template v-for="(crumb, index) in breadcrumbs" :key="crumb.path">
          <span v-if="index > 0" class="sep">/</span>
          <button type="button" class="crumb" @click="emit('crumb', crumb.path)">
            {{ crumb.name }}
          </button>
        </template>
      </nav>
    </div>
    <div class="row">
      <UiInput
        v-model="path"
        class="path"
        allow-clear
        placeholder="输入绝对路径后回车跳转"
        autocomplete="off"
        @keyup.enter="emit('navigate')"
      />
      <UiButton type="primary" @click="emit('navigate')">跳转</UiButton>
      <UiButton :disabled="!canGoUp" @click="emit('up')">上一级</UiButton>
      <UiButton :loading="loading" @click="emit('refresh')">刷新</UiButton>
      <UiButton :disabled="!writable || busy" @click="emit('mkdir')">新建文件夹</UiButton>
      <UiButton :disabled="!writable || busy" @click="fileInput?.click()">上传文件</UiButton>
      <UiButton :disabled="!selectedCount || busy" @click="emit('compress')">
        压缩所选<span v-if="selectedCount">（{{ selectedCount }}）</span>
      </UiButton>
      <UiButton @click="emit('trash')">回收站</UiButton>
      <span v-if="writable && uploadProgress < 0" class="hint">可拖拽文件到下方列表上传</span>
      <span v-if="uploadProgress >= 0" class="upload-state" role="status">
        <span>正在上传 {{ uploadIndex }}/{{ uploadCount }}</span>
        <span class="upload-name" :title="uploadName">{{ uploadName }}</span>
        <span>{{ uploadProgress }}%</span>
      </span>
      <input ref="fileInput" type="file" class="hidden-input" multiple @change="pick" />
    </div>
  </div>
</template>

<style scoped>
.toolbar {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  min-width: 0;
}

.roots-wrap {
  width: 280px;
  max-width: 100%;
}

.roots {
  width: 100%;
}

.path {
  flex: 1 1 320px;
  min-width: 0;
}

.crumbs {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4);
  min-width: 0;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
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

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  white-space: nowrap;
}

.upload-state {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  min-width: 0;
  max-width: 100%;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.upload-name {
  flex: 0 1 240px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.hidden-input {
  display: none;
}
</style>
