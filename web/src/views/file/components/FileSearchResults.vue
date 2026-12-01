<script setup lang="ts">
// Filename hits. A directory opens in the listing; a file opens in the
// preview. The hit count is capped by the tool (200) and the banner says so.
import type { FileEntry, FileSearch } from '../../../api/file'
import { EmptyState, UiButton, UiTag } from '../../../components/ui'
import { formatSize } from './format'

defineProps<{ result: FileSearch | null }>()
const emit = defineEmits<{
  (e: 'open', entry: FileEntry): void
  (e: 'clear'): void
}>()
</script>

<template>
  <div v-if="result" class="results">
    <div class="summary">
      <span class="hint">
        在 <code class="mono">{{ result.root }}</code> 下按文件名搜索，共 {{ result.hits.length }} 条
        <template v-if="result.truncated">（已达上限，请缩小范围）</template>
      </span>
    </div>
    <EmptyState
      v-if="!result.hits.length"
      kind="filtered"
      title="没有匹配的文件名"
      reason="当前搜索起始目录和关键词没有命中文件。"
      next="换一个关键词，或清除搜索后回到目录列表。"
      cta="清除搜索"
      @action="emit('clear')"
    />
    <ul v-else class="hits">
      <li v-for="hit in result.hits" :key="hit.path" class="hit">
        <UiTag size="small" :color="hit.dir ? 'arcoblue' : 'gray'">
          {{ hit.dir ? '目录' : '文件' }}
        </UiTag>
        <button type="button" class="path mono" :title="hit.path" @click="emit('open', hit)">
          {{ hit.path }}
        </button>
        <span class="hint">{{ formatSize(hit.size, hit.dir) }}</span>
        <UiButton size="small" @click="emit('open', hit)">{{ hit.dir ? '进入' : '预览' }}</UiButton>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.results {
  height: 100%;
  overflow: auto;
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.hits {
  margin: 0;
  padding: 0;
  list-style: none;
}

.hit {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-4) 0;
  border-bottom: 1px solid var(--color-border-1);
}

.path {
  flex: 1 1 240px;
  min-width: 0;
  padding: 0;
  border: 0;
  background: none;
  color: rgb(var(--primary-6));
  cursor: pointer;
  text-align: left;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.path:hover {
  text-decoration: underline;
}

.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: var(--fs-hint);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
