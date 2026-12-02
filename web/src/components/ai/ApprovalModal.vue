<script setup lang="ts">
// UiModal's first call site: the human gate in front of every write the model
// proposes. It shows the tool, the arguments verbatim, the declared roots and
// the risk, because "批准" without scope is a reflex, not a decision.

import { computed, nextTick, ref, watch } from 'vue'
import { UiButton, UiModal, UiTag } from '../ui'

const props = defineProps<{
  visible: boolean
  tool: string
  args: string
  argsBytes?: number
  roots: string[]
  risk?: string
  node?: string
  busy?: boolean
}>()

const emit = defineEmits<{ (e: 'decide', decision: 'approve' | 'deny'): void }>()

const denyRef = ref<InstanceType<typeof UiButton> | null>(null)

// The safe answer gets the focus: Enter or a stray tap must not approve a
// write. Arco mounts the modal content inside a teleport, so wait a tick.
watch(
  () => props.visible,
  async (visible) => {
    if (!visible) return
    await nextTick()
    const el = (denyRef.value as unknown as { $el?: HTMLElement } | null)?.$el
    el?.focus()
  },
)

const colour = computed(() => {
  if (props.risk === 'destructive') return 'red'
  if (props.risk === 'write') return 'orange'
  return 'gray'
})

// The tag speaks Chinese like the cards do; the wire value stays in the props.
const riskLabel = computed(() => {
  switch (props.risk) {
    case 'destructive':
      return '破坏性'
    case 'write':
      return '写'
    default:
      return '读'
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
  <UiModal
    :visible="visible"
    title="AI 请求写操作"
    :mask-closable="false"
    :closable="false"
  >
    <div class="body">
      <div class="row">
        <span class="label">工具</span>
        <code>{{ tool }}</code>
        <UiTag :color="colour" size="small">{{ riskLabel }}</UiTag>
      </div>
      <div v-if="node" class="row">
        <span class="label">执行节点</span>
        <code>{{ node }}</code>
      </div>
      <div class="row">
        <span class="label">参数</span>
        <pre class="args">{{ prettyArgs }}</pre>
      </div>
      <p v-if="argsBytes" class="hint">参数共 {{ argsBytes }} 字节，以上为完整内容；超限的调用不会进入审批。</p>
      <div class="row">
        <span class="label">影响范围</span>
        <ul v-if="roots.length" class="roots">
          <li v-for="root in roots" :key="root">{{ root }}</li>
        </ul>
        <span v-else class="muted">该模块未声明 roots，调用会被拒绝</span>
      </div>
      <p class="hint">批准后立即执行；拒绝会把结果告诉模型，文件不会被修改。</p>
    </div>
    <template #footer>
      <div class="actions">
        <UiButton ref="denyRef" :disabled="busy" @click="emit('decide', 'deny')">拒绝</UiButton>
        <UiButton type="primary" :loading="busy" :disabled="busy" @click="emit('decide', 'approve')">批准</UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.body {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.row {
  display: flex;
  align-items: flex-start;
  gap: var(--sp-8);
}

.row code {
  min-width: 0;
  overflow-wrap: anywhere;
}

.label {
  min-width: 60px;
  font-size: var(--fs-hint);
  color: var(--color-text-3);
}

.args {
  margin: 0;
  padding: var(--sp-8);
  max-height: 40vh;
  overflow: auto;
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-2);
  font-size: var(--fs-hint);
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-all;
}

.roots {
  margin: 0;
  padding-left: var(--sp-16);
  font-size: var(--fs-hint);
  color: var(--color-text-2);
}

.muted {
  font-size: var(--fs-hint);
  color: var(--color-text-3);
}

.hint {
  margin: 0;
  font-size: var(--fs-hint);
  color: var(--color-text-3);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--sp-8);
}
</style>
