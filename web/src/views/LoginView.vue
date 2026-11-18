<script setup lang="ts">
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NAlert, NButton, NInput } from 'naive-ui'
import { ApiError, api } from '../api'
import { loadModules, loadSession } from '../state'

const router = useRouter()
const route = useRoute()

const username = ref('')
const password = ref('')
const error = ref('')
const busy = ref(false)

async function submit() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await api.login(username.value.trim(), password.value)
    await loadSession()
    await loadModules(true)
    const next = typeof route.query.next === 'string' ? route.query.next : '/'
    router.replace(next.startsWith('/') ? next : '/')
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) error.value = '用户名或密码不正确'
    else if (e instanceof ApiError && e.status === 429) error.value = '尝试过于频繁，请稍后再试'
    else error.value = e instanceof Error ? e.message : '登录失败'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="auth">
    <div class="auth-card">
      <div class="brand auth-brand">
        <span class="brand-mark">S</span>
        <span class="brand-name">saopanel</span>
      </div>
      <p class="auth-sub">登录到服务器管理面板</p>

      <NAlert v-if="error" type="error" :bordered="false" class="auth-alert">{{ error }}</NAlert>

      <form class="auth-form" @submit.prevent="submit">
        <label class="field">
          <span>用户名</span>
          <NInput v-model:value="username" placeholder="admin" autocomplete="username" size="large" />
        </label>
        <label class="field">
          <span>密码</span>
          <NInput
            v-model:value="password"
            type="password"
            show-password-on="click"
            placeholder="••••••••"
            autocomplete="current-password"
            size="large"
            @keyup.enter="submit"
          />
        </label>
        <NButton type="primary" size="large" block :loading="busy" attr-type="submit">登录</NButton>
      </form>
    </div>
  </div>
</template>
