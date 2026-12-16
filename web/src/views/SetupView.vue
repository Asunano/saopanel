<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ApiError, api, ensureCsrfToken } from '../api'
import { loadModules, loadSession } from '../state'
import {
  AuthLayout,
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiInputPassword,
} from '../components/ui'

// First-run wizard (01 §3.0): username + password, nothing else. No "what do
// you want to use this for", no templates.
const router = useRouter()

const form = reactive({ username: 'admin', password: '', confirm: '' })
const error = ref('')
const busy = ref(false)

async function onSubmit() {
  if (busy.value) return
  if (form.password !== form.confirm) {
    error.value = '两次输入的密码不一致'
    return
  }
  busy.value = true
  error.value = ''
  try {
    await ensureCsrfToken()
    await api.setup(form.username.trim(), form.password)
    // force: the bootstrap session is already loaded and still says
    // setup_required; a plain loadSession() would keep that stale state and the
    // router guard would send the new administrator straight back here.
    await loadSession(true)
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
  <AuthLayout
    eyebrow="FIRST RUN"
    title="设置管理员账号"
    subtitle="这是面板的第一次启动。创建账号后即可接管当前服务器。"
  >
    <div v-if="error" class="form-alert" aria-live="polite">
      <UiAlert type="error">{{ error }}</UiAlert>
    </div>

    <UiForm :model="form" layout="vertical" @submit="onSubmit">
      <UiFormItem field="username" label="用户名">
        <UiInput v-model="form.username" placeholder="admin" size="large" autocomplete="username" />
      </UiFormItem>
      <UiFormItem field="password" label="密码">
        <UiInputPassword
          v-model="form.password"
          placeholder="至少 8 位"
          size="large"
          autocomplete="new-password"
        />
      </UiFormItem>
      <UiFormItem field="confirm" label="确认密码">
        <UiInputPassword
          v-model="form.confirm"
          placeholder="再输入一次"
          size="large"
          autocomplete="new-password"
        />
      </UiFormItem>
      <UiButton type="primary" size="large" long html-type="submit" :loading="busy">
        创建并进入面板
      </UiButton>
    </UiForm>

    <template #footer>
      密码使用 argon2id 存储；登录后可在设置里开启两步验证。
    </template>
  </AuthLayout>
</template>
