<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref } from 'vue'
import { ApiError } from '../../../api'
import {
  beginTwoFactorSetup,
  confirmTwoFactor,
  getTwoFactorStatus,
  type TwoFactorSetup,
  type TwoFactorStatus,
} from '../../../api/twoFactor'
import { loadSession, session } from '../../../state'
import {
  SettingsRow,
  SettingsSection,
  UiAlert,
  UiButton,
  UiCard,
  UiForm,
  UiFormItem,
  UiInput,
  UiSkeleton,
  UiTag,
  statusColor,
  toast,
} from '../../../components/ui'
import TwoFactorDisableDialog from './TwoFactorDisableDialog.vue'
import RecoveryCodesDialog from './RecoveryCodesDialog.vue'

const status = ref<TwoFactorStatus | null>(null)
const loading = ref(true)
const error = ref('')
const beginBusy = ref(false)
const confirmBusy = ref(false)
const setup = ref<TwoFactorSetup | null>(null)
const setupFormRef = ref<InstanceType<typeof UiForm> | null>(null)
const setupForm = reactive({ code: '' })
const setupRules = {
  code: [
    {
      validator: (_value: unknown, callback: (error?: string) => void) => {
        const code = setupForm.code.trim()
        if (!code) return callback('请输入验证器显示的 6 位码')
        if (!/^\d{6}$/.test(code)) return callback('验证码应为 6 位数字')
        callback(undefined)
      },
    },
  ],
}
const recoveryCodes = ref<string[]>([])
const disableVisible = ref(false)
const regenVisible = ref(false)

const blocked = computed(
  () => session.twoFactorSetupRequired && !status.value?.enabled,
)
const policyWarning = computed(
  () =>
    !!status.value?.required_by_policy &&
    !status.value.enabled &&
    !session.twoFactorSetupRequired,
)
const enabledAt = computed(() => {
  const at = status.value?.enabled_at
  return at ? new Date(at * 1000).toLocaleString() : ''
})
const account = computed(() => session.user?.username ?? '')

async function load() {
  loading.value = true
  try {
    status.value = await getTwoFactorStatus()
    error.value = ''
  } catch (e) {
    status.value = null
    error.value = messageOf(e)
  } finally {
    loading.value = false
  }
}

async function beginSetup() {
  if (beginBusy.value) return
  beginBusy.value = true
  error.value = ''
  try {
    setup.value = await beginTwoFactorSetup()
    setupForm.code = ''
    recoveryCodes.value = []
    void nextTick(() => setupFormRef.value?.clearValidate())
  } catch (e) {
    error.value = messageOf(e)
  } finally {
    beginBusy.value = false
  }
}

async function confirm() {
  if (confirmBusy.value || !setup.value) return
  if (await setupFormRef.value?.validate()) return
  confirmBusy.value = true
  error.value = ''
  try {
    const res = await confirmTwoFactor(setupForm.code.trim())
    recoveryCodes.value = res.recovery_codes
    setup.value = null
    setupForm.code = ''
    await load()
    await loadSession()
    toast.success('两步验证已启用')
  } catch (e) {
    error.value = messageOf(e)
  } finally {
    confirmBusy.value = false
  }
}

async function copy(text: string, label: string) {
  try {
    await navigator.clipboard.writeText(text)
    toast.success(`${label}已复制`)
  } catch {
    toast.error('复制失败，请手动选择文本')
  }
}

function clearRecovery() {
  recoveryCodes.value = []
}

async function afterDisabled() {
  setup.value = null
  recoveryCodes.value = []
  await load()
  // Refresh the server-owned restriction flag immediately: on a public bind
  // the same full session is now blocked from business APIs until 2FA is
  // enabled again.
  try {
    await loadSession()
  } catch {
    // The status card already says "未启用"; the next navigation will retry.
  }
}

function messageOf(e: unknown): string {
  if (e instanceof ApiError && e.status === 422) return '验证码或恢复码不正确'
  if (e instanceof ApiError && e.status === 429) return '尝试过于频繁，请稍后再试'
  return e instanceof Error ? e.message : '请求失败'
}

onMounted(async () => {
  await load()
  if (window.location.hash !== '#2fa') return
  document.getElementById('2fa')?.scrollIntoView({ block: 'start' })
})
</script>

