<script setup lang="ts">
// One tool call, from "the model asked" to "here is what came back". The risk
// tag is the only colour signal a person needs before reading the arguments.

import { computed } from 'vue'
import { UiTag } from '../ui'

const props = defineProps<{
  name: string
  args: string
  risk: string
  status: 'proposed' | 'ok' | 'failed' | 'denied'
  result?: string
}>()

// read is neutral, write asks for attention, destructive is the one that can
// lose data. Colours are Arco's own tag palette, not a custom theme.
const colour = computed(() => {
  if (props.risk === 'destructive') return 'red'
  if (props.risk === 'write') return 'orange'
  return 'gray'
})

const statusText = computed(() => {
  switch (props.status) {
    case 'ok':
      return '已执行'
    case 'failed':
      return '被拒绝/失败'
    case 'denied':
      return '已拒绝'
    default:
      return '等待确认'
  }
})

const prettyArgs = computed(() => {
  try {
    return JSON.stringify(JSON.parse(props.args), null, 2)
  } catch {
    return props.args
  }
})
</script>

<template>
  <div class="tool">
    <div class="head">
      <code class="name">{{ name }}</code>
      <UiTag :color="colour" size="small">{{ risk }}</UiTag>
      <UiTag :color="status === 'ok' ? 'green' : 'gray'" size="small">{{ statusText }}</UiTag>
    </div>
    <pre class="args">{{ prettyArgs }}</pre>
    <p v-if="result" class="result">{{ result }}</p>
  </div>
</template>

<style scoped>
.tool {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  max-width: 72%;
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: 8px;
  background: var(--color-bg-2);
}

.head {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.name {
  font-size: var(--fs-body);
  color: var(--color-text-1);
}

.args {
  margin: 0;
  padding: var(--sp-8);
  border-radius: 4px;
  background: var(--color-fill-2);
  font-size: var(--fs-hint);
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-all;
}

.result {
  margin: 0;
  font-size: var(--fs-hint);
  color: var(--color-text-2);
}
</style>
