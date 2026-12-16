<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ApiError, api, ensureCsrfToken } from '../api'
import { resetPasswordWithToken } from '../api/password'
import { PASSWORD_POLICY_HINT, passwordPolicyError } from '../passwordPolicy'
import { loadModules, loadSession, session } from '../state'
import {
  AuthLayout,
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiInputPassword,
} from '../components/ui'

const router = useRouter()
const route = useRoute()

const form = reactive({ username: '', password: '' })
const stage = ref<'password' | 'code' | 'forgot'>('password')
const challenge = ref('')
const code = ref('')
const error = ref('')
const notice = ref('')
const busy = ref(false)
const forgot = reactive({
  username: '',
  token: '',
  new_password: '',
  confirm: '',
})

async function finishLogin() {
  // The login page's initial guard already loaded an anonymous session, so a
  // plain loadSession() would return the stale "not authenticated" state and
  // bounce the fresh cookie straight back to /login.
  await loadSession(true)
  const next = typeof route.query.next === 'string' ? route.query.next : '/'
  // A forced change is the only page the server will serve while the flag is
  // set; loading modules first would just collect 403s.
  if (session.mustChangePassword) {
    await router.replace({ name: 'change-password', query: { next } })
    return
  }
  // A public bind without 2FA creates a restricted session. The only useful
  // destination is the settings page that can finish the setup; the module
  // registry is closed until then.
  if (session.twoFactorSetupRequired) {
    await router.replace('/settings')
    return
  }
  await loadModules(true)
  router.replace(next.startsWith('/') ? next : '/')
}

async function onPasswordSubmit() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    await ensureCsrfToken()
    const res = await api.login(form.username.trim(), form.password)
    if (res.two_factor_required) {
      if (!res.challenge) throw new Error('服务器没有返回两步验证凭据')
      challenge.value = res.challenge
      code.value = ''
      stage.value = 'code'
      return
    }
    await finishLogin()
  } catch (e) {
    error.value = messageOf(e, 'password')
  } finally {
    busy.value = false
  }
}

async function onCodeSubmit() {
  if (busy.value || !challenge.value) return
  busy.value = true
  error.value = ''
  try {
    await ensureCsrfToken()
    await api.loginSecondFactor(challenge.value, code.value.trim())
    await finishLogin()
  } catch (e) {
    error.value = messageOf(e, 'code')
  } finally {
    busy.value = false
  }
}

function openForgot() {
  forgot.username = form.username.trim()
  forgot.token = ''
  forgot.new_password = ''
  forgot.confirm = ''
  error.value = ''
  notice.value = ''
  stage.value = 'forgot'
}

async function onForgotSubmit() {
  if (busy.value) return
  error.value = ''
  notice.value = ''
  const username = forgot.username.trim()
  const token = forgot.token.trim()
  if (!username || !token || !forgot.new_password) {
    error.value = '请填写用户名、重置令牌和新密码'
    return
  }
  if (forgot.new_password !== forgot.confirm) {
    error.value = '两次输入的新密码不一致'
    return
  }
  const policy = passwordPolicyError(forgot.new_password, username)
  if (policy) {
    error.value = policy
    return
  }
  busy.value = true
  try {
    await ensureCsrfToken()
    await resetPasswordWithToken(username, token, forgot.new_password)
    form.username = username
    form.password = ''
    forgot.token = ''
    forgot.new_password = ''
    forgot.confirm = ''
    stage.value = 'password'
    notice.value = '密码已重置，请使用新密码登录'
  } catch (e) {
    error.value = messageOf(e, 'forgot')
  } finally {
    busy.value = false
  }
}

function messageOf(e: unknown, at: 'password' | 'code' | 'forgot'): string {
  if (e instanceof ApiError) {
    if (at === 'forgot') {
      if (e.code === 'invalid_reset_token') return '用户名、令牌不正确或令牌已失效'
      if (e.code === 'password_policy') return `密码不符合要求：${PASSWORD_POLICY_HINT}`
      if (e.code === 'invalid_args') return '请填写用户名、重置令牌和新密码'
      if (e.code === 'csrf_invalid') return '页面安全令牌已失效，请刷新后重试'
      if (e.status === 429) return '尝试过于频繁，请稍后再试'
      return e.message
    }
    if (e.status === 401) {
      return at === 'password' ? '用户名或密码不正确' : '验证码或恢复码不正确'
    }
    if (e.status === 429) return '尝试过于频繁，请稍后再试'
    if (e.code === 'csrf_invalid') return '页面安全令牌已失效，请刷新后重试'
    if (e.status === 403) return '需要先完成两步验证设置'
  }
  return e instanceof Error ? e.message : '登录失败'
}

