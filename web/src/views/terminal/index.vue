<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  PageHeader,
  PageShell,
  StatusTag,
  UiButton,
  type StatusTone,
} from '../../components/ui'
import TerminalSidePanel from './components/TerminalSidePanel.vue'
import { useTerminalSession } from './session'

const {
  status, error, notice, output, opened, outputEl, inputEl,
  statusText, sessionLine, atLogin,
  connect, disconnect, sendResize, onKeydown, onPaste,
  onCompositionStart, onCompositionEnd, focusTerminal, clearOutput,
} = useTerminalSession()

const surface = ref<HTMLElement | null>(null)
const sideTab = ref('servers')
const sideOpen = ref(false)

function openSide(tab: string) {
  sideTab.value = tab
  sideOpen.value = true
}

function onEscape(event: KeyboardEvent) {
  if (event.key !== 'Escape' || !sideOpen.value) return
  sideOpen.value = false
}

onMounted(() => window.addEventListener('keydown', onEscape))
onBeforeUnmount(() => window.removeEventListener('keydown', onEscape))

const tone = computed<StatusTone>(() => {
  if (status.value === 'connected') return 'success'
  if (status.value === 'error') return 'danger'
  if (status.value === 'connecting') return 'warning'
  return 'neutral'
})

const connectionIssue = computed(() => error.value || notice.value)

async function toggleFullscreen() {
  try {
    if (document.fullscreenElement) await document.exitFullscreen()
    else await surface.value?.requestFullscreen()
  } catch {
    // A browser or embedding policy may refuse fullscreen; the page stays usable.
  }
}
</script>

<template>
  <PageShell fill>
    <PageHeader
      compact
      title="终端"
      description="通过节点 agent 打开真实 PTY；面板不执行 shell，本页固定使用单个会话。"
    >
      <template #extra>
        <StatusTag :tone="tone" :text="statusText" dot />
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
        <UiButton v-else type="primary" @click="connect">
          {{ status === 'closed' || status === 'error' ? '重新连接' : '连接终端' }}
        </UiButton>
      </template>
    </PageHeader>

    <div class="risk-bar" role="note">
      <strong>管理员 root shell（高风险）</strong>
      <span>命令直接运行在节点宿主机，拥有 agent 进程的权限，不受站点、数据库和 AI 审批保护。</span>
      <span v-if="opened && !opened.root" class="risk-hint">
        agent 当前以 {{ opened.user }} 运行，终端不会假装拥有 root。
      </span>
    </div>

    <p v-if="connectionIssue" class="connection-issue" :class="{ danger: !!error }" role="status">
      {{ connectionIssue }}
    </p>

    <div class="terminal-workspace">
      <section ref="surface" class="terminal-surface" aria-label="终端工作区">
        <header class="terminal-head">
          <span class="terminal-meta" :title="sessionLine">{{ sessionLine }}</span>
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
      </section>

      <aside class="terminal-side" aria-label="终端侧栏">
        <TerminalSidePanel v-model:tab="sideTab" />
      </aside>
    </div>

    <div
      v-if="sideOpen"
      class="terminal-drawer"
      role="dialog"
      aria-modal="true"
      aria-label="终端侧栏"
      @keydown.esc="sideOpen = false"
    >
      <button
        type="button"
        class="drawer-backdrop"
        aria-label="关闭终端侧栏"
        @click="sideOpen = false"
      />
      <section class="drawer-panel">
        <header class="drawer-head">
          <strong>终端侧栏</strong>
          <UiButton size="small" @click="sideOpen = false">关闭</UiButton>
        </header>
        <div class="drawer-body">
          <TerminalSidePanel v-model:tab="sideTab" />
        </div>
      </section>
    </div>
  </PageShell>
</template>

<style scoped>
.risk-bar {
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  align-items: baseline;
  gap: var(--sp-4) var(--sp-12);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid rgba(var(--warning-6), 0.35);
  border-radius: var(--border-radius-medium);
  background: rgba(var(--warning-6), 0.08);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.risk-bar strong {
  color: rgb(var(--warning-6));
}

.risk-hint {
  flex: 1 1 var(--size-240);
  color: var(--color-text-3);
}

.connection-issue {
  flex: 0 0 auto;
  margin: 0;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.connection-issue.danger {
  color: rgb(var(--danger-6));
}

.terminal-workspace {
  display: flex;
  min-height: 0;
  flex: 1;
  gap: var(--sp-12);
}

.terminal-surface {
  display: flex;
  min-width: 0;
  min-height: 0;
  flex: 1;
  flex-direction: column;
  overflow: hidden;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
}

.terminal-surface:fullscreen {
  width: 100vw;
  height: 100vh;
  border: 0;
  border-radius: 0;
}

.terminal-head {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8) var(--sp-12);
  padding: var(--sp-8) var(--sp-12);
  border-bottom: 1px solid var(--color-border-2);
}

.terminal-meta {
  min-width: 0;
  overflow: hidden;
  color: var(--color-text-2);
  font-size: var(--fs-body);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.terminal-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.terminal-frame {
  position: relative;
  min-height: 0;
  flex: 1;
  overflow: hidden;
  background: #0b1020;
  cursor: text;
}

.terminal-output {
  height: 100%;
  margin: 0;
  padding: var(--sp-12);
  overflow: auto;
  color: #e6edf3;
  font-family: var(--font-mono);
  font-size: var(--fs-body);
  line-height: 1.45;
  white-space: pre-wrap;
  word-break: break-all;
}

.terminal-keys {
  position: absolute;
  top: 0;
  left: 0;
  width: 1px;
  height: 1px;
  padding: 0;
  border: 0;
  opacity: 0;
  pointer-events: none;
}

.terminal-side {
  width: var(--size-320);
  min-height: 0;
  flex: 0 0 var(--size-320);
  overflow: auto;
  overscroll-behavior: contain;
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.side-jump-group {
  display: none;
}

.terminal-drawer {
  position: fixed;
  inset: 0;
  z-index: var(--z-console);
  display: flex;
  align-items: stretch;
  justify-content: flex-end;
}

.drawer-backdrop {
  position: absolute;
  inset: 0;
  padding: 0;
  border: 0;
  background: rgba(0, 0, 0, 0.35);
  cursor: pointer;
}

.drawer-panel {
  position: relative;
  z-index: var(--z-raised);
  display: flex;
  width: min(380px, 100%);
  height: 100%;
  flex-direction: column;
  border-left: 1px solid var(--color-border-2);
  background: var(--color-bg-1);
  box-shadow: var(--shadow-overlay);
}

.drawer-head {
  display: flex;
  flex: 0 0 auto;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
  padding: var(--sp-12) var(--sp-16);
  border-bottom: 1px solid var(--color-border-2);
}

.drawer-body {
  min-height: 0;
  flex: 1;
  overflow: auto;
  padding: var(--sp-12);
}

@media (max-width: 1100px) {
  .terminal-side {
    display: none;
  }

  .side-jump {
    display: inline-flex;
  }

  .side-jump-group {
    display: inline-flex;
    flex-wrap: wrap;
    gap: var(--sp-8);
  }
}

@media (max-width: 720px) {
  .terminal-head,
  .terminal-actions {
    align-items: flex-start;
  }

  .terminal-actions .hint {
    display: none;
  }

  .side-jump-group {
    width: 100%;
    order: 3;
  }

  .terminal-drawer {
    align-items: flex-end;
  }

  .drawer-panel {
    width: 100%;
    height: 80dvh;
    border-left: 0;
    border-top: 1px solid var(--color-border-2);
    border-radius: var(--border-radius-large) var(--border-radius-large) 0 0;
  }
}
</style>
