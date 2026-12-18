<script setup lang="ts">
// SSH hardening is a two-step write: preview against the agent, then type the
// agent-reported hostname to apply. Any form edit drops the old plan and
// phrase; a successful apply stays locked until a fresh preview.
import { computed, onMounted, reactive, ref, watch } from 'vue'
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
  UiForm,
  UiFormItem,
  UiInput,
  UiModal,
  UiSwitch,
  reportError,
  toast,
} from '../../../components/ui'
import {
  hardenApplyReady,
  hardenInputOf,
  hardenPlanRows,
  hardenRules,
  sameHardenInput,
  type SSHHardeningForm,
} from '../sshHardenFlow'

const props = defineProps<{ ssh: SSHAudit }>()
const emit = defineEmits<{ (e: 'applied'): void }>()

const nodes = ref<NodeView[]>([])
const nodesLoading = ref(true)
const nodesError = ref('')
const open = ref(false)
const busy = ref(false)
const error = ref('')
const plan = ref<SSHHardenResult | null>(null)
const previewed = ref<SSHHardenInput | null>(null)
const applied = ref(false)
const formRef = ref<InstanceType<typeof UiForm> | null>(null)
const form = reactive<SSHHardeningForm>({
  port: 22,
  disable_root: true,
  disable_password: true,
  admin_user: '',
  confirm: '',
})
const rules = hardenRules(form, () => plan.value?.hostname ?? '')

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
const input = (): SSHHardenInput => hardenInputOf(form)
const canApply = computed(() =>
  hardenApplyReady(plan.value, previewed.value, input(), form.confirm, busy.value, applied.value),
)
const planRows = computed(() => (plan.value ? hardenPlanRows(plan.value, formatTime) : []))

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
  // Clear old state first so the field watcher sees nothing to invalidate.
  plan.value = null
  previewed.value = null
  applied.value = false
  error.value = ''
  const ports = props.ssh.available ? props.ssh.settings.ports : []
  form.port = ports[0] ?? 22
  form.disable_root = props.ssh.settings.permit_root_login !== 'no'
  form.disable_password = props.ssh.settings.password_authentication !== 'no'
  form.admin_user = ''
  form.confirm = ''
  void formRef.value?.clearValidate()
}

function invalidatePreview() {
  plan.value = null
  previewed.value = null
  applied.value = false
  form.confirm = ''
}

watch(
  () => [form.port, form.disable_root, form.disable_password, form.admin_user],
  () => {
    if (!plan.value && !previewed.value && !applied.value) return
    invalidatePreview()
    error.value = '表单已修改，请重新预演后再应用'
  },
)

async function show() {
  defaults()
  open.value = true
  await loadNodes()
}

async function preview() {
  if (busy.value) return
  if (await formRef.value?.validateField(['port', 'admin_user'])) return
  busy.value = true
  error.value = ''
  applied.value = false
  plan.value = null
  previewed.value = null
  try {
    const snapshot = input()
    const result = await hardenSSH(snapshot, true)
    if (!sameHardenInput(input(), snapshot)) {
      error.value = '表单在预演期间已修改，请重新预演'
      return
    }
    plan.value = result
    previewed.value = snapshot
    form.confirm = ''
    void formRef.value?.clearValidate('confirm')
  } catch (e) {
    plan.value = null
    previewed.value = null
    error.value = reportError(e, 'SSH 加固预演失败')
  } finally {
    busy.value = false
  }
}

function confirmEnter() {
  if (canApply.value) void apply()
  else void formRef.value?.validateField('confirm')
}

async function apply() {
  if (!canApply.value || !previewed.value) return
  if (await formRef.value?.validateField('confirm')) return
  busy.value = true
  error.value = ''
  try {
    // Send the exact previewed snapshot, never whatever the form holds now.
    const result = await hardenSSH({ ...previewed.value, confirm: form.confirm.trim() }, false)
    plan.value = result
    applied.value = true
    previewed.value = null
    form.confirm = ''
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

    <UiModal :visible="open" title="SSH 加固" :width="760" :busy="busy" @cancel="close">
      <UiForm ref="formRef" :model="form" :rules="rules" layout="vertical" @submit.prevent>
        <div class="form">
          <div class="grid">
            <UiFormItem field="port" label="SSH 新端口" required>
              <UiInput v-model.number="form.port" type="number" :input-attrs="{ min: 1, max: 65535 }" />
              <p class="hint">保持当前端口可只加固认证；改端口会保留旧端口 24h。</p>
            </UiFormItem>
            <UiFormItem
              field="admin_user"
              label="已有公钥的管理用户"
              :required="form.disable_root || form.disable_password"
            >
              <UiInput v-model="form.admin_user" placeholder="例如 deploy，不能是 root" autocomplete="off" />
              <p class="hint">只读检查该用户的 authorized_keys；不会创建或修改密钥。</p>
            </UiFormItem>
          </div>
          <div class="switches">
            <div class="switch-row">
              <UiSwitch v-model="form.disable_root" aria-label="禁用 root 直接登录（PermitRootLogin no）" />
              <span>禁用 root 直接登录（PermitRootLogin no）</span>
            </div>
            <div class="switch-row">
              <UiSwitch v-model="form.disable_password" aria-label="禁用密码/键盘交互登录（只保留公钥）" />
              <span>禁用密码/键盘交互登录（只保留公钥）</span>
            </div>
          </div>
          <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
          <UiAlert v-if="ssh.available === false && ssh.reason" type="info">
            面板侧 SSH 审计不可用：{{ ssh.reason }}。以 agent 预演结果为准。
          </UiAlert>

          <template v-if="plan">
            <UiDescriptions :data="planRows" :column="{ xs: 1, sm: 2, md: 2, lg: 2, xl: 2, xxl: 2 }" />
            <UiAlert v-if="(form.disable_root || form.disable_password) && plan.public_key.valid" type="success">
              已找到 {{ plan.public_key.keys }} 把可用公钥：{{ plan.public_key.path }}
            </UiAlert>
            <UiAlert
              v-else-if="form.disable_root || form.disable_password"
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
            <UiAlert v-if="applied" type="info" title="加固已应用（结果与后续）">
              备份目录：<span class="mono">{{ plan.backup_dir || '—' }}</span>。
              旧端口到期前保持当前会话，并在新端口验证公钥登录。如需再次应用，请先重新预演。
            </UiAlert>
            <UiFormItem
              v-if="plan.changed && !applied"
              field="confirm"
              :label="`输入主机名确认：${plan.hostname}`"
              required
            >
              <UiInput
                v-model="form.confirm"
                :placeholder="plan.hostname"
                autocomplete="off"
                @keyup.enter="confirmEnter"
              />
              <p class="hint">只有完全一致时“应用”按钮才会启用；按回车也可确认。</p>
            </UiFormItem>
          </template>
        </div>
      </UiForm>
      <template #footer>
        <div class="actions">
          <UiButton :disabled="busy" @click="close">关闭</UiButton>
          <UiButton :loading="busy" :disabled="busy" @click="preview">预演加固</UiButton>
          <UiButton type="primary" status="danger" :loading="busy" :disabled="!canApply" @click="apply">
            应用加固
          </UiButton>
        </div>
      </template>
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

