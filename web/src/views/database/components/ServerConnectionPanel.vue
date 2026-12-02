<script setup lang="ts">
// Read-only connection facts. Passwords and DSNs are not rendered: the panel
// stores them for its own operations and never returns them to the browser.
import { computed } from 'vue'
import { UiAlert, UiButton, UiDescriptions, toast } from '../../../components/ui'
import type { DatabaseServer } from '../../../api/database'

const props = defineProps<{ server: DatabaseServer }>()

const modeLabel: Record<string, string> = {
  managed: '面板托管',
  adopted: '宿主接管',
  readonly: '只读',
}

const facts = computed(() => [
  { label: '服务器 ID', value: props.server.id },
  { label: '引擎', value: props.server.engine },
  { label: '版本', value: props.server.version || '未报告' },
  { label: '监听地址', value: props.server.listen || '未报告' },
  {
    label: '认证方式',
    value: props.server.auth_mode === 'socket' ? '本机 socket' : '管理凭据',
  },
  { label: '管理方式', value: modeLabel[props.server.management_mode] ?? props.server.management_mode },
  { label: '节点', value: props.server.node_id || '—' },
  { label: '应用', value: props.server.app_id || '—' },
  { label: '能力', value: props.server.capabilities.join('、') || '未报告' },
  { label: '最近连通', value: props.server.last_ok_at || '尚未记录' },
])

async function copyListen() {
  if (!props.server.listen) return
  try {
    await navigator.clipboard.writeText(props.server.listen)
    toast.success('监听地址已复制')
  } catch {
    toast.error('浏览器不允许写剪贴板')
  }
}
</script>

<template>
  <div class="connection">
    <UiAlert type="info" title="凭据不出面板">
      管理密码与 DSN 只保存在服务端；这里只显示应用连接需要的引擎、地址和认证方式。
    </UiAlert>
    <UiDescriptions :data="facts" :column="1" />
    <div class="actions">
      <UiButton size="small" :disabled="!server.listen" @click="copyListen">复制监听地址</UiButton>
      <span class="hint">
        应用应使用自己的业务账号连接；面板账号只用于建库、授权和备份。
      </span>
    </div>
  </div>
</template>

<style scoped>
.connection {
  display: flex;
  height: 100%;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-12);
  overflow: auto;
}

.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
