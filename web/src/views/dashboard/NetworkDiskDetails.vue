<script setup lang="ts">
// Live network / disk IO for the current node. One card, two modes: the
// aggregate is the default so a quiet docker0 never hides the host's traffic.
import { computed, ref, watch } from 'vue'
import type { DiskIO, NetInterface, Snapshot } from '../../api'
import type { HistoryPoint } from '../../api/monitor'
import { ChartCard, UiButton, UiSelect } from '../../components/ui'
import MetricChart, { type MetricSeries } from '../monitor/components/MetricChart.vue'

const props = defineProps<{ snapshot?: Snapshot }>()

type Mode = 'network' | 'disk'
const MODES: { key: Mode; label: string }[] = [
  { key: 'network', label: '流量' },
  { key: 'disk', label: '磁盘 IO' },
]
const mode = ref<Mode>('network')
const iface = ref('')
const diskName = ref('')
const samples = ref<HistoryPoint[]>([])
const WINDOW_SEC = 30
const MAX = 60

const interfaces = computed<NetInterface[]>(() => props.snapshot?.net?.interfaces ?? [])
const disks = computed<DiskIO[]>(() => props.snapshot?.disk?.io ?? [])
const ifaceOptions = computed(() => [
  { label: '全部网卡（汇总）', value: '' },
  ...interfaces.value.map((item) => ({ label: item.name, value: item.name })),
])
const diskOptions = computed(() => [
  { label: '全部磁盘（汇总）', value: '' },
  ...disks.value.map((item) => ({ label: item.name, value: item.name })),
])

const ifaceStat = computed(() => {
  const found = interfaces.value.find((item) => item.name === iface.value)
  if (found) return found
  return {
    name: '全部网卡（汇总）',
    rx_bps: props.snapshot?.net?.rx_bps ?? 0,
    tx_bps: props.snapshot?.net?.tx_bps ?? 0,
    rx_bytes: props.snapshot?.net?.rx_bytes ?? 0,
    tx_bytes: props.snapshot?.net?.tx_bytes ?? 0,
  }
})

const diskStat = computed(() => {
  const found = disks.value.find((item) => item.name === diskName.value)
  if (found) {
    return {
      name: found.name,
      read_bps: found.read_bps,
      write_bps: found.write_bps,
      read_iops: found.read_iops,
      write_iops: found.write_iops,
      await_ms: found.await_ms ?? 0,
    }
  }
  const out = { name: '全部磁盘（汇总）', read_bps: 0, write_bps: 0, read_iops: 0, write_iops: 0, await_ms: 0 }
  for (const item of disks.value) {
    out.read_bps += item.read_bps
    out.write_bps += item.write_bps
    out.read_iops += item.read_iops
    out.write_iops += item.write_iops
    out.await_ms += item.await_ms ?? 0
  }
  if (disks.value.length > 1) out.await_ms /= disks.value.length
  return out
})

const series = computed<MetricSeries[]>(() =>
  mode.value === 'network'
    ? [
        { key: 'net_tx', label: '上行', tone: 'success', factor: 1 / 1024, suffix: ' KiB/s' },
        { key: 'net_rx', label: '下行', tone: 'warning', factor: 1 / 1024, suffix: ' KiB/s' },
      ]
    : [
        { key: 'disk_read', label: '读取', tone: 'info', factor: 1 / 1024, suffix: ' KiB/s' },
        { key: 'disk_write', label: '写入', tone: 'warning', factor: 1 / 1024, suffix: ' KiB/s' },
      ],
)

const legend = computed(() =>
  series.value.map((item) => ({ key: item.key, label: item.label, tone: item.tone })),
)
const title = '网络 / 磁盘 IO'
const empty = computed(() => !props.snapshot)

function blank(ts: number): HistoryPoint {
  return {
    ts,
    cpu: 0,
    mem_used_kb: 0,
    mem_total_kb: 0,
    mem_pct: 0,
    disk_used_kb: 0,
    disk_total_kb: 0,
    disk_pct: 0,
    load1: 0,
    load5: 0,
    load15: 0,
    net_rx: 0,
    net_tx: 0,
  }
}

function append(snapshot: Snapshot) {
  const ts = snapshot.taken_at || Math.floor(Date.now() / 1000)
  const point = blank(ts)
  point.net_rx = ifaceStat.value.rx_bps
  point.net_tx = ifaceStat.value.tx_bps
  point.disk_read = diskStat.value.read_bps
  point.disk_write = diskStat.value.write_bps
  const last = samples.value[samples.value.length - 1]
  if (last && last.ts === ts) samples.value[samples.value.length - 1] = point
  else {
    // Keep a true 30-second window: the refresh cadence (5s) and the agent's
    // snapshot cadence can differ, so count alone is not a time window.
    const cutoff = ts - WINDOW_SEC
    samples.value = [...samples.value, point]
      .filter((item) => item.ts >= cutoff)
      .slice(-MAX)
  }
}

