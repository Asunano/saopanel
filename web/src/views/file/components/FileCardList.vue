<script setup lang="ts">
// Phone layout for the file listing. A desktop table needs 1000px of columns;
// on a phone that leaves only the name visible. These rows keep the identity,
// size/time and the primary action together, with the overflow sheet for the
// rest.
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
  <ul class="file-cards">
    <li v-for="entry in entries" :key="entry.path" class="file-card">
      <label class="card-check">
        <input
          type="checkbox"
          :checked="isSelected(entry)"
          :aria-label="`选择 ${entry.name}`"
          @change="toggle(entry, ($event.target as HTMLInputElement).checked)"
        />
      </label>
      <button type="button" class="card-name" :title="entry.path" @click="emit('open', entry)">
        <UiIcon :name="entry.dir ? 'folder' : 'file-text'" :size="16" />
        <span>{{ entry.name }}</span>
      </button>
      <div class="card-meta">
        <span>{{ formatSize(entry.size, entry.dir) }}</span>
        <span>{{ formatTime(entry.mod_time) }}</span>
        <code v-if="entry.mode ?? entry.perm">{{ entry.mode ?? entry.perm }}</code>
      </div>
      <div class="card-actions">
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
    </li>
  </ul>
</template>

<style scoped>
.file-cards {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin: 0;
  padding: 0;
  list-style: none;
}

.file-card {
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

.card-check {
  position: absolute;
  top: var(--sp-8);
  right: var(--sp-8);
}

.card-name {
  display: flex;
  min-width: 0;
  align-items: flex-start;
  gap: var(--sp-8);
  padding: 0;
  padding-right: var(--sp-24);
  border: 0;
  background: transparent;
  color: rgb(var(--primary-6));
  cursor: pointer;
  font: inherit;
  text-align: left;
}

.card-name span {
  overflow-wrap: anywhere;
  color: var(--color-text-1);
  font-weight: 500;
}

.card-meta {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4) var(--sp-8);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.card-meta code {
  font-family: var(--font-family-code);
}

.card-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}
</style>
