<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ApiError, api, ensureCsrfToken } from '../api'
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
const stage = ref<'password' | 'code'>('password')
const challenge = ref('')
const code = ref('')
const error = ref('')
const busy = ref(false)

async function finishLogin() {
  // The login page's initial guard already loaded an anonymous session, so a
  // plain loadSession() would return the stale "not authenticated" state and
  // bounce the fresh cookie straight back to /login.
  await loadSession(true)
  await loadModules(true)
  // A public bind without 2FA creates a restricted session. The only useful
  // destination is the settings page that can finish the setup.
  if (session.twoFactorSetupRequired) {
    await router.replace('/settings')
    return
  }
  const next = typeof route.query.next === 'string' ? route.query.next : '/'
  router.replace(next.startsWith('/') ? next : '/')
}

async function onPasswordSubmit() {
  if (busy.value) return
  busy.value = true
  error.value = ''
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

function messageOf(e: unknown, at: 'password' | 'code'): string {
  if (e instanceof ApiError && e.status === 401) {
    return at === 'password' ? '用户名或密码不正确' : '验证码或恢复码不正确'
  }
  if (e instanceof ApiError && e.status === 429) return '尝试过于频繁，请稍后再试'
  if (e instanceof ApiError && e.code === 'csrf_invalid') return '页面安全令牌已失效，请刷新后重试'
  if (e instanceof ApiError && e.status === 403) return '需要先完成两步验证设置'
  return e instanceof Error ? e.message : '登录失败'
}

function backToPassword() {
  stage.value = 'password'
  challenge.value = ''
  code.value = ''
  error.value = ''
}
</script>

<template>
  <AuthLayout
    eyebrow="ADMIN CONSOLE"
    :title="stage === 'password' ? '登录面板' : '两步验证'"
    :subtitle="
      stage === 'password'
        ? '使用管理员账号进入服务器控制台。'
        : '输入验证器中的 6 位码，或使用一次性恢复码。'
    "
  >
    <div v-if="error" class="form-alert" aria-live="polite">
      <UiAlert type="error">{{ error }}</UiAlert>
    </div>

    <UiForm v-if="stage === 'password'" :model="form" layout="vertical" @submit="onPasswordSubmit">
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
    </UiForm>

    <UiForm v-else :model="{ code }" layout="vertical" @submit="onCodeSubmit">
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

    <template #footer>
      登录状态使用 HttpOnly Cookie；连续失败会触发登录限流。
    </template>
  </AuthLayout>
</template>

<style scoped>
.form-alert {
  margin-bottom: var(--sp-16);
}
</style>
