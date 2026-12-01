<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  EmptyState,
  PageHeader,
  PageShell,
  StatusTag,
  UiButton,
  UiPageTabs,
  type StatusTone,
} from '../../components/ui'
import { nodeList, nodeState } from '../../composables/useNodeContext'
import { useTerminalSession } from './session'

const {
  status, error, notice, output, opened, outputEl, inputEl,
  statusText, sessionLine, atLogin,
  connect, disconnect, sendResize, onKeydown, onPaste,
  onCompositionStart, onCompositionEnd, focusTerminal, clearOutput,
} = useTerminalSession()

const surface = ref<HTMLElement | null>(null)
const sideTab = ref('servers')
const sideTabs = [
  { key: 'servers', title: '服务器' },
  { key: 'commands', title: '命令' },
  { key: 'audit', title: '审计' },
]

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
        <UiPageTabs
          v-model:active-key="sideTab"
          :items="sideTabs"
          aria-label="终端侧栏"
          class="side-tabs"
        >
          <template #tab-servers>
            <p class="side-hint">
              终端由后端选择最近活跃的在线节点打开；这里只展示当前接入的节点状态。
            </p>
            <p v-if="nodeState.error" class="side-error">{{ nodeState.error }}</p>
            <ul v-if="nodeList.length" class="server-list">
              <li v-for="node in nodeList" :key="node.id" class="server-row">
                <div class="server-id">
                  <strong>{{ node.name || node.id }}</strong>
                  <span class="mono">{{ node.id }}</span>
                </div>
                <StatusTag
                  :tone="node.status === 'online' ? 'success' : 'neutral'"
                  :text="node.status === 'online' ? '在线' : '离线'"
                  dot
                />
              </li>
            </ul>
            <EmptyState
              v-else
              title="暂无接入节点"
              reason="面板还没有收到节点 agent 的注册信息。"
              next="接入节点后刷新页面，服务器状态会显示在这里。"
            />
          </template>

          <template #tab-commands>
            <EmptyState
              title="暂无常用命令"
              reason="当前版本没有命令库数据接口。"
              next="直接点击终端输入命令；这里不会显示预设的假命令。"
            />
          </template>

          <template #tab-audit>
            <EmptyState
              title="暂无终端审计列表"
              reason="终端打开与关闭会写入面板审计，但当前模块没有提供本页审计查询接口。"
              next="需要追溯时请在日志模块查看审计记录。"
            />
          </template>
        </UiPageTabs>
      </aside>
    </div>
  </PageShell>
</template>

<style scoped>
.risk-bar {
  display: flex;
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
  flex: 1 1 240px;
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
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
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
  width: 320px;
  min-height: 0;
  flex: 0 0 320px;
  overflow: auto;
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
}

.side-tabs {
  gap: var(--sp-8);
}

.side-hint,
.side-error {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.side-error {
  color: rgb(var(--danger-6));
}

.server-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: 0;
  padding: 0;
  list-style: none;
}

.server-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
  padding: var(--sp-8);
  border-radius: var(--border-radius-small);
  background: var(--color-fill-1);
}

.server-id {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.server-id strong {
  overflow: hidden;
  font-size: var(--fs-body);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.mono {
  overflow: hidden;
  color: var(--color-text-3);
  font-family: var(--font-family-code);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 1100px) {
  .terminal-side {
    display: none;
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
}
</style>
