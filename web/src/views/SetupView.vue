<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { NAlert, NButton, NInput } from 'naive-ui'
import { ApiError, api } from '../api'
import { loadModules, loadSession } from '../state'

// First-run wizard (01 §3.0): username + password, nothing else. No "what do
// you want to use this for", no templates.
const router = useRouter()

const username = ref('admin')
const password = ref('')
const confirm = ref('')
const error = ref('')
const busy = ref(false)

async function submit() {
  if (busy.value) return
  if (password.value !== confirm.value) {
    error.value = '两次输入的密码不一致'
    return
  }
  busy.value = true
  error.value = ''
  try {
    await api.setup(username.value.trim(), password.value)
    await loadSession()
    await loadModules(true)
    router.replace('/')
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : '创建失败'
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
      <p class="auth-sub">首次使用，设置管理员账号</p>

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
            placeholder="至少 8 位"
            autocomplete="new-password"
            size="large"
          />
        </label>
        <label class="field">
          <span>确认密码</span>
          <NInput
            v-model:value="confirm"
            type="password"
            show-password-on="click"
            placeholder="再输入一次"
            autocomplete="new-password"
            size="large"
            @keyup.enter="submit"
          />
        </label>
        <NButton type="primary" size="large" block :loading="busy" attr-type="submit">创建并进入面板</NButton>
      </form>
      <p class="auth-hint">密码使用 argon2id 存储；登录后可在设置里开启两步验证。</p>
    </div>
  </div>
</template>
