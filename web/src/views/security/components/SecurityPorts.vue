<script setup lang="ts">
import { computed } from 'vue'
import type { PortListener, PortsResult } from '../../../api/security'
import { UiAlert, UiCard, UiEmpty, UiTable, UiTag } from '../../../components/ui'
import { useNarrow } from '../../../composables/useNarrow'

const props = defineProps<{ ports: PortsResult }>()

const desktopColumns = [
  { title: '绑定', slotName: 'bind', width: '32%' },
  { title: '协议', slotName: 'protocol', width: '16%' },
  { title: '状态', slotName: 'state', width: '12%' },
  { title: '进程', slotName: 'process', width: '40%' },
]
const narrow = useNarrow()
// A phone keeps the two answers that matter (which address, which process);
// protocol and state are almost always TCP/LISTEN and stay on desktop.
const mobileColumns = [
  { title: '绑定', slotName: 'bind', width: '56%' },
  { title: '进程', slotName: 'process', width: '44%' },
]
const columns = computed(() => (narrow.value ? mobileColumns : desktopColumns))
const scroll = computed(() => ({ x: '100%', minWidth: narrow.value ? 0 : 720 }))

const rows = computed(() =>
  props.ports.listeners.map((listener) => ({
    ...listener,
    key: `${listener.protocol}-${listener.family}-${listener.address}-${listener.port}-${listener.inode ?? 0}`,
  })),
)

function bind(listener: Pick<PortListener, 'address' | 'port'>): string {
  if (listener.address.includes(':')) return `[${listener.address}]:${listener.port}`
  return `${listener.address}:${listener.port}`
}

function stateText(state: string): string {
  if (state === 'LISTEN' || state === 'listen') return '监听'
  if (state === 'UNCONN') return '无连接'
  return state
}
</script>

<template>
  <UiCard title="本地监听端口">
    <UiAlert v-if="!ports.available" type="warning" title="端口读取不可用">
      {{ ports.reason }}
    </UiAlert>
    <UiEmpty v-else-if="ports.listeners.length === 0" description="没有读到监听端口" />
    <template v-else>
      <p class="hint">
        共 {{ ports.count }} 个；进程名来自 /proc/&lt;pid&gt;/fd，读不到时显示“未知”。
      </p>
      <UiTable
        :columns="columns"
        :data="rows"
        :pagination="false"
        :scroll="scroll"
        row-key="key"
        stripe
      >
        <template #bind="{ record }">
          <span class="mono">{{ bind(record) }}</span>
        </template>
        <template #protocol="{ record }">{{ record.protocol }} / {{ record.family }}</template>
        <template #state="{ record }">{{ stateText(record.state) }}</template>
        <template #process="{ record }">
          <UiTag v-if="record.process_known" size="small" color="green">
            {{ `${record.process} (${record.pid})` }}
          </UiTag>
          <UiTag v-else size="small" color="gray">未知</UiTag>
        </template>
      </UiTable>
    </template>
  </UiCard>
</template>

<style scoped>
.hint {
  margin: 0 0 var(--sp-12);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
