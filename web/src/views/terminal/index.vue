<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api, request } from '../../api'
import {
  PageShell,
  Toolbar,
  UiAlert,
  UiButton,
  UiCard,
  UiSelect,
  UiTag,
  statusColor,
  type StatusTone,
} from '../../components/ui'
import { nodeList, nodeState, loadNodes } from '../../composables/useNodeContext'
import { useShellOverlay } from '../../composables/useShellOverlay'
import { session } from '../../state'
import { describeApiError } from '../../errors'
import { listSshTargets, sshTerminalTicket, type SshTarget } from '../../api/ssh'
import SshTargetManager from './components/SshTargetManager.vue'
import TerminalSidePanel from './components/TerminalSidePanel.vue'
import { useTerminalSession, type SessionTicket } from './session'

type TargetKind = 'local' | 'node' | 'ssh'

const route = useRoute()
const targetKind = ref<TargetKind>('local')
const nodeID = ref('')
const sshID = ref('')
const sshTargets = ref<SshTarget[]>([])
const sshError = ref('')
const managerOpen = ref(false)
const isAdmin = computed(() => session.user?.role === 'admin')

const kindOptions = [
  { label: '本机 root shell', value: 'local' },
  { label: 'Agent 节点', value: 'node' },
  { label: '外部 SSH', value: 'ssh' },
]

const nodeOptions = computed(() =>
  nodeList.value.map((node) => ({
    label: `${node.name || node.id}${node.status === 'online' ? '' : '（离线）'}`,
    value: node.id,
  })),
)
const sshOptions = computed(() =>
  sshTargets.value.map((target) => ({
    label: `${target.name}（${target.user}@${target.host}:${target.port}）`,
    value: target.id,
  })),
)
const targetReady = computed(() => {
  if (targetKind.value === 'node') return !!nodeID.value
  if (targetKind.value === 'ssh') return !!sshID.value
  return true
})
// The page accepts /terminal?path=<current dir>; host and node shells open
// there, while an external SSH target has its own login directory.
const requestedCwd = computed(() =>
  typeof route.query.path === 'string' ? route.query.path.trim() : '',
)

interface TerminalTicketBody {
  ticket: string
  expires_in: number
  ws_path: string
}

async function openTargetTicket(): Promise<SessionTicket> {
  const cwd = requestedCwd.value
  if (targetKind.value === 'node') {
    const id = encodeURIComponent(nodeID.value)
    const ticket = await request<TerminalTicketBody>(
      `/api/nodes/${id}/v1/terminal/tickets`,
      { method: 'POST', ...(cwd ? { body: JSON.stringify({ cwd }) } : {}) },
    )
    // The agent's own ticket only names /v1/terminal; the node half of the
    // BFF is what makes the socket reach the node the operator chose.
    return { ticket: ticket.ticket, ws_path: `/api/nodes/${id}/v1/terminal` }
  }
  if (targetKind.value === 'ssh') {
    return sshTerminalTicket(sshID.value, 0, 0)
  }
  return api.terminalSession(cwd)
}

const {
  status, error, notice, output, opened, outputEl, inputEl,
  statusText, sessionLine, atLogin,
  connect, disconnect, sendResize, onKeydown, onPaste,
  onCompositionStart, onCompositionEnd, focusTerminal, clearOutput,
} = useTerminalSession(openTargetTicket)

async function loadSshTargets() {
  if (!isAdmin.value) return
  try {
    sshTargets.value = await listSshTargets()
    sshError.value = ''
    if (!sshTargets.value.some((target) => target.id === sshID.value)) {
      sshID.value = sshTargets.value[0]?.id ?? ''
    }
  } catch (e) {
    sshError.value = describeApiError(e)
  }
}

function syncDefaults() {
  if (!nodeID.value) {
    nodeID.value = nodeState.nodeId || nodeList.value.find((node) => node.status === 'online')?.id || nodeList.value[0]?.id || ''
  }
}

function stopCurrent() {
  if (status.value === 'connected' || status.value === 'connecting') disconnect()
  notice.value = ''
  error.value = ''
}

