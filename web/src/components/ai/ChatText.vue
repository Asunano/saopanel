<script setup lang="ts">
// Renders the blocks format.ts produces. No v-html anywhere: every text run is
// a text node, so a model that writes HTML gets it shown, not executed.

import { computed, ref } from 'vue'
import { UiButton } from '../ui'
import { copyText } from './copy'
import { parseMarkdown } from './format'

const props = defineProps<{ text: string }>()

const blocks = computed(() => parseMarkdown(props.text))
const copied = ref('')
const failed = ref(false)

async function copy(code: string) {
  const ok = await copyText(code)
  failed.value = !ok
  copied.value = ok ? code : ''
  setTimeout(() => {
    if (copied.value === code) copied.value = ''
    failed.value = false
  }, 1500)
}
</script>

<template>
  <div class="chat-text">
    <template v-for="(block, index) in blocks" :key="index">
      <div v-if="block.kind === 'code'" class="code">
        <div class="code-head">
          <span class="lang">{{ block.lang || 'text' }}</span>
          <UiButton type="text" size="mini" @click="copy(block.text)">
            {{ failed ? '复制失败' : copied === block.text ? '已复制' : '复制' }}
          </UiButton>
        </div>
        <pre class="code-body"><code>{{ block.text }}</code></pre>
      </div>

      <template v-else-if="block.kind === 'heading'">
        <p class="heading" :class="`h${block.level}`">
          <template v-for="(run, runIndex) in block.inlines" :key="runIndex">
            <code v-if="run.kind === 'code'">{{ run.text }}</code>
            <strong v-else-if="run.kind === 'strong'">{{ run.text }}</strong>
            <span v-else>{{ run.text }}</span>
          </template>
        </p>
      </template>

      <template v-else-if="block.kind === 'list'">
        <ol v-if="block.ordered" class="list">
          <li v-for="(item, itemIndex) in block.items" :key="itemIndex">
            <template v-for="(run, runIndex) in item" :key="runIndex">
              <code v-if="run.kind === 'code'">{{ run.text }}</code>
              <strong v-else-if="run.kind === 'strong'">{{ run.text }}</strong>
              <span v-else>{{ run.text }}</span>
            </template>
          </li>
        </ol>
        <ul v-else class="list">
          <li v-for="(item, itemIndex) in block.items" :key="itemIndex">
            <template v-for="(run, runIndex) in item" :key="runIndex">
              <code v-if="run.kind === 'code'">{{ run.text }}</code>
              <strong v-else-if="run.kind === 'strong'">{{ run.text }}</strong>
              <span v-else>{{ run.text }}</span>
            </template>
          </li>
        </ul>
      </template>

      <template v-else-if="block.kind === 'table'">
        <div class="table-wrap">
          <table class="table">
            <thead>
              <tr>
                <th v-for="(cell, cellIndex) in block.header" :key="cellIndex">
                  <template v-for="(run, runIndex) in cell" :key="runIndex">
                    <code v-if="run.kind === 'code'">{{ run.text }}</code>
                    <strong v-else-if="run.kind === 'strong'">{{ run.text }}</strong>
                    <span v-else>{{ run.text }}</span>
                  </template>
                </th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(row, rowIndex) in block.rows" :key="rowIndex">
                <td v-for="(cell, cellIndex) in row" :key="cellIndex">
                  <template v-for="(run, runIndex) in cell" :key="runIndex">
                    <code v-if="run.kind === 'code'">{{ run.text }}</code>
                    <strong v-else-if="run.kind === 'strong'">{{ run.text }}</strong>
                    <span v-else>{{ run.text }}</span>
                  </template>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>

      <p v-else class="paragraph">
        <template v-for="(run, runIndex) in block.inlines" :key="runIndex">
          <code v-if="run.kind === 'code'">{{ run.text }}</code>
          <strong v-else-if="run.kind === 'strong'">{{ run.text }}</strong>
          <span v-else>{{ run.text }}</span>
        </template>
      </p>
    </template>
  </div>
</template>

<style scoped>
.chat-text {
  display: flex;
  flex-direction: column;
  min-width: 0;
  gap: var(--sp-8);
}

.paragraph,
.heading,
.list {
  margin: 0;
  white-space: pre-wrap;
  word-break: break-word;
  line-height: 1.6;
}

.heading {
  font-weight: 600;
}

.h1 {
  font-size: var(--fs-section);
}

.h2,
.h3 {
  font-size: var(--fs-body);
}

.list {
  padding-left: var(--sp-24);
}

.table-wrap {
  width: 100%;
  max-width: 100%;
  min-width: 0;
  overflow-x: auto;
  border: 1px solid var(--color-border-2);
  border-radius: 4px;
}

.table {
  width: 100%;
  min-width: 100%;
  border-collapse: collapse;
  table-layout: auto;
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.table th,
.table td {
  padding: var(--sp-4) var(--sp-8);
  border-bottom: 1px solid var(--color-border-2);
  text-align: left;
  vertical-align: top;
  word-break: break-word;
  white-space: normal;
}

.table th {
  background: var(--color-fill-2);
  font-weight: 600;
}

.table tbody tr:last-child td {
  border-bottom: 0;
}

.code {
  border: 1px solid var(--color-border-2);
  border-radius: 4px;
  overflow: hidden;
}

.code-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
  padding: 0 var(--sp-8) 0 var(--sp-12);
  background: var(--color-fill-2);
}

.lang {
  font-size: var(--fs-hint);
  color: var(--color-text-3);
}

.code-body {
  margin: 0;
  padding: var(--sp-12);
  overflow-x: auto;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: var(--fs-hint);
  line-height: 1.5;
}

code {
  padding: 0 var(--sp-4);
  border-radius: 4px;
  background: var(--color-fill-2);
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: var(--fs-hint);
}

.code-body code {
  padding: 0;
  background: none;
}
</style>
