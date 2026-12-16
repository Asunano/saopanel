<script setup lang="ts">
// The UFW on/off gate. It wraps the shared typed-confirm dialog so the phrase
// is the server-published one, and it keeps the SSH guard warning in front of
// the input instead of behind a tooltip.
import { computed } from 'vue'
import { UiAlert, UiTypedConfirm } from '../../../components/ui'
import type { FirewallToggleState } from '../firewall-ops'

const props = defineProps<{
  visible: boolean
  state: FirewallToggleState
  busy: boolean
  error: string
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'confirm', typed: string): void
}>()

const open = computed({
  get: () => props.visible,
  set: (value: boolean) => emit('update:visible', value),
})
const enabling = computed(() => props.state.action !== 'disable')
const title = computed(() => (enabling.value ? '启用系统防火墙（UFW）' : '停用系统防火墙（UFW）'))
const description = computed(() =>
  enabling.value
    ? '启用会立即改变主机入站策略。服务端先读取 UFW 已配置规则做 SSH/面板 guard，再拍编号快照；guard 不通过时不会执行启用，启用后仍未 active 会尝试回滚。'
    : '停用会立即移除 UFW 的运行时防护。现有规则仍然保留，但不再生效；不会删除规则或修改默认策略。',
)
</script>

<template>
  <UiTypedConfirm
    v-model:visible="open"
    :title="title"
    :expected="state.expected"
    :description="description"
    :confirm-label="enabling ? '启用 UFW' : '停用 UFW'"
    danger
    :busy="busy"
    :error="error"
    @confirm="emit('confirm', $event)"
  >
    <UiAlert type="warning" title="SSH 与面板端口 guard">
      {{ state.guardWarning }}
    </UiAlert>
    <p class="hint">
      浏览器不发送 guard_ports；面板 BFF 会把 guard_ports=[面板端口, 22] 注入请求并计入审批 hash。
      快照只是证据，本版本不提供从文本快照整表恢复。
    </p>
  </UiTypedConfirm>
</template>

<style scoped>
.hint {
  margin: var(--sp-12) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