<template>
  <div id="2fa" class="two-factor-stack">
    <SettingsSection
      title="两步验证"
      description="登录时使用验证器 TOTP；恢复码只用于验证器不可用。"
      :show-footer="false"
    >
      <template #header>
        <UiTag v-if="status" size="small" :color="statusColor(status.enabled ? 'success' : 'warning')">
          {{ status.enabled ? '已启用' : '未启用' }}
        </UiTag>
      </template>

      <UiAlert v-if="blocked" type="error" title="必须启用两步验证">
        当前面板监听公网地址。启用本账号的两步验证前，本会话只能访问两步验证设置；其他功能已被限制。
      </UiAlert>
      <UiAlert v-else-if="policyWarning" type="warning" title="公网部署必须启用两步验证">
        本账号新的密码登录会先进入受限会话，直到你完成自己的两步验证设置。
      </UiAlert>

      <UiAlert v-if="error" type="error" title="读取或保存失败">
        {{ error }}
        <template #action>
          <UiButton size="small" @click="load">重试</UiButton>
        </template>
      </UiAlert>

      <UiSkeleton v-else-if="loading" :animation="true" />

      <template v-else-if="status">
        <SettingsRow
          label="当前账号"
          hint="两步验证与恢复码按账号独立保存：每个账号启用或关闭只影响自己的登录，不会继承或覆盖其他账号的密钥。"
        >
          <strong>{{ account || '—' }}</strong>
        </SettingsRow>

        <SettingsRow
          label="验证状态"
          :status="status.enabled ? '已启用' : '未启用'"
          :status-tone="status.enabled ? 'success' : 'warning'"
          :hint="status.enabled ? '恢复码每枚只能使用一次。' : '公网部署建议立即启用，启用后多一道验证。'"
        >
          <template #control>
            <div class="state-line">
              <template v-if="status.enabled">启用时间：{{ enabledAt || '未知' }}</template>
              <template v-else>本账号尚未启用两步验证。</template>
            </div>
            <div v-if="status.enabled" class="hint">
              剩余恢复码：{{ status.recovery_codes_remaining }} 枚
            </div>
            <div v-else>
              <UiButton type="primary" :loading="beginBusy" @click="beginSetup">
                {{ status.pending ? '重新开始设置' : '启用两步验证' }}
              </UiButton>
            </div>
          </template>
          <template v-if="status.enabled" #hint>
            <UiButton size="small" @click="regenVisible = true">重新生成恢复码</UiButton>
          </template>
        </SettingsRow>

        <UiCard v-if="setup">
          <div class="setup">
            <p class="hint">
              在验证器 App 中手动添加以下 secret，或导入 otpauth URI。secret 只在这里显示。
            </p>
            <div class="copy-row">
              <UiInput :model-value="setup.secret" readonly class="copy-input" aria-label="两步验证 secret" />
              <UiButton @click="copy(setup.secret, 'secret')">复制 secret</UiButton>
            </div>
            <div class="copy-row">
              <UiInput :model-value="setup.otpauth_uri" readonly class="copy-input" aria-label="两步验证 otpauth URI" />
              <UiButton @click="copy(setup.otpauth_uri, 'URI')">复制 URI</UiButton>
            </div>
            <p class="hint">账号：{{ setup.account }} · 算法：SHA1 / 6 位 / 30 秒</p>
            <UiForm ref="setupFormRef" :model="setupForm" :rules="setupRules" layout="vertical" @submit.prevent>
              <UiFormItem field="code" label="验证器验证码">
                <div class="copy-row">
                  <UiInput
                    v-model="setupForm.code"
                    placeholder="输入验证器当前显示的 6 位码"
                    autocomplete="one-time-code"
                    class="copy-input"
                    aria-label="验证器当前显示的 6 位码"
                  />
                  <UiButton type="primary" :loading="confirmBusy" @click="confirm">确认启用</UiButton>
                </div>
              </UiFormItem>
            </UiForm>
          </div>
        </UiCard>

        <UiAlert v-if="recoveryCodes.length" type="warning" title="恢复码只显示这一次">
          <p class="hint">请立即保存到离线位置。离开或刷新后无法再次查看明文。</p>
          <div class="codes">
            <UiTag v-for="code in recoveryCodes" :key="code" class="code-chip">{{ code }}</UiTag>
          </div>
          <template #action>
            <UiButton size="small" @click="clearRecovery">我已保存</UiButton>
          </template>
        </UiAlert>
      </template>
    </SettingsSection>

    <SettingsSection
      v-if="status?.enabled"
      title="危险操作"
      description="关闭两步验证会降低账号安全性；需要密码和验证码确认，并额外输入确认词。"
      :show-footer="false"
      header-tone="danger"
    >
      <SettingsRow
        label="关闭两步验证"
        status="降低安全性"
        status-tone="danger"
        hint="关闭后，新登录只需要密码。"
      >
        <template #control>
          <UiButton status="danger" @click="disableVisible = true">关闭两步验证</UiButton>
        </template>
      </SettingsRow>
    </SettingsSection>

    <TwoFactorDisableDialog
      v-model:visible="disableVisible"
      @disabled="afterDisabled"
    />
    <RecoveryCodesDialog
      v-model:visible="regenVisible"
      @regenerated="load"
    />
  </div>
</template>

<style scoped>
.two-factor-stack {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
}

.state-line {
  font-weight: 600;
}

.setup {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.copy-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.copy-input {
  flex: 1;
  min-width: var(--size-240);
}

.codes {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(140px, 1fr));
  gap: var(--sp-8);
  margin-top: var(--sp-8);
}

.code-chip {
  font-family: var(--font-mono);
}
</style>
