<script setup lang="ts">
// UiModal's first call site: the human gate in front of every write the model
// proposes. It shows the tool, the arguments verbatim, the declared roots and
// the risk, because "批准" without scope is a reflex, not a decision.
//
// With a plan (`plan` on the approval frame) the gate widens to one turn: the
// operator sees the mode, the namespaces that would run unattended, the call
// budget and the validity window, and can still answer for this one call only.

import { computed, nextTick, ref, watch } from 'vue'
import { UiButton, UiModal, UiTag } from '../ui'
import { accessModeLabel } from '../../composables/aiModes'
import {
  approvalActions,
  isApprovalExpired,
  type ApprovalPlan,
  type ApprovalScope,
} from '../../types/ai'

const props = defineProps<{
  visible: boolean
  tool: string
  args: string
  argsBytes?: number
  roots: string[]
  risk?: string
  node?: string
  busy?: boolean
  /** Absent on older servers and for a single-call approval. */
  plan?: ApprovalPlan | null
  /** The mode the composer shows, used only when the plan does not name one. */
  mode?: string
}>()

const emit = defineEmits<{
  (e: 'decide', decision: 'approve' | 'deny', scope: ApprovalScope): void
}>()

const denyRef = ref<InstanceType<typeof UiButton> | null>(null)
// Which footer button is in flight, so only one of three shows a spinner.
const chosen = ref<ApprovalScope | ''>('')

function answer(decision: 'approve' | 'deny', scope: ApprovalScope) {
  if (props.busy) return
  chosen.value = scope
  emit('decide', decision, scope)
}

// The safe answer gets the focus: Enter or a stray tap must not approve a
// write. Arco mounts the modal content inside a teleport, so wait a tick.
watch(
  () => props.visible,
  async (visible) => {
    if (!visible) {
      chosen.value = ''
      return
    }
    await nextTick()
    const el = (denyRef.value as unknown as { $el?: HTMLElement } | null)?.$el
    el?.focus()
  },
)

// The footer is the protocol: without a plan there is one approval, with a turn
// plan there are three answers. Same source the offline check asserts.
const actions = computed(() => approvalActions(props.plan))
const approveActions = computed(() => actions.value.filter((item) => item.decision === 'approve'))
const denyLabel = computed(() => actions.value[0]?.label ?? '拒绝')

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

// A turn-wide plan is the default; `scope: "call"` means the server only wants
// a one-call answer and the wide button must not appear.
const turnPlan = computed(() => !!props.plan && props.plan.scope !== 'call')
const planMode = computed(() => {
  // The server's word first; the composer's own pick is the honest fallback
  // when an older backend sends a plan without `mode`.
  const mode = props.plan?.mode ?? ''
  return accessModeLabel(mode) || mode || accessModeLabel(props.mode ?? '') || '当前模式'
})
const planRemaining = computed(() => {
  const remaining = props.plan?.remaining ?? 0
  return remaining > 0 ? `本轮最多自动放行 ${remaining} 次` : '本轮内自动放行（受服务端上限约束）'
})
const planExpiry = computed(() => {
  const plan = props.plan
  if (!plan) return ''
  if (isApprovalExpired(plan.expiresAt)) return '已过期，请拒绝后重新发起'
  if (plan.expiresAt) {
    const at = new Date(plan.expiresAt)
    const hh = String(at.getHours()).padStart(2, '0')
    const mm = String(at.getMinutes()).padStart(2, '0')
    return `本轮有效，至 ${hh}:${mm}`
  }
  return '本轮有效，最长 15 分钟'
})
</script>

<template>
  <UiModal
    :visible="visible"
    :title="plan ? 'AI 请求本轮计划授权' : 'AI 请求写操作'"
    :mask-closable="false"
    :closable="true"
    @cancel="answer('deny', 'call')"
  >
    <div class="body">
      <section v-if="plan" class="plan">
        <div class="row">
          <span class="label">权限模式</span>
          <span>{{ planMode }}</span>
        </div>
        <div class="row">
          <span class="label">调用上限</span>
          <span>{{ planRemaining }}</span>
        </div>
        <div class="row">
          <span class="label">有效期</span>
          <span>{{ planExpiry }}</span>
        </div>
        <div class="row">
          <span class="label">本轮工具</span>
          <ul v-if="plan.tools.length" class="tools">
            <li v-for="name in plan.tools" :key="name"><code>{{ name }}</code></li>
          </ul>
          <span v-else class="muted">本轮按当前模式允许的写工具，不再逐次询问</span>
        </div>
        <p v-if="turnPlan" class="hint">
          允许本轮后，上面这些写工具在本轮内不再逐次弹窗；服务端仍会为每次调用单独记录审批与审计。
          破坏性操作（删除、重置、清空等）不进入计划，仍会逐次确认。
        </p>
      </section>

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
      <p v-if="!plan" class="hint">批准后立即执行；拒绝会把结果告诉模型，文件不会被修改。右上角关闭等同拒绝。</p>
    </div>
    <template #footer>
      <div class="actions">
        <UiButton ref="denyRef" :disabled="busy" @click="answer('deny', 'call')">{{ denyLabel }}</UiButton>
        <UiButton
          v-for="action in approveActions"
          :key="action.scope"
          :type="action.primary ? 'primary' : 'secondary'"
          :disabled="busy"
          :loading="busy && chosen === action.scope"
          @click="answer('approve', action.scope)"
        >
          {{ action.label }}
        </UiButton>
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

.plan {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  padding-bottom: var(--sp-12);
  border-bottom: 1px solid var(--color-border-2);
}

.tools {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
  margin: 0;
  padding: 0;
  list-style: none;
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
