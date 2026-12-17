<script setup lang="ts">
// The page's operating strip: what the host reports, the one UFW switch, the
// ping sysctl switch and the management-backend entry. All three controls carry
// their disabled reason in the title instead of silently disappearing.
import { UiButton, UiSwitch, UiTag, statusColor, type StatusTone } from '../../../components/ui'
import {
  managementModeLabel,
  type FirewallPingView,
  type FirewallToggleState,
} from '../firewall-ops'

defineProps<{
  selectedText: string
  configuredMode: string
  header: { tone: StatusTone; text: string }
  mode: { tone: StatusTone; text: string }
  writeStatus: { tone: StatusTone; text: string }
  refreshedAt: string
  loading: boolean
  toggle: FirewallToggleState
  ping: FirewallPingView
  pingBusy: boolean
  canSwitch: boolean
  switchReason: string
  stats: Array<{ key: string; label: string; value: number }>
}>()
const emit = defineEmits<{
  (e: 'refresh'): void
  (e: 'toggle'): void
  (e: 'ping', enabled: boolean): void
  (e: 'switch'): void
}>()

function onPing(value: string | number | boolean): void {
  if (typeof value === 'boolean') emit('ping', value)
}
</script>

<template>
  <div class="status-bar">
    <div class="tags">
      <UiTag size="small" :color="statusColor(header.tone)">{{ header.text }}</UiTag>
      <UiTag size="small" :color="statusColor(mode.tone)">{{ mode.text }}</UiTag>
      <UiTag size="small" :color="statusColor(writeStatus.tone)">{{ writeStatus.text }}</UiTag>
    </div>
    <span class="hint">
      当前生效后端 <strong>{{ selectedText }}</strong>
      · 管理选择 <strong>{{ managementModeLabel(configuredMode) }}</strong>
    </span>
    <span v-if="refreshedAt" class="hint">刷新 {{ refreshedAt }}</span>
    <UiButton size="small" :loading="loading" @click="emit('refresh')">刷新清单</UiButton>
  </div>

  <div class="switches">
    <div class="switch">
      <UiButton
        :status="toggle.action === 'disable' ? 'danger' : 'normal'"
        type="primary"
        size="small"
        :disabled="!toggle.action"
        :title="toggle.action ? toggle.guardWarning : toggle.reason"
        @click="emit('toggle')"
      >
        {{ toggle.action === 'disable' ? '停用防火墙' : '启用防火墙' }}
      </UiButton>
      <span class="hint">
        {{ toggle.action ? '需要输入确认短语' : toggle.reason }}
      </span>
    </div>

    <div class="switch">
      <UiSwitch
        :model-value="ping.allowed === true"
        :disabled="!ping.canToggle"
        :loading="pingBusy"
        :title="ping.canToggle ? '' : ping.reason"
        aria-label="允许 ping"
        @change="onPing"
      />
      <span class="label">{{ ping.label }}</span>
      <span class="hint">{{ ping.canToggle ? ping.detail : ping.reason }}</span>
    </div>

    <div class="switch">
      <UiButton
        size="small"
        :disabled="!canSwitch"
        :title="canSwitch ? '' : switchReason"
        @click="emit('switch')"
      >
        切换管理后端
      </UiButton>
      <span class="hint">管理后端只改面板写目标；系统接管在弹窗另一页签</span>
      <span v-if="!canSwitch && switchReason" class="hint" role="status">{{ switchReason }}</span>
    </div>
  </div>

  <div class="stats">
    <div v-for="item in stats" :key="item.key" class="stat">
      <strong>{{ item.value }}</strong>
      <span class="hint">{{ item.label }}</span>
    </div>
  </div>
</template>

<style scoped>
.status-bar,
.switches,
.tags,
.switch {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.switches {
  gap: var(--sp-8) var(--sp-24);
}

.tags {
  gap: var(--sp-4);
}

.selected strong,
.label {
  color: var(--color-text-1);
  font-weight: 600;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.stats {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: var(--sp-8);
}

.stat {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.stat strong {
  font-size: var(--fs-hero);
  font-variant-numeric: tabular-nums;
  line-height: 1.1;
}

@media (max-width: 720px) {
  .stats {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
