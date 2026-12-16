<script setup lang="ts">
// Published container ports are a warning surface, not a second firewall.
// Docker writes its own DOCKER/DOCKER-USER chains; this page neither edits them
// nor claims a host INPUT rule covers the container.
import { computed } from 'vue'
import type { FirewallInventoryDockerPort } from '../../../api/security'
import {
  EmptyState,
  UiAlert,
  UiCard,
  UiTable,
  UiTag,
  statusColor,
} from '../../../components/ui'
import { useNarrow } from '../../../composables/useNarrow'
import { dockerDetail, dockerHost, protocolLabel } from '../firewall-format'

const props = defineProps<{ ports: FirewallInventoryDockerPort[] }>()

const rows = computed(() =>
  props.ports.map((port) => ({
    ...port,
    key: `${port.container}:${port.host_ip ?? ''}:${port.host_port ?? ''}:${port.container_port}:${port.protocol}`,
  })),
)

const published = computed(() => props.ports.filter((port) => port.published).length)
const conflicts = computed(() => props.ports.filter((port) => port.conflict).length)

const narrow = useNarrow()
const wideColumns = [
  { title: '容器', slotName: 'container', width: 200 },
  { title: '主机端口', slotName: 'host', width: 168 },
  { title: '容器端口', slotName: 'containerPort', width: 112 },
  { title: '协议', slotName: 'protocol', width: 88 },
  { title: '状态', slotName: 'published', width: 96 },
  { title: '冲突', slotName: 'conflict', width: 128 },
  { title: '说明', slotName: 'detail', width: 280 },
]
const narrowColumns = [
  { title: '容器', slotName: 'container', width: 140 },
  { title: '主机端口', slotName: 'host', width: 150 },
  { title: '冲突', slotName: 'conflict', width: 120 },
]
const columns = computed(() => (narrow.value ? narrowColumns : wideColumns))
const scroll = computed(() => ({ x: '100%', minWidth: narrow.value ? 430 : 1080 }))
</script>

<template>
  <UiCard title="Docker 发布端口">
    <template #extra>
      <span class="hint">{{ published }} 个已发布 · {{ conflicts }} 个疑似冲突</span>
    </template>
    <div class="docker-stack">
      <UiAlert
        v-if="ports.length"
        type="warning"
        title="Docker 发布端口可能不受 INPUT 规则限制"
      >
        Docker 会写入自己的 DOCKER/DOCKER-USER 链；面板不会修改这些链，也不会把发布端口当成已受保护。
      </UiAlert>
      <UiTable
        :columns="columns"
        :data="rows"
        :pagination="false"
        :scroll="scroll"
        row-key="key"
        size="small"
        stripe
      >
        <template #empty>
          <EmptyState
            kind="empty"
            title="没有读到 Docker 发布端口"
            reason="本机没有运行中的容器，或 docker ps 不可用。"
            next="容器发布端口后会在这里只读显示，并标出与主机规则的重叠。"
          />
        </template>
        <template #container="{ record }">
          <span class="mono container">{{ record.container }}</span>
          <span v-if="record.host_ip" class="cell-sub mono">{{ record.host_ip }}</span>
        </template>
        <template #host="{ record }">
          <span class="mono">{{ dockerHost(record) }}</span>
        </template>
        <template #containerPort="{ record }">
          <span class="mono">{{ record.container_port }}</span>
        </template>
        <template #protocol="{ record }">{{ protocolLabel(record.protocol) }}</template>
        <template #published="{ record }">
          <UiTag size="small" :color="statusColor(record.published ? 'success' : 'neutral')">
            {{ record.published ? '已发布' : '仅暴露' }}
          </UiTag>
        </template>
        <template #conflict="{ record }">
          <UiTag size="small" :color="statusColor(record.conflict ? 'danger' : 'neutral')">
            {{ record.conflict ? '与规则重叠' : '未发现' }}
          </UiTag>
        </template>
        <template #detail="{ record }">
          <span class="note">{{ dockerDetail(record) }}</span>
        </template>
      </UiTable>
    </div>
  </UiCard>
</template>

<style scoped>
.docker-stack {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-12);
}

.container {
  display: block;
  overflow-wrap: anywhere;
}

.cell-sub {
  display: block;
  overflow-wrap: anywhere;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.note {
  display: block;
  overflow-wrap: anywhere;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