watch(
  interfaces,
  (list) => {
    if (iface.value && !list.some((item) => item.name === iface.value)) iface.value = ''
  },
  { immediate: true },
)
watch(
  disks,
  (list) => {
    if (diskName.value && !list.some((item) => item.name === diskName.value)) diskName.value = ''
  },
  { immediate: true },
)
watch(
  () => props.snapshot,
  (snapshot) => {
    if (snapshot) append(snapshot)
  },
  { immediate: true, deep: true },
)
watch([iface, diskName], () => {
  // A new scope starts a new series: mixing samples would draw one interface's
  // or disk's history under another. Switching the mode keeps the history on
  // purpose — every sample already carries the network and the disk values of
  // the current selection, so only the drawn series change.
  samples.value = []
  if (props.snapshot) append(props.snapshot)
})

function formatBps(value: number): string {
  if (value >= 1024 * 1024) return `${(value / 1024 / 1024).toFixed(1)} MiB/s`
  if (value >= 1024) return `${(value / 1024).toFixed(1)} KiB/s`
  return `${Math.round(value)} B/s`
}

function formatBytes(value: number): string {
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  let size = Math.max(0, value)
  let unit = 0
  while (size >= 1024 && unit < units.length - 1) {
    size /= 1024
    unit += 1
  }
  return `${size >= 100 || unit === 0 ? Math.round(size) : size.toFixed(1)} ${units[unit]}`
}

function formatIops(value: number): string {
  return value >= 100 ? value.toFixed(0) : value.toFixed(1)
}
</script>

<template>
  <ChartCard
    class="detail-chart"
    :title="title"
    :legend="legend"
    :empty="empty"
    :refreshable="false"
    empty-title="等待节点数据"
    empty-reason="节点首次上报后，这里会显示网络和磁盘 IO 最近 30 秒的曲线。"
    empty-next="确认节点在线；节点约每 10 秒上报一次。"
  >
    <div class="detail-controls">
      <div class="mode-switch" role="group" aria-label="详情类型">
        <UiButton
          v-for="item in MODES"
          :key="item.key"
          size="small"
          :type="mode === item.key ? 'primary' : 'outline'"
          :aria-pressed="mode === item.key"
          @click="mode = item.key"
        >
          {{ item.label }}
        </UiButton>
      </div>
      <div class="detail-range" role="group" aria-labelledby="network-disk-target-label">
        <span id="network-disk-target-label" class="control-label">{{ mode === 'network' ? '网卡' : '磁盘' }}</span>
        <UiSelect
          v-if="mode === 'network'"
          v-model="iface"
          class="detail-select"
          size="small"
          aria-label="网卡"
          :options="ifaceOptions"
          placeholder="全部网卡（汇总）"
        />
        <UiSelect
          v-else
          v-model="diskName"
          class="detail-select"
          size="small"
          aria-label="磁盘"
          :options="diskOptions"
          placeholder="全部磁盘（汇总）"
        />
      </div>
    </div>

    <div :key="mode" class="rate-grid io-enter">
      <template v-if="mode === 'network'">
      <div class="rate-card up">
        <span class="rate-label"><i class="rate-dot up"></i>上行</span>
        <b>{{ formatBps(ifaceStat.tx_bps) }}</b>
      </div>
      <div class="rate-card down">
        <span class="rate-label"><i class="rate-dot down"></i>下行</span>
        <b>{{ formatBps(ifaceStat.rx_bps) }}</b>
      </div>
      <div class="rate-card">
        <span class="rate-label">总发送</span>
        <b>{{ formatBytes(ifaceStat.tx_bytes) }}</b>
      </div>
      <div class="rate-card">
        <span class="rate-label">总接收</span>
        <b>{{ formatBytes(ifaceStat.rx_bytes) }}</b>
      </div>
      </template>
      <template v-else>
      <div class="rate-card">
        <span class="rate-label">读取</span>
        <b>{{ formatBps(diskStat.read_bps) }}</b>
      </div>
      <div class="rate-card">
        <span class="rate-label">写入</span>
        <b>{{ formatBps(diskStat.write_bps) }}</b>
      </div>
      <div class="rate-card">
        <span class="rate-label">IOPS</span>
        <b>{{ formatIops(diskStat.read_iops + diskStat.write_iops) }}</b>
      </div>
      <div class="rate-card">
        <span class="rate-label">平均 await</span>
        <b>{{ diskStat.await_ms.toFixed(1) }} ms</b>
      </div>
      </template>
    </div>

    <MetricChart
      :key="`${mode}:${iface}:${diskName}`"
      :points="samples"
      :series="series"
      :ariaLabel="`${title} 最近 30 秒曲线`"
      sparse-hint="曲线采集中，约 10 秒后出现。"
    />
  </ChartCard>
</template>

<style scoped src="./NetworkDiskDetails.css"></style>
