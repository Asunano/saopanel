<script setup lang="ts">
// Server roster and the two empty audit panels. This lives in its own component
// so the same content can be the desktop sidebar or a phone/tablet drawer
// without duplicating markup.
import { EmptyState, UiPageTabs, UiTag, statusColor } from '../../../components/ui'
import { nodeList, nodeState } from '../../../composables/useNodeContext'

defineProps<{ tab: string }>()
const emit = defineEmits<{ (e: 'update:tab', key: string): void }>()

const tabs = [
  { key: 'servers', title: '服务器' },
  { key: 'commands', title: '命令' },
  { key: 'audit', title: '审计' },
]
</script>

<template>
  <UiPageTabs
    :active-key="tab"
    :items="tabs"
    aria-label="终端侧栏"
    class="side-tabs"
    @update:active-key="emit('update:tab', $event)"
  >
    <template #tab-servers>
      <p class="side-hint">
        顶部“连接目标”可选择本机 root shell、任一 agent 节点或外部 SSH 目标；这里展示当前接入的节点状态。
      </p>
      <p v-if="nodeState.error && nodeList.length" class="side-error">{{ nodeState.error }}</p>
      <ul v-if="nodeList.length" class="server-list">
        <li v-for="node in nodeList" :key="node.id" class="server-row">
          <div class="server-id">
            <strong>{{ node.name || node.id }}</strong>
            <span class="mono">{{ node.id }}</span>
          </div>
          <UiTag size="small" :color="statusColor(node.status === 'online' ? 'success' : 'neutral')">
            {{ node.status === 'online' ? '在线' : '离线' }}
          </UiTag>
        </li>
      </ul>
      <EmptyState
        v-else-if="nodeState.error"
        kind="error"
        title="读取节点状态失败"
        :reason="nodeState.error"
        next="确认节点连接后刷新页面重试。"
      />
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
</template>

<style scoped>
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
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
