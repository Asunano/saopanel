<script setup lang="ts">
// Management-backend selection. This is deliberately not a system takeover:
// the backend only persists which firewall the panel writes to, answers
// host_changed=false, and never disables another firewall or migrates rules.
// The takeover lives in its own tab (FirewallTakeoverPanel) so the two
// operations cannot be confused.
import { computed, ref, watch } from 'vue'
import {
  switchFirewallBackend,
  type FirewallBackendSwitchResult,
} from '../../../api/security'
import { UiAlert, UiButton, UiSelect } from '../../../components/ui'
import { describeApiError } from '../../../errors'
import {
  managementModeLabel,
  managementModeNote,
  type FirewallSwitchView,
} from '../firewall-ops'

const props = defineProps<{
  view: FirewallSwitchView
  active: boolean
}>()
const emit = defineEmits<{
  (e: 'switched', result: FirewallBackendSwitchResult): void
  (e: 'busy', value: boolean): void
}>()

const mode = ref('')
const busy = ref(false)
const error = ref('')

const options = computed(() =>
  props.view.modes.map((value) => ({ value, label: managementModeLabel(value) })),
)
const changed = computed(() => mode.value !== '' && mode.value !== props.view.configured)
const modeNote = computed(() => managementModeNote(mode.value))

watch(
  () => props.active,
  (active) => {
    if (!active) return
    mode.value = props.view.modes.includes(props.view.configured)
      ? props.view.configured
      : props.view.modes[0] ?? ''
    error.value = ''
  },
  { immediate: true },
)

async function submit() {
  if (!changed.value || busy.value || !props.view.canSwitch) return
  busy.value = true
  emit('busy', true)
  error.value = ''
  try {
    const result = await switchFirewallBackend(mode.value)
    emit('switched', result)
  } catch (e) {
    error.value = describeApiError(e, '切换管理后端失败')
  } finally {
    busy.value = false
    emit('busy', false)
  }
}
</script>

<template>
  <div class="stack">
    <UiAlert type="info" title="仅切换管理目标；不接管系统防火墙">
      {{ view.note }}
    </UiAlert>
    <UiAlert v-if="view.reason" type="warning" title="切换不可用">{{ view.reason }}</UiAlert>
    <UiAlert v-if="error" type="error" title="切换失败">{{ error }}</UiAlert>

    <label class="field">
      <span>管理后端</span>
      <UiSelect v-model="mode" :options="options" :disabled="busy" placeholder="选择管理后端" aria-label="管理后端" />
      <small class="hint">
        当前选择：{{ managementModeLabel(view.configured) }}。auto 只使用检测建议；冲突时不会自动选择。
      </small>
    </label>

    <UiAlert v-if="modeNote" type="warning" :title="`${managementModeLabel(mode)} 模式限制`">
      {{ modeNote }}
    </UiAlert>

    <UiAlert type="warning" title="不会发生的事">
      不会执行任何启用/停用、flush、默认策略修改或规则迁移；其他防火墙的现有规则保持原样。
      主机防火墙接管与全量迁移在“系统接管”页签，需要显式目标与确认短语；页面不会把它说成已接管。
    </UiAlert>

    <p class="hint">
      提交只写 Agent state 的 <code>mode</code>；响应 <code>host_changed=false</code> 是本阶段的唯一预期。
    </p>

    <div class="actions">
      <UiButton
        type="primary"
        :loading="busy"
        :disabled="!changed || !view.canSwitch"
        :title="view.canSwitch ? '' : view.reason"
        @click="submit"
      >
        保存管理选择
      </UiButton>
      <span v-if="!view.canSwitch && view.reason" class="hint" role="status">{{ view.reason }}</span>
      <span v-else-if="!changed" class="hint">选择与管理选择不同的后端后可保存。</span>
    </div>
  </div>
</template>

<style scoped>
.stack {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.field {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.field > span {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

code {
  font-family: var(--font-mono);
}
</style>
