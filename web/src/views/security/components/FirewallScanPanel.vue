<script setup lang="ts">
// Local listening-port inventory. The backend's only command is ss -lntup with
// a /proc/net fallback; this panel never implies a remote scan and never marks
// a port as protected just because it is listening.
import { computed } from 'vue'
import type { FirewallPortListener, FirewallPortScan } from '../../../api/security'
import {
  UiAlert,
  UiButton,
  UiModal,
  UiSkeleton,
  UiTable,
  UiTag,
  statusColor,
} from '../../../components/ui'
import { timestamp } from '../firewall-format'
import {
  listenerEndpoint,
  listenerFamilyLabel,
  listenerRuleText,
  scanSummary,
  scanToolText,
} from '../firewall-ops'

const props = defineProps<{
  visible: boolean
  loading: boolean
  error: string
  scan: FirewallPortScan | null
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'refresh'): void
}>()

const columns = [
  { title: '协议', slotName: 'protocol', width: 80 },
  { title: '地址族', slotName: 'family', width: 88 },
  { title: '监听地址', slotName: 'address', width: 200 },
  { title: '进程', slotName: 'process', width: 150 },
  { title: 'Docker', slotName: 'docker', width: 92 },
  { title: '匹配的受管规则', slotName: 'rules', width: 320 },
]
const rows = computed(() =>
  (props.scan?.listeners ?? []).map((listener) => ({
    ...listener,
    key: `${listener.protocol}:${listener.family}:${listener.address}:${listener.port}`,
  })),
)
const summary = computed(() => scanSummary(props.scan))
const warnings = computed(() => props.scan?.warnings ?? [])

function rulesText(listener: FirewallPortListener): string {
  if (listener.rules.length === 0) return '无匹配的受管规则'
  return listener.rules.map(listenerRuleText).join('\n')
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="端口扫描（本地只读）"
    :width="1040"
    :busy="loading"
    @cancel="emit('update:visible', false)"
  >
    <div class="stack">
      <UiAlert type="info" title="只看本机监听 socket">
        唯一命令是 <code>ss -lntup</code>；失败或缺命令时读取 <code>/proc/net</code>。
        不发起远程探测、不发送数据包、不使用 nmap。匹配规则只来自本次清单的受管标记。
      </UiAlert>
      <UiAlert v-if="error" type="error" title="端口扫描失败">{{ error }}</UiAlert>

      <div class="head">
        <div class="chips">
          <UiTag size="small" color="gray">{{ `监听 ${summary.total}` }}</UiTag>
          <UiTag size="small" color="arcoblue">{{ `IPv4 ${summary.ipv4}` }}</UiTag>
          <UiTag size="small" color="arcoblue">{{ `IPv6 ${summary.ipv6}` }}</UiTag>
          <UiTag size="small" color="gray">{{ `双栈 ${summary.both}` }}</UiTag>
          <UiTag size="small" color="gray">{{ `TCP ${summary.tcp} / UDP ${summary.udp}` }}</UiTag>
          <UiTag size="small" :color="statusColor(summary.docker ? 'warning' : 'neutral')">
            {{ `Docker ${summary.docker}` }}
          </UiTag>
          <UiTag size="small" color="green">{{ `匹配受管规则 ${summary.matched}` }}</UiTag>
        </div>
        <span class="hint">
          {{ scanToolText(scan) }}
          <template v-if="scan"> · {{ timestamp(scan.generated_at) }}</template>
        </span>
        <UiButton size="small" :loading="loading" @click="emit('refresh')">重新扫描</UiButton>
      </div>

      <UiSkeleton v-if="loading" :animation="true" />

      <template v-else-if="scan">
        <UiAlert v-if="!scan.available" type="warning" title="扫描不可用">
          后端没有读到监听端口；下面的空集合不代表主机没有监听服务。
        </UiAlert>
        <UiAlert v-for="(warning, index) in warnings" :key="`${index}-${warning}`" type="warning">
          {{ warning }}
        </UiAlert>

        <UiTable
          :columns="columns"
          :data="rows"
          :pagination="false"
          :scroll="{ x: '100%', minWidth: 930 }"
          row-key="key"
          size="small"
          stripe
        >
          <template #empty>
            <p class="hint">没有读到监听端口。</p>
          </template>
          <template #protocol="{ record }">
            <span class="mono">{{ record.protocol.toUpperCase() }}</span>
          </template>
          <template #family="{ record }">{{ listenerFamilyLabel(record.family) }}</template>
          <template #address="{ record }">
            <span class="mono">{{ listenerEndpoint(record) }}</span>
          </template>
          <template #process="{ record }">
            {{ record.process || '进程不可读' }}
          </template>
          <template #docker="{ record }">
            <UiTag v-if="record.docker" size="small" color="orange" title="Docker 发布端口可能绕过 INPUT 规则；面板不接管 DOCKER 链">
              Docker 发布
            </UiTag>
            <span v-else class="hint">—</span>
          </template>
          <template #rules="{ record }">
            <span class="rules mono">{{ rulesText(record) }}</span>
          </template>
        </UiTable>
      </template>

      <p v-else class="hint">还没有扫描结果。</p>

    </div>
    <template #footer>
      <div class="actions">
        <UiButton :disabled="loading" @click="emit('update:visible', false)">关闭</UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.stack {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.head,
.chips,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.actions {
  justify-content: flex-end;
}

.rules {
  display: block;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-mono);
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
