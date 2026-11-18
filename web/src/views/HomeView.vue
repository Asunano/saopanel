<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { NAlert, NSpin, NTag } from 'naive-ui'
import { api, type Health, type NodeView } from '../api'
import AppIcon from '../components/AppIcon.vue'

// The dashboard is the only builtin view in M0-4. It reads two endpoints and
// nothing else: /api/nodes for host state, /api/health for the panel version.
// No module-specific request is made here, which is what keeps a disabled
// module from being contacted by the home page (05 §M0-4 acceptance).

const nodes = ref<NodeView[]>([])
const health = ref<Health | null>(null)
const loading = ref(true)
const error = ref('')
let timer: number | undefined

const primary = computed(() => nodes.value[0])

async function refresh() {
  try {
    const [n, h] = await Promise.all([api.nodes(), api.health()])
    nodes.value = n.nodes
    health.value = h
    error.value = ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : '读取失败'
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  refresh()
  timer = window.setInterval(refresh, 10_000)
})

onUnmounted(() => {
  if (timer) window.clearInterval(timer)
})

function kb(v?: number): string {
  if (!v || v <= 0) return '—'
  const gb = v / 1024 / 1024
  if (gb >= 1024) return (gb / 1024).toFixed(1) + ' TB'
  if (gb >= 1) return gb.toFixed(1) + ' GB'
  return Math.round(v / 1024) + ' MB'
}

function pct(v?: number): string {
  return typeof v === 'number' ? v.toFixed(1) + '%' : '—'
}

function num(v?: number, digits = 2): string {
  return typeof v === 'number' ? v.toFixed(digits) : '—'
}

function uptime(sec?: number): string {
  if (!sec || sec <= 0) return '—'
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  if (d > 0) return `${d} 天 ${h} 小时`
  if (h > 0) return `${h} 小时 ${m} 分`
  return `${m} 分钟`
}

function ago(sec?: number): string {
  if (typeof sec !== 'number') return '—'
  if (sec < 5) return '刚刚'
  if (sec < 60) return `${Math.round(sec)} 秒前`
  if (sec < 3600) return `${Math.round(sec / 60)} 分钟前`
  return `${Math.round(sec / 3600)} 小时前`
}

const cards = computed(() => {
  const s = primary.value?.snapshot
  const cores = s?.cpu.cores && s.cpu.cores > 0 ? s.cpu.cores : 1
  return [
    {
      key: 'load',
      icon: 'speedometer',
      label: '负载',
      value: s ? num(s.load.one) : '—',
      hint: s ? `5 分钟 ${num(s.load.five)} · 15 分钟 ${num(s.load.fifteen)}` : '等待节点上报',
      bar: s ? Math.min(100, (s.load.one / cores) * 100) : 0,
      tone: 'blue',
    },
    {
      key: 'mem',
      icon: 'cpu',
      label: '内存',
      value: s ? pct(s.mem.used_pct) : '—',
      hint: s ? `${kb(s.mem.used_kb)} / ${kb(s.mem.total_kb)}` : '等待节点上报',
      bar: s ? s.mem.used_pct : 0,
      tone: 'violet',
    },
    {
      key: 'disk',
      icon: 'database',
      label: '磁盘',
      value: s ? pct(s.disk?.used_pct) : '—',
      hint: s ? `${kb(s.disk?.used_kb)} / ${kb(s.disk?.total_kb)}` : '等待节点上报',
      bar: s ? (s.disk?.used_pct ?? 0) : 0,
      tone: 'teal',
    },
    {
      key: 'services',
      icon: 'box',
      label: '服务',
      value: s ? String(s.services.enabled) : '—',
      hint: s ? (s.services.systemd ? 'systemd 已启用单元' : '未检测到 systemd') : '等待节点上报',
      bar: 0,
      tone: 'amber',
    },
  ]
})
</script>

<template>
  <div class="page">
    <NAlert v-if="error" type="warning" :bordered="false" class="page-alert">
      无法读取节点数据：{{ error }}
    </NAlert>

    <section class="cards">
      <article v-for="c in cards" :key="c.key" class="card stat" :class="`tone-${c.tone}`">
        <div class="stat-head">
          <span class="stat-icon"><AppIcon :name="c.icon" :size="17" /></span>
          <span class="stat-label">{{ c.label }}</span>
        </div>
        <div class="stat-value">{{ c.value }}</div>
        <div class="stat-hint">{{ c.hint }}</div>
        <div v-if="c.bar > 0" class="bar"><span :style="{ width: Math.min(100, c.bar) + '%' }" /></div>
      </article>
    </section>

    <section class="card">
      <header class="card-head">
        <h2>节点</h2>
        <span class="muted">{{ nodes.length }} 台</span>
      </header>

      <div v-if="loading" class="empty"><NSpin size="small" /> 加载中…</div>

      <div v-else-if="nodes.length === 0" class="empty-state">
        <p>还没有节点接入。</p>
        <p class="muted">在受管机器上启动 agent，它会主动连到面板并出现在这里：</p>
        <code class="snippet">saopanel-agent --server wss://&lt;面板地址&gt;/agent</code>
      </div>

      <div v-else class="node-list">
        <div v-for="n in nodes" :key="n.id" class="node-row">
          <div class="node-main">
            <span class="dot" :class="{ on: n.status === 'online' }" />
            <div>
              <div class="node-name">{{ n.name }}</div>
              <div class="muted small">{{ n.os }}/{{ n.arch }} · agent {{ n.agent_version }}</div>
            </div>
          </div>
          <div class="node-metrics">
            <div><span class="muted">CPU</span> {{ n.snapshot?.cpu.warming_up ? '—' : pct(n.snapshot?.cpu.usage_pct) }}</div>
            <div><span class="muted">内存</span> {{ pct(n.snapshot?.mem.used_pct) }}</div>
            <div><span class="muted">运行</span> {{ uptime(n.snapshot?.uptime_sec) }}</div>
          </div>
          <div class="node-status">
            <NTag :type="n.status === 'online' ? 'success' : 'default'" size="small" :bordered="false">
              {{ n.status === 'online' ? '在线' : '离线' }}
            </NTag>
            <span class="muted small">{{ ago(n.last_seen_sec) }}</span>
          </div>
        </div>
      </div>
    </section>

    <p class="foot muted small">
      <template v-if="health">
        {{ health.version }} · {{ health.commit }} · 数据库 {{ health.db }}
      </template>
    </p>
  </div>
</template>