watch([nodeList, nodeState], syncDefaults, { deep: true })
watch(isAdmin, (admin) => {
  if (admin) void loadSshTargets()
})
watch(managerOpen, (open) => {
  if (!open) void loadSshTargets()
})

// The card is the fullscreen host: its root element is what goes fullscreen,
// so the page never wraps Arco's card in a second bordered box.
const surface = ref<InstanceType<typeof UiCard> | null>(null)
const sideTab = ref('servers')
const sideOpen = ref(false)

function openSide(tab: string) {
  sideTab.value = tab
  sideOpen.value = true
}

// The phone/tablet drawer is an in-app overlay: useShellOverlay owns the
// initial focus, Tab trap, Escape, background inert while open and focus
// return to the side-jump button. `inertRoot` is the outer root that holds
// both the scrim and the panel, while `container` is the panel itself.
const drawerRoot = ref<HTMLElement | null>(null)
const drawerPanel = ref<HTMLElement | null>(null)
useShellOverlay({
  active: () => sideOpen.value,
  container: drawerPanel,
  inertRoot: () => drawerRoot.value,
  onClose: () => { sideOpen.value = false },
  initialFocus: () =>
    drawerPanel.value?.querySelector<HTMLElement>('button:not([disabled])') ?? drawerPanel.value,
})

onMounted(() => {
  void loadNodes()
  void loadSshTargets()
  syncDefaults()
})

const tone = computed<StatusTone>(() => {
  if (status.value === 'connected') return 'success'
  if (status.value === 'error') return 'danger'
  if (status.value === 'connecting') return 'warning'
  return 'neutral'
})

const connectionIssue = computed(() => error.value || notice.value)

async function toggleFullscreen() {
  try {
    if (document.fullscreenElement) {
      await document.exitFullscreen()
      return
    }
    const el = surface.value?.$el as HTMLElement | undefined
    await el?.requestFullscreen()
  } catch {
    // A browser or embedding policy may refuse fullscreen; the page stays usable.
  }
}
</script>

