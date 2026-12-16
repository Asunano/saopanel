<script setup lang="ts">
// SSH hardening is a two-step write: preview against the agent, then type the
// agent-reported hostname to apply. The dialog never asks for keys or passwords.
import { computed, onMounted, ref } from 'vue'
import { api, type NodeView } from '../../../api'
import {
  hardenSSH,
  type SSHAudit,
  type SSHHardenInput,
  type SSHHardenResult,
} from '../../../api/security'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiDescriptions,
  UiInput,
  UiModal,
  UiSwitch,
  reportError,
  toast,
} from '../../../components/ui'

const props = defineProps<{ ssh: SSHAudit }>()
const emit = defineEmits<{ (e: 'applied'): void }>()

const nodes = ref<NodeView[]>([])
const nodesLoading = ref(true)
const nodesError = ref('')
const open = ref(false)
const busy = ref(false)
const error = ref('')
const plan = ref<SSHHardenResult | null>(null)
const applied = ref(false)
const port = ref(22)
const disableRoot = ref(true)
const disablePassword = ref(true)
const adminUser = ref('')
const confirm = ref('')

const onlineNodes = computed(() => nodes.value.filter((node) => node.status === 'online'))
const currentPorts = computed(() => (props.ssh.available ? props.ssh.settings.ports : []))
const gateReason = computed(() => {
  if (!props.ssh.available) {
    return props.ssh.reason || '当前主机没有可审计的 sshd 配置（容器模式不可用）。'
  }
  if (nodesLoading.value) return '正在读取 agent 状态…'
  if (nodesError.value) return '无法读取 agent 状态，暂不能执行 SSH 加固。'
  if (onlineNodes.value.length === 0) return '没有在线的 agent；SSH 加固只能由 root agent 执行。'
  return ''
})
const formValid = computed(() => {
  if (port.value < 1 || port.value > 65535) return false
  if (!disableRoot.value && !disablePassword.value) return true
  const user = adminUser.value.trim()
  if (!/^[a-z_][a-z0-9_-]{0,31}$/.test(user)) return false
  return !(disableRoot.value && user === 'root')
})
const confirmMatches = computed(
  () =>
    !!plan.value &&
    confirm.value.trim().toLowerCase() === plan.value.hostname.toLowerCase(),
)
const canApply = computed(
  () => !!plan.value && plan.value.changed && confirmMatches.value && !busy.value,
)
const planRows = computed(() => {
  const p = plan.value
  if (!p) return []
  return [
    { label: '主机', value: p.hostname },
    { label: 'Agent 节点', value: p.node_id || '—' },
    { label: 'SSH 单元', value: p.unit || '—' },
    { label: '当前端口', value: p.current_ports.join(', ') || '—' },
    { label: '目标端口', value: p.target_ports.join(', ') || '—' },
    { label: '计划变更', value: p.changed ? 'changed: true' : 'changed: false' },
    {
      label: '旧端口保护',
      value: p.escape_ports.length
        ? `${p.escape_ports.join(', ')} · 至 ${formatTime(p.escape_until)}`
        : '无需保留',
    },
    {
      label: '公钥检查',
      value: p.public_key.found
        ? `found: true · valid: ${p.public_key.valid} · ${p.public_key.user || '—'} · ${p.public_key.keys} 把`
        : 'found: false',
    },
    { label: '配置', value: p.config_path || '—' },
  ]
})

function formatTime(value?: string) {
  if (!value) return '—'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString('zh-CN', { hour12: false })
}

async function loadNodes() {
  nodesLoading.value = true
  try {
    nodes.value = (await api.nodes()).nodes
    nodesError.value = ''
  } catch (e) {
    nodes.value = []
    nodesError.value = reportError(e, '读取 agent 状态失败')
  } finally {
    nodesLoading.value = false
  }
}

function defaults() {
  const ports = props.ssh.available ? props.ssh.settings.ports : []
  port.value = ports[0] ?? 22
  disableRoot.value = props.ssh.settings.permit_root_login !== 'no'
  disablePassword.value = props.ssh.settings.password_authentication !== 'no'
  adminUser.value = ''
  confirm.value = ''
  plan.value = null
  applied.value = false
  error.value = ''
}

async function show() {
  defaults()
  open.value = true
  await loadNodes()
}

function input(): SSHHardenInput {
  return {
    port: Number(port.value),
    disable_root: disableRoot.value,
    disable_password: disablePassword.value,
    admin_user: adminUser.value.trim(),
  }
}

async function preview() {
  if (!formValid.value || busy.value) return
  busy.value = true
  error.value = ''
  applied.value = false
  try {
    plan.value = await hardenSSH(input(), true)
    confirm.value = ''
  } catch (e) {
    plan.value = null
    error.value = reportError(e, 'SSH 加固预演失败')
  } finally {
    busy.value = false
  }
}

async function apply() {
  if (!canApply.value) return
  busy.value = true
  error.value = ''
  try {
    plan.value = await hardenSSH({ ...input(), confirm: confirm.value.trim() }, false)
    applied.value = true
    toast.success('SSH 加固已应用；旧端口会在 24 小时后自动关闭')
    emit('applied')
  } catch (e) {
    error.value = reportError(e, 'SSH 加固应用失败')
  } finally {
    busy.value = false
  }
}

function close() {
  if (!busy.value) open.value = false
}

onMounted(loadNodes)
</script>

