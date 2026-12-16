<script setup lang="ts">
// Forced password change. While must_change_password is set, the server rejects
// every API except session/logout/self password change, so this page is the only
// useful destination after login.
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { clearSession, loadModules, loadSession, session } from '../state'
import { AuthLayout, UiAlert, UiButton } from '../components/ui'
import ChangePasswordForm from './settings/components/ChangePasswordForm.vue'

const route = useRoute()
const router = useRouter()
const error = ref('')
const leaving = ref(false)
const forced = computed(() => session.mustChangePassword)
const account = computed(() => session.user?.username ?? '')

function nextPath(): string {
  const next = typeof route.query.next === 'string' ? route.query.next : '/'
  return next.startsWith('/') ? next : '/'
}

async function proceed() {
  if (leaving.value) return
  leaving.value = true
  error.value = ''
  try {
    await loadSession(true)
    if (!session.authenticated) {
      await router.replace({ name: 'login', query: { next: nextPath() } })
      return
    }
    if (session.mustChangePassword) {
      error.value = '密码已修改，但服务器仍要求修改密码。请重新登录后再试。'
      return
    }
    // A restricted public-bind session still has to finish 2FA setup; the
    // module registry is closed until then.
    if (session.twoFactorSetupRequired) {
      await router.replace('/settings')
      return
    }
    await loadModules(true)
    await router.replace(nextPath())
  } catch (e) {
    error.value = e instanceof Error ? e.message : '无法继续，请重新登录'
  } finally {
    leaving.value = false
  }
}

async function goHome() {
  await router.replace(nextPath())
}

async function logout() {
  if (leaving.value) return
  leaving.value = true
  try {
    await api.logout()
  } catch {
    // The local session is cleared even if the server call fails; the cookie is
    // HttpOnly and the next navigation will confirm the real state.
  } finally {
    clearSession()
    await router.replace({ name: 'login' })
    leaving.value = false
  }
}
</script>

<template>
  <AuthLayout
    eyebrow="ACCOUNT SECURITY"
    title="修改密码"
    :subtitle="
      forced
        ? '管理员要求你在继续使用面板前设置新密码。'
        : '修改当前账号的登录密码。'
    "
  >
    <div class="auth-stack">
      <UiAlert v-if="forced" type="warning" title="需要先修改密码">
        当前会话只能修改密码或退出登录；完成后才能访问其他页面。
      </UiAlert>
      <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
      <ChangePasswordForm
        :username="account"
        :forced="forced"
        @changed="proceed"
        @done="proceed"
        @cancel="goHome"
      />
    </div>
    <template #footer>
      <UiButton type="text" long :loading="leaving" @click="logout">退出登录</UiButton>
    </template>
  </AuthLayout>
</template>

<style scoped>
.auth-stack {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}
</style>