<template>
  <PageShell fill>
    <Toolbar aria-label="连接目标" class="terminal-toolbar">
      <template #start>
        <span id="terminal-target-label" class="target-label">连接目标</span>
        <span class="target-field target-kind" role="group" aria-labelledby="terminal-target-label">
          <UiSelect
            v-model="targetKind"
            :options="kindOptions"
            aria-label="连接目标"
            @change="stopCurrent"
          />
        </span>
        <span v-if="targetKind === 'node'" class="target-field target-value" role="group" aria-label="Agent 节点">
          <UiSelect
            v-model="nodeID"
            :options="nodeOptions"
            placeholder="选择 agent 节点"
            aria-label="Agent 节点"
            @change="stopCurrent"
          />
        </span>
        <span v-if="targetKind === 'ssh'" class="target-field target-value" role="group" aria-label="外部 SSH 目标">
          <UiSelect
            v-model="sshID"
            :options="sshOptions"
            placeholder="选择外部 SSH 目标"
            aria-label="外部 SSH 目标"
            @change="stopCurrent"
          />
        </span>
        <UiButton v-if="isAdmin" size="small" @click="managerOpen = true">
          {{ sshOptions.length ? '管理 SSH 目标' : '添加 SSH 目标' }}
        </UiButton>
      </template>
      <template #end>
        <div class="terminal-toolbar-end">
          <span v-if="!targetReady" class="hint">先选择连接目标</span>
          <span v-if="sshError" class="target-error">{{ sshError }}</span>
          <div class="terminal-toolbar-actions">
            <UiTag size="small" :color="statusColor(tone)">{{ statusText }}</UiTag>
            <UiButton size="small" @click="toggleFullscreen">全屏</UiButton>
            <span class="side-jump-group">
              <UiButton class="side-jump" size="small" @click="openSide('servers')">服务器</UiButton>
              <UiButton class="side-jump" size="small" @click="openSide('commands')">命令</UiButton>
              <UiButton class="side-jump" size="small" @click="openSide('audit')">审计</UiButton>
            </span>
            <UiButton
              v-if="status === 'connected' || status === 'connecting'"
              @click="disconnect"
            >
              断开
            </UiButton>
            <UiButton v-else type="primary" :disabled="!targetReady" @click="connect">
              {{ status === 'closed' || status === 'error' ? '重新连接' : '连接终端' }}
            </UiButton>
          </div>
        </div>
      </template>
    </Toolbar>

    <UiAlert
      class="risk-bar"
      type="warning"
      title="管理员 root shell（高风险）"
    >
      <span class="risk-short">命令以 agent 权限直接运行，不受站点、数据库和 AI 审批保护。</span>
      <span class="risk-full">命令直接运行在节点宿主机，拥有 agent 进程的权限，不受站点、数据库和 AI 审批保护。</span>
      <span v-if="opened && !opened.root" class="risk-hint">
        {{
          targetKind === 'ssh'
            ? `外部 SSH 以 ${opened.user} 权限运行，不是 root。`
            : `agent 当前以 ${opened.user} 运行，终端不会假装拥有 root。`
        }}
      </span>
    </UiAlert>

    <p v-if="connectionIssue" class="connection-issue" :class="{ danger: !!error }" role="status">
      {{ connectionIssue }}
    </p>

    <div class="terminal-workspace">
      <UiCard
        ref="surface"
        class="terminal-surface"
        role="region"
        aria-label="终端工作区"
        flush
        fill
      >
        <header class="terminal-head">
          <span class="terminal-meta" :title="sessionLine">{{ sessionLine }}</span>
          <span v-if="opened && opened.cwd" class="hint">起始目录 {{ opened.cwd }}</span>
          <span v-else-if="targetKind !== 'ssh' && requestedCwd" class="hint">
            将在 {{ requestedCwd }} 打开
          </span>
          <div class="terminal-actions">
            <span class="hint">单会话 · 空闲 10 分钟 / 最长 30 分钟</span>
            <UiButton size="small" :disabled="!output" @click="clearOutput">清屏</UiButton>
            <UiButton v-if="status === 'connected'" size="small" @click="sendResize">
              适配窗口
            </UiButton>
          </div>
        </header>
        <div class="terminal-frame" @click="focusTerminal">
          <pre ref="outputEl" class="terminal-output">{{ output || (atLogin ? '点击“连接终端”开始。' : '') }}</pre>
          <textarea
            ref="inputEl"
            class="terminal-keys"
            aria-label="终端输入"
            spellcheck="false"
            autocapitalize="off"
            autocomplete="off"
            @keydown="onKeydown"
            @paste="onPaste"
            @compositionstart="onCompositionStart"
            @compositionend="onCompositionEnd"
          />
        </div>
      </UiCard>

      <aside class="terminal-side" aria-label="终端侧栏">
        <UiCard class="side-card" flush fill>
          <div class="side-body">
            <TerminalSidePanel v-model:tab="sideTab" />
          </div>
        </UiCard>
      </aside>
    </div>

    <Transition name="drawer">
      <div v-if="sideOpen" ref="drawerRoot" class="terminal-drawer">
        <button
          type="button"
          class="drawer-backdrop"
          aria-label="关闭终端侧栏"
          tabindex="-1"
          aria-hidden="true"
          @click="sideOpen = false"
        />
        <section
          ref="drawerPanel"
          class="drawer-panel"
          role="dialog"
          aria-modal="true"
          aria-label="终端侧栏"
          tabindex="-1"
        >
          <header class="drawer-head">
            <strong>终端侧栏</strong>
            <UiButton size="small" aria-label="关闭终端侧栏" @click="sideOpen = false">关闭</UiButton>
          </header>
          <div class="drawer-body">
            <TerminalSidePanel v-model:tab="sideTab" />
          </div>
        </section>
      </div>
    </Transition>

    <SshTargetManager v-model:visible="managerOpen" @changed="loadSshTargets" />
  </PageShell>
</template>

<style scoped src="./terminal.css"></style>
