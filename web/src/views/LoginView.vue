<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ApiError, api } from '../api'
import { loadModules, loadSession } from '../state'
import { UiAlert, UiButton, UiCard, UiForm, UiFormItem, UiInput, UiInputPassword } from '../components/ui'

const router = useRouter()
const route = useRoute()

const form = reactive({ username: '', password: '' })
const error = ref('')
const busy = ref(false)

async function onSubmit() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await api.login(form.username.trim(), form.password)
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
    <UiCard class="auth-card">
      <div class="brand">
        <span class="brand-mark">S</span>
        <span class="brand-name">saopanel</span>
      </div>
      <p class="auth-sub">登录到服务器管理面板</p>

      <div v-if="error" class="form-alert"><UiAlert type="error">{{ error }}</UiAlert></div>

      <UiForm :model="form" layout="vertical" @submit="onSubmit">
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
    </UiCard>
  </div>
</template>
