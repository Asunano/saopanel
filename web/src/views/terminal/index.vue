<script setup lang="ts">
import { PageHeader, PageShell, UiAlert, UiButton, UiCard, UiTag } from '../../components/ui'
import { useTerminalSession } from './session'

const {
  status, error, notice, output, opened, outputEl, inputEl,
  statusText, statusColor, sessionLine, atLogin,
  connect, disconnect, sendResize, onKeydown, onPaste,
  onCompositionStart, onCompositionEnd, focusTerminal, clearOutput,
} = useTerminalSession()
</script>

<template>
  <PageShell>
    <PageHeader title="终端" description="通过节点 agent 打开真实 PTY。面板不执行 shell。">
      <template #extra>
        <UiTag :color="statusColor" size="small">{{ statusText }}</UiTag>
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

    <UiAlert v-if="error" type="error" title="终端错误">{{ error }}</UiAlert>
    <UiAlert v-if="notice" type="info" title="会话状态">{{ notice }}</UiAlert>

    <UiAlert type="warning" title="管理员 root shell（高风险）">
      终端直接在节点宿主机上执行命令，拥有 agent 进程的权限。这里的操作不受站点、数据库和备份模块的保护，
      也不会被 AI 审批拦截。请只输入你确认过的命令。
    </UiAlert>
    <UiAlert v-if="opened && !opened.root" type="info" title="当前不是 root">
      agent 以非 root 用户运行，终端降级为 {{ opened.user }}。不会假装拥有 root 权限。
    </UiAlert>

    <UiCard :bordered="false">
      <div class="terminal-head">
        <span class="terminal-meta">{{ sessionLine }}</span>
        <span class="terminal-actions">
          <span class="hint">空闲 10 分钟 / 最长 30 分钟 / 单节点 2 个</span>
          <UiButton size="small" :disabled="!output" @click="clearOutput">清屏</UiButton>
          <UiButton v-if="status === 'connected'" size="small" @click="sendResize">
            适配窗口
          </UiButton>
        </span>
      </div>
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
  </PageShell>
</template>

<style scoped>
.terminal-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-12);
  margin-bottom: var(--sp-12);
}

.terminal-meta {
  color: var(--color-text-2);
  font-size: var(--fs-body);
}

.terminal-actions {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.terminal-frame {
  position: relative;
  height: 520px;
  overflow: hidden;
  border-radius: var(--sp-8);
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

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
