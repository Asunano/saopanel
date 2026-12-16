<script setup lang="ts">
// One delayed firewall change: countdown, agent-side apply status, guard
// results and undo. Polling only runs while the change is pending/applying.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  getFirewallChange,
  undoFirewallChange,
  type FirewallChange,
} from '../../../api/security'
import {
  UiAlert,
  UiButton,
  UiDescriptions,
  UiTag,
  reportError,
  statusColor,
  toast,
  type StatusTone,
} from '../../../components/ui'

const props = defineProps<{ change: FirewallChange }>()
const emit = defineEmits<{
  (e: 'changed', value: FirewallChange): void
  (e: 'reload'): void
}>()

const busy = ref(false)
const error = ref('')
const polling = ref(false)
const now = ref(Date.now())
let timer: number | undefined

const secondsLeft = computed(() => {
  if (props.change.status !== 'pending') return 0
  const deadline = Date.parse(props.change.effective_at)
  if (!Number.isFinite(deadline)) return 0
  return Math.max(0, Math.ceil((deadline - now.value) / 1000))
})
const failedCleanup = computed(
  () =>
    props.change.status === 'failed' &&
    (props.change.reason_code === 'firewall_rollback_failed' ||
      (props.change.warnings ?? []).some(
        (warning) =>
          warning.includes('自动回滚未完成') || warning.includes('清理未完成'),
      )),
)
const canUndo = computed(
  () =>
    (props.change.status === 'pending' ||
      props.change.status === 'applied' ||
      failedCleanup.value) &&
    !busy.value,
)
const undoLabel = computed(() => {
  if (props.change.status === 'pending') return '取消（不执行 ufw）'
  if (props.change.status === 'failed') return '清理残留受管规则'
  return '撤销已生效规则'
})
const rows = computed(() => [
  { label: '状态', value: statusText(props.change.status) },
  { label: '变更', value: props.change.change_id },
  { label: '生效', value: formatTime(props.change.effective_at) },
  { label: '自检端口', value: props.change.guard_ports.join(', ') || '—' },
])

function formatTime(value?: string) {
  if (!value) return '—'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString('zh-CN', { hour12: false })
}

function statusText(value: string) {
  const labels: Record<string, string> = {
    pending: '等待生效',
    applying: '正在写入',
    applied: '已生效',
    cancelled: '已取消',
    rolled_back: '自检失败，已回滚',
    failed: '失败',
    undone: '已撤销',
  }
  return labels[value] ?? value
}

function statusTone(value: string): StatusTone {
  if (value === 'applied') return 'success'
  if (value === 'rolled_back' || value === 'failed') return 'danger'
  if (value === 'pending' || value === 'applying') return 'warning'
  return 'neutral'
}

async function poll() {
  if (polling.value) return
  if (props.change.status !== 'pending' && props.change.status !== 'applying') return
  polling.value = true
  try {
    const res = await getFirewallChange(props.change.change_id)
    if (res.change) emit('changed', res.change)
    if (res.change && res.change.status !== 'pending' && res.change.status !== 'applying') {
      emit('reload')
      if (res.change.status === 'applied') toast.success('防火墙规则已生效且自检通过')
      if (res.change.status === 'rolled_back') toast.error('自检失败，规则已自动回滚')
    }
  } catch (e) {
    error.value = reportError(e, '读取防火墙变更状态失败')
  } finally {
    polling.value = false
  }
}

function tick() {
  now.value = Date.now()
  if (secondsLeft.value === 0 && !polling.value) void poll()
}

async function undo() {
  if (!canUndo.value) return
  const cleaning = props.change.status === 'failed'
  busy.value = true
  error.value = ''
  try {
    const res = await undoFirewallChange(props.change.change_id)
    if (res.change) emit('changed', res.change)
    toast.success(
      res.change?.status === 'cancelled'
        ? '已取消，本次未执行 ufw'
        : cleaning
          ? '已清理残留受管规则'
          : '规则已撤销',
    )
    emit('reload')
  } catch (e) {
    error.value = reportError(e, '撤销防火墙变更失败')
  } finally {
    busy.value = false
  }
}

onMounted(() => {
  timer = window.setInterval(tick, 1000)
})

onBeforeUnmount(() => {
  if (timer !== undefined) window.clearInterval(timer)
})
</script>

<template>
  <section class="change">
    <div class="change-head">
      <UiTag size="small" :color="statusColor(statusTone(change.status))">
        {{ statusText(change.status) }}
      </UiTag>
      <span v-if="change.status === 'pending'" class="countdown">
        {{ secondsLeft }} 秒内可撤销
      </span>
    </div>
    <UiDescriptions :data="rows" :column="{ xs: 1, sm: 2, md: 2, lg: 2, xl: 2, xxl: 2 }" />
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
    <UiAlert v-if="change.reason" :type="change.status === 'failed' ? 'error' : 'info'">
      {{ change.reason }}
    </UiAlert>
    <UiAlert
      v-for="check in (change.guard_results || []).filter((item) => !item.ok)"
      :key="`${check.port}-${check.address || ''}`"
      type="error"
    >
      自检失败：端口 {{ check.port }} · {{ check.error }}
    </UiAlert>
    <div v-if="canUndo" class="actions">
      <UiButton :loading="busy" status="danger" @click="undo">
        {{ undoLabel }}
      </UiButton>
    </div>
  </section>
</template>

<style scoped>
/* The delayed change is the one surface this page reveals on its own, so it
   fades in once: a light entry, skipped when the reader asked for less motion. */
.change {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
  padding-top: var(--sp-12);
  border-top: 1px solid var(--color-border-2);
  animation: change-in 0.18s ease both;
}

@keyframes change-in {
  from {
    opacity: 0;
    transform: translateY(var(--sp-4));
  }

  to {
    opacity: 1;
    transform: none;
  }
}

@media (prefers-reduced-motion: reduce) {
  .change {
    animation: none;
  }
}

.change-head,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
}

.countdown {
  color: rgb(var(--warning-6));
  font-weight: 600;
}
</style>