<template>
  <UiCard title="SSH 加固">
    <div class="toolbar">
      <div>
        <p class="hint">
          由 root agent 写入受控配置：备份原文件、`sshd -t` 和 `sshd -T` 校验、reload 失败自动回滚。
          不修改 `authorized_keys`，不接受任意命令或路径。
        </p>
        <p class="hint">
          当前端口：{{ currentPorts.join(', ') || '未知' }}。
          改端口时旧端口会保留 24 小时作为逃生窗口。
        </p>
      </div>
      <UiButton type="primary" :disabled="!!gateReason" @click="show">打开 SSH 加固</UiButton>
    </div>
    <UiAlert v-if="gateReason" type="info">{{ gateReason }}</UiAlert>
    <UiAlert v-else type="warning" title="高风险操作">
      应用前必须先确认已有可用公钥，并保持当前 SSH 会话不关闭。面板不能替代你验证新端口和新密钥。
    </UiAlert>

    <UiModal :visible="open" title="SSH 加固" :width="760" :footer="false" @cancel="close">
      <div class="form">
        <div class="grid">
          <div class="field">
            <label for="ssh-harden-port">SSH 新端口</label>
            <UiInput id="ssh-harden-port" v-model.number="port" type="number" :input-attrs="{ min: 1, max: 65535 }" />
            <span class="hint">保持当前端口可只加固认证；改端口会保留旧端口 24h。</span>
          </div>
          <div class="field">
            <label for="ssh-harden-admin-user">已有公钥的管理用户</label>
            <UiInput id="ssh-harden-admin-user" v-model="adminUser" placeholder="例如 deploy，不能是 root" autocomplete="off" />
            <span class="hint">只读检查该用户的 authorized_keys；不会创建或修改密钥。</span>
          </div>
        </div>
        <div class="switches">
          <label class="switch-row">
            <UiSwitch v-model="disableRoot" />
            <span>禁用 root 直接登录（PermitRootLogin no）</span>
          </label>
          <label class="switch-row">
            <UiSwitch v-model="disablePassword" />
            <span>禁用密码/键盘交互登录（只保留公钥）</span>
          </label>
        </div>
        <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
        <UiAlert v-if="ssh.available === false && ssh.reason" type="info">
          面板侧 SSH 审计不可用：{{ ssh.reason }}。以 agent 预演结果为准。
        </UiAlert>

        <template v-if="plan">
          <UiDescriptions :data="planRows" :column="{ xs: 1, sm: 2, md: 2, lg: 2, xl: 2, xxl: 2 }" />
          <UiAlert v-if="(disableRoot || disablePassword) && plan.public_key.valid" type="success">
            已找到 {{ plan.public_key.keys }} 把可用公钥：{{ plan.public_key.path }}
          </UiAlert>
          <UiAlert
            v-else-if="disableRoot || disablePassword"
            type="warning"
            title="公钥前置条件未满足"
          >
            {{ plan.public_key.reason || '未找到可用公钥' }}
          </UiAlert>
          <UiAlert v-if="plan.escape_ports.length" type="warning" title="旧端口逃生窗口">
            {{ plan.escape_ports.join(', ') }} 将保留至 {{ formatTime(plan.escape_until) }}；
            agent 会在到期后自动移除并 reload。请在此期间验证新端口可登录。
          </UiAlert>
          <UiAlert v-if="!plan.changed" type="info">预演结果显示配置已经是目标状态，无需应用。</UiAlert>
          <UiAlert v-for="warning in plan.warnings || []" :key="warning" type="warning">
            {{ warning }}
          </UiAlert>
          <div v-if="plan.steps.length" class="steps">
            <strong>执行步骤</strong>
            <ol>
              <li v-for="step in plan.steps" :key="step">{{ step }}</li>
            </ol>
          </div>
          <UiAlert v-if="applied" type="success" title="加固已应用">
            备份目录：<span class="mono">{{ plan.backup_dir || '—' }}</span>。
            旧端口到期前保持当前会话，并在新端口验证公钥登录。
          </UiAlert>
          <div v-if="plan.changed && !applied" class="field">
            <label for="ssh-harden-confirm">输入主机名确认：<span class="mono">{{ plan.hostname }}</span></label>
            <UiInput id="ssh-harden-confirm" v-model="confirm" :placeholder="plan.hostname" autocomplete="off" />
            <span class="hint">只有完全一致时“应用”按钮才会启用。</span>
          </div>
        </template>
      </div>
      <div class="actions">
        <UiButton :disabled="busy" @click="close">关闭</UiButton>
        <UiButton :loading="busy" :disabled="!formValid" @click="preview">预演加固</UiButton>
        <UiButton type="primary" status="danger" :loading="busy" :disabled="!canApply" @click="apply">
          应用加固
        </UiButton>
      </div>
    </UiModal>
  </UiCard>
</template>

<style scoped>
.toolbar,
.switches,
.switch-row,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.toolbar {
  justify-content: space-between;
  margin-bottom: var(--sp-12);
}

.form,
.field,
.steps {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.grid {
  display: grid;
  grid-template-columns: 1fr;
  gap: var(--sp-12);
}

.field {
  gap: var(--sp-4);
}

.field label {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.switches {
  flex-direction: column;
  align-items: flex-start;
}

.steps ol {
  margin: 0;
  padding-left: var(--sp-16);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (min-width: 720px) {
  .grid {
    grid-template-columns: 1fr 1fr;
  }
}
</style>

