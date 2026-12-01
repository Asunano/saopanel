<script setup lang="ts">
import { downloadUrl, type FileEntry } from '../../../api/file'
import { UiButton, UiIcon } from '../../../components/ui'
import { formatSize, formatTime } from './format'

const props = defineProps<{
  entries: FileEntry[]
  selected: (string | number)[]
  writable: boolean
  busy: boolean
}>()
const emit = defineEmits<{
  (e: 'open', entry: FileEntry): void
  (e: 'more', entry: FileEntry): void
  (e: 'update:selected', keys: (string | number)[]): void
}>()

function isSelected(entry: FileEntry): boolean {
  return props.selected.includes(entry.path)
}

function toggle(entry: FileEntry, checked: boolean) {
  const next = new Set(props.selected)
  if (checked) next.add(entry.path)
  else next.delete(entry.path)
  emit('update:selected', [...next])
}
</script>

<template>
  <div class="file-grid">
    <article v-for="entry in entries" :key="entry.path" class="file-tile">
      <label class="check">
        <input
          type="checkbox"
          :checked="isSelected(entry)"
          :aria-label="`选择 ${entry.name}`"
          @change="toggle(entry, ($event.target as HTMLInputElement).checked)"
        />
      </label>
      <button type="button" class="identity" :title="entry.path" @click="emit('open', entry)">
        <UiIcon :name="entry.dir ? 'folder' : 'file-text'" :size="20" />
        <span class="name">{{ entry.name }}</span>
      </button>
      <dl class="meta">
        <div>
          <dt>大小</dt>
          <dd>{{ formatSize(entry.size, entry.dir) }}</dd>
        </div>
        <div>
          <dt>修改时间</dt>
          <dd>{{ formatTime(entry.mod_time) }}</dd>
        </div>
        <div>
          <dt>权限</dt>
          <dd class="mono">{{ entry.mode ?? entry.perm ?? '—' }}</dd>
        </div>
      </dl>
      <div class="actions">
        <UiButton v-if="entry.dir" size="small" type="primary" @click="emit('open', entry)">
          进入
        </UiButton>
        <UiButton v-else size="small" type="primary" :href="downloadUrl(entry.path)">
          下载
        </UiButton>
        <UiButton v-if="writable" size="small" :disabled="busy" @click="emit('more', entry)">
          更多
        </UiButton>
      </div>
    </article>
  </div>
</template>

<style scoped>
.file-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
  gap: var(--sp-12);
}

.file-tile {
  position: relative;
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-2);
}

.check {
  position: absolute;
  top: var(--sp-8);
  right: var(--sp-8);
}

.identity {
  display: flex;
  min-width: 0;
  align-items: flex-start;
  gap: var(--sp-8);
  padding: 0;
  border: 0;
  background: transparent;
  color: rgb(var(--primary-6));
  cursor: pointer;
  font: inherit;
  text-align: left;
}

.name {
  min-width: 0;
  overflow-wrap: anywhere;
  color: var(--color-text-1);
  font-size: var(--fs-body);
  font-weight: 500;
}

.meta {
  display: grid;
  gap: var(--sp-4);
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.meta div {
  display: flex;
  min-width: 0;
  justify-content: space-between;
  gap: var(--sp-8);
}

.meta dt {
  flex: 0 0 auto;
}

.meta dd {
  min-width: 0;
  margin: 0;
  overflow: hidden;
  text-align: right;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.mono {
  font-family: var(--font-family-code);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
  margin-top: auto;
}

@media (max-width: 480px) {
  .file-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