function backToPassword() {
  stage.value = 'password'
  challenge.value = ''
  code.value = ''
  forgot.token = ''
  forgot.new_password = ''
  forgot.confirm = ''
  error.value = ''
  notice.value = ''
}
</script>

<template>
  <AuthLayout
    eyebrow="ADMIN CONSOLE"
    :title="
      stage === 'password' ? '登录面板' : stage === 'code' ? '两步验证' : '重置密码'
    "
    :subtitle="
      stage === 'password'
        ? '使用管理员账号进入服务器控制台。'
        : stage === 'code'
          ? '输入验证器中的 6 位码，或使用一次性恢复码。'
          : '输入管理员提供的重置令牌'
    "
  >
    <div v-if="notice" class="form-alert" aria-live="polite">
      <UiAlert type="success">{{ notice }}</UiAlert>
    </div>
    <div v-if="error" class="form-alert" aria-live="polite">
      <UiAlert type="error">{{ error }}</UiAlert>
    </div>

    <UiForm
      v-if="stage === 'password'"
      :model="form"
      layout="vertical"
      @submit="onPasswordSubmit"
    >
      <UiFormItem field="username" label="用户名">
        <UiInput v-model="form.username" placeholder="admin" size="large" autocomplete="username" />
      </UiFormItem>
      <UiFormItem field="password" label="密码">
        <UiInputPassword
          v-model="form.password"
          placeholder="输入密码"
          size="large"
          autocomplete="current-password"
        />
      </UiFormItem>
      <UiButton type="primary" size="large" long html-type="submit" :loading="busy">
        登录
      </UiButton>
      <UiButton type="text" long :disabled="busy" @click="openForgot">忘记密码？</UiButton>
    </UiForm>

    <UiForm
      v-else-if="stage === 'code'"
      :model="{ code }"
      layout="vertical"
      @submit="onCodeSubmit"
    >
      <UiFormItem field="code" label="两步验证">
        <UiInput
          v-model="code"
          placeholder="6 位验证码或恢复码"
          size="large"
          autocomplete="one-time-code"
          autofocus
        />
      </UiFormItem>
      <UiButton type="primary" size="large" long html-type="submit" :loading="busy">
        验证并登录
      </UiButton>
      <UiButton type="text" long :disabled="busy" @click="backToPassword">
        返回重新输入密码
      </UiButton>
    </UiForm>

    <UiForm v-else :model="forgot" layout="vertical" @submit="onForgotSubmit">
      <p class="hint">
        重置令牌由管理员在“用户与密钥”中生成，一次性有效；没有令牌请联系管理员。
        重置成功后，该账号的其他登录会话会下线。
      </p>
      <UiFormItem label="用户名">
        <UiInput
          v-model="forgot.username"
          placeholder="需要重置密码的账号"
          size="large"
          autocomplete="username"
        />
      </UiFormItem>
      <UiFormItem label="重置令牌">
        <UiInput
          v-model="forgot.token"
          placeholder="spr_..."
          size="large"
          autocomplete="one-time-code"
        />
      </UiFormItem>
      <UiFormItem label="新密码">
        <UiInputPassword
          v-model="forgot.new_password"
          :placeholder="PASSWORD_POLICY_HINT"
          size="large"
          autocomplete="new-password"
        />
      </UiFormItem>
      <UiFormItem label="确认新密码">
        <UiInputPassword
          v-model="forgot.confirm"
          placeholder="再次输入新密码"
          size="large"
          autocomplete="new-password"
        />
      </UiFormItem>
      <UiButton type="primary" size="large" long html-type="submit" :loading="busy">
        重置密码
      </UiButton>
      <UiButton type="text" long :disabled="busy" @click="backToPassword">返回登录</UiButton>
    </UiForm>

    <template #footer>
      登录状态使用 HttpOnly Cookie；连续失败会触发登录限流。
    </template>
  </AuthLayout>
</template>

<style scoped>
.form-alert {
  margin-bottom: var(--sp-16);
}

.hint {
  margin: 0 0 var(--sp-12);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.6;
}
</style>
