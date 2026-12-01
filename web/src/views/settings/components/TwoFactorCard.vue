<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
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
  UiAlert,
  UiButton,
  UiInput,
  UiSkeleton,
  UiTag,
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
const setupCode = ref('')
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
    setupCode.value = ''
    recoveryCodes.value = []
  } catch (e) {
    error.value = messageOf(e)
  } finally {
    beginBusy.value = false
  }
}

async function confirm() {
  if (confirmBusy.value || !setup.value) return
  if (!setupCode.value.trim()) {
    error.value = '请输入验证器显示的 6 位码'
    return
  }
  confirmBusy.value = true
  error.value = ''
  try {
    const res = await confirmTwoFactor(setupCode.value)
    recoveryCodes.value = res.recovery_codes
    setup.value = null
    setupCode.value = ''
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
  <section id="2fa" class="section">
    <div class="section-head">
      <h2 class="section-title">两步验证</h2>
      <UiTag v-if="status" :color="status.enabled ? 'green' : 'orange'">
        {{ status.enabled ? '已启用' : '未启用' }}
      </UiTag>
    </div>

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
      <p class="hint">
        当前账号：<strong>{{ account || '—' }}</strong>。两步验证与恢复码按账号独立保存：
        每个账号启用或关闭只影响自己的登录，不会继承或覆盖其他账号的密钥。
      </p>
      <p class="hint">
        登录时先校验密码，再要求验证器生成的 6 位码。恢复码只用于验证器不可用时，每枚只能使用一次。
      </p>

      <div v-if="status.enabled" class="row">
        <div>
          <div class="state-line">状态：已启用<span v-if="enabledAt">（{{ enabledAt }}）</span></div>
          <div class="hint">剩余恢复码：{{ status.recovery_codes_remaining }} 枚</div>
        </div>
        <div class="row-actions">
          <UiButton @click="regenVisible = true">重新生成恢复码</UiButton>
          <UiButton status="danger" @click="disableVisible = true">关闭两步验证</UiButton>
        </div>
      </div>

      <div v-else class="row">
        <div>
          <div class="state-line">状态：未启用</div>
          <div class="hint">本账号尚未启用；公网部署建议立即启用，启用后多一道验证。</div>
        </div>
        <UiButton type="primary" :loading="beginBusy" @click="beginSetup">
          {{ status.pending ? '重新开始设置' : '启用两步验证' }}
        </UiButton>
      </div>

      <div v-if="setup" class="setup">
        <p class="hint">
          在验证器 App 中手动添加以下 secret，或导入 otpauth URI。secret 只在这里显示。
        </p>
        <div class="copy-row">
          <UiInput :model-value="setup.secret" readonly class="copy-input" />
          <UiButton @click="copy(setup.secret, 'secret')">复制 secret</UiButton>
        </div>
        <div class="copy-row">
          <UiInput :model-value="setup.otpauth_uri" readonly class="copy-input" />
          <UiButton @click="copy(setup.otpauth_uri, 'URI')">复制 URI</UiButton>
        </div>
        <p class="hint">账号：{{ setup.account }} · 算法：SHA1 / 6 位 / 30 秒</p>
        <div class="copy-row">
          <UiInput
            v-model="setupCode"
            placeholder="输入验证器当前显示的 6 位码"
            autocomplete="one-time-code"
            class="copy-input"
          />
          <UiButton type="primary" :loading="confirmBusy" @click="confirm">确认启用</UiButton>
        </div>
      </div>

      <UiAlert v-if="recoveryCodes.length" type="warning" title="恢复码只显示这一次">
        <p class="hint">请立即保存到离线位置。离开或刷新后无法再次查看明文。</p>
        <div class="codes">
          <code v-for="code in recoveryCodes" :key="code">{{ code }}</code>
        </div>
        <template #action>
          <UiButton size="small" @click="clearRecovery">我已保存</UiButton>
        </template>
      </UiAlert>
    </template>

    <TwoFactorDisableDialog
      v-model:visible="disableVisible"
      @disabled="afterDisabled"
    />
    <RecoveryCodesDialog
      v-model:visible="regenVisible"
      @regenerated="load"
    />
  </section>
</template>

<style scoped>
.section {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: 8px;
  background: var(--color-bg-2);
}

.section-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.section-title {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-12);
}

.row-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
}

.state-line {
  font-weight: 600;
}

.setup {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: 8px;
  background: var(--color-bg-1);
}

.copy-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.copy-input {
  flex: 1;
  min-width: 240px;
}

.codes {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(140px, 1fr));
  gap: var(--sp-8);
  margin-top: var(--sp-8);
}

.codes code {
  padding: var(--sp-4) var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: 4px;
  background: var(--color-fill-1);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}
</style>
