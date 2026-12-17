<script setup lang="ts">
// The firewall backend dialog is two separate operations behind one entry:
// "管理后端切换" only persists which firewall the panel writes to
// (host_changed=false), while "系统接管" changes the host and needs an explicit
// target plus a typed phrase. They share a dialog because an operator picks a
// backend in both, but they never share a button or a result message.
import { computed, ref, watch } from 'vue'
import type {
  FirewallBackendSwitchResult,
  FirewallCapabilities,
  FirewallTakeoverResult,
} from '../../../api/security'
import { UiModal, UiPageTabs, type PageTab } from '../../../components/ui'
import type { FirewallSwitchView } from '../firewall-ops'
import FirewallBackendSwitchTab from './FirewallBackendSwitchTab.vue'
import FirewallTakeoverPanel from './FirewallTakeoverPanel.vue'

const props = defineProps<{
  visible: boolean
  view: FirewallSwitchView
  capabilities: FirewallCapabilities | null
  capError: string
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'switched', result: FirewallBackendSwitchResult): void
  (e: 'applied', result: FirewallTakeoverResult): void
}>()

const tab = ref('switch')
const switchBusy = ref(false)
const takeoverBusy = ref(false)
const busy = computed(() => switchBusy.value || takeoverBusy.value)
const tabs = computed<PageTab[]>(() => [
  { key: 'switch', title: '管理后端切换', hint: '只改面板写目标，host_changed=false' },
  { key: 'takeover', title: '系统接管', hint: '写入主机防火墙；需要目标与确认短语' },
])

watch(
  () => props.visible,
  (visible) => {
    if (visible) {
      tab.value = 'switch'
      switchBusy.value = false
      takeoverBusy.value = false
    }
  },
)

function close() {
  if (!busy.value) emit('update:visible', false)
}

function switched(result: FirewallBackendSwitchResult) {
  emit('switched', result)
}

function applied(result: FirewallTakeoverResult) {
  emit('applied', result)
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="防火墙后端"
    :width="880"
    :footer="false"
    :busy="busy"
    @cancel="close"
  >
    <div v-if="visible" class="body">
      <UiPageTabs v-model:active-key="tab" :items="tabs" aria-label="防火墙后端操作">
        <template #tab-switch>
          <FirewallBackendSwitchTab
            :view="view"
            :active="tab === 'switch'"
            @switched="switched"
            @busy="switchBusy = $event"
          />
        </template>
        <template #tab-takeover>
          <FirewallTakeoverPanel
            :capabilities="capabilities"
            :cap-error="capError"
            @applied="applied"
            @busy="takeoverBusy = $event"
          />
        </template>
      </UiPageTabs>
    </div>
  </UiModal>
</template>

<style scoped>
.body {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-12);
}
</style>
