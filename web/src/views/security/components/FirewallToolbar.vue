<script setup lang="ts">
// The P13-2..P13-4 tool row. A button is disabled only with a visible reason:
// a missing endpoint or capability never turns into a fake success or a hidden
// feature.
import { UiButton } from '../../../components/ui'

defineProps<{
  canAddRule: boolean
  addReason: string
  exportReason: string
  importReason: string
  scanReason: string
  syncReason: string
}>()
const emit = defineEmits<{
  (e: 'add'): void
  (e: 'import'): void
  (e: 'export'): void
  (e: 'scan'): void
  (e: 'sync'): void
}>()
</script>

<template>
  <div class="toolbar" role="toolbar" aria-label="防火墙工具条">
    <UiButton
      type="primary"
      size="small"
      :disabled="!canAddRule"
      :title="canAddRule ? '' : addReason"
      @click="emit('add')"
    >
      添加端口规则
    </UiButton>
    <span v-if="!canAddRule && addReason" class="hint" role="status">{{ addReason }}</span>
    <UiButton
      size="small"
      :disabled="!!importReason"
      :title="importReason"
      @click="emit('import')"
    >
      导入
    </UiButton>
    <span v-if="importReason" class="hint" role="status">{{ importReason }}</span>
    <UiButton
      size="small"
      :disabled="!!exportReason"
      :title="exportReason"
      @click="emit('export')"
    >
      导出
    </UiButton>
    <span v-if="exportReason" class="hint" role="status">{{ exportReason }}</span>
    <UiButton
      size="small"
      :disabled="!!scanReason"
      :title="scanReason"
      @click="emit('scan')"
    >
      端口扫描
    </UiButton>
    <span v-if="scanReason" class="hint" role="status">{{ scanReason }}</span>
    <UiButton
      size="small"
      :disabled="!!syncReason"
      :title="syncReason"
      @click="emit('sync')"
    >
      同步规则
    </UiButton>
    <span v-if="syncReason" class="hint" role="status">{{ syncReason }}</span>
    <span class="hint">地区规则 0 / 未启用（需要 GeoIP，本阶段不做）</span>
  </div>
</template>

<style scoped>
.toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
