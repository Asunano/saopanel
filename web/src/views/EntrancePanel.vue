<script setup lang="ts">
import { computed, reactive, ref, onMounted } from 'vue'
import { api, type EntranceInfo } from '../api'
import {
  FormPage,
  UiAlert,
  UiButton,
  UiFormItem,
  UiInput,
  UiPopconfirm,
  UiSelect,
  UiSwitch,
  UiTag,
  toast,
} from '../components/ui'

// Entrance settings (06 §3.2.1). The path is read-only on purpose: it has one
// way to change (reset), and that call is the only thing that bumps the epoch
// and invalidates every gate cookie ever issued.

const info = ref<EntranceInfo | null>(null)
const loading = ref(true)
const saving = ref(false)
const error = ref('')

const form = reactive({ enabled: true, gate_ttl: '1d' })

const ttlOptions = [
  { label: '1 小时', value: '1h' },
  { label: '24 小时（默认）', value: '1d' },
  { label: '7 天', value: '7d' },
  { label: '30 天', value: '30d' },
]

const entranceURL = computed(() => (info.value ? `${location.origin}/${info.value.path}` : ''))

function reason(e: unknown, fallback: string): string {
  return e instanceof Error ? e.message : fallback
}

async function load() {
  try {
    info.value = await api.entrance()
    form.enabled = info.value.enabled
    form.gate_ttl = info.value.gate_ttl
    error.value = ''
  } catch (e) {
    error.value = reason(e, '读取失败')
  } finally {
    loading.value = false
  }
}

async function save() {
  saving.value = true
  try {
    info.value = await api.updateEntrance({ enabled: form.enabled, gate_ttl: form.gate_ttl })
    toast.success('入口设置已保存')
  } catch (e) {
    toast.error(reason(e, '保存失败'))
    await load()
  } finally {
    saving.value = false
  }
}

async function reset() {
  saving.value = true
  try {
    info.value = await api.resetEntrance()
    toast.success('入口已重置，旧地址立即失效')
    // The response already carried a cookie for the new epoch, so a reload
    // keeps this browser inside while every other device has to find the new
    // door.
    window.setTimeout(() => location.reload(), 1200)
  } catch (e) {
    toast.error(reason(e, '重置失败'))
  } finally {
    saving.value = false
  }
}

async function copy() {
  try {
    await navigator.clipboard.writeText(entranceURL.value)
    toast.success('已复制')
  } catch {
    toast.warning('浏览器不允许自动复制，请手动选中')
  }
}

onMounted(load)
</script>

<template>
  <FormPage
    title="入口门禁"
    description="面板监听随机高位端口，入口路径只用于第一次访问：登录后所有页面与 API 都在根路径。"
    :error="error"
    :model="form"
    :loading="loading"
    :disabled="saving"
  >
    <template #extra>
      <UiTag v-if="info" :color="info.enabled ? 'green' : 'orange'" size="small">
        {{ info.enabled ? '已开启' : '已关闭' }}
      </UiTag>
    </template>

    <UiFormItem
      label="启停"
      extra="关闭后根路径直接可访问，原入口返回 404；开启后必须先走入口路径。"
    >
      <UiSwitch v-model="form.enabled" />
    </UiFormItem>

    <UiFormItem label="入口地址">
      <div class="row">
        <UiInput :model-value="entranceURL" readonly />
        <UiButton :disabled="!info?.path" @click="copy">复制</UiButton>
      </div>
    </UiFormItem>

    <UiFormItem label="门禁有效期" extra="只影响新下发的 Cookie，已通过门禁的浏览器不受影响。">
      <UiSelect v-model="form.gate_ttl" :options="ttlOptions" />
    </UiFormItem>

    <UiFormItem label="路径代数">
      <span class="mono">path_epoch = {{ info?.path_epoch ?? 0 }}</span>
    </UiFormItem>

    <UiFormItem label="说明">
      <p class="hint">
        入口路径只挡机会型扫描，<strong>不是认证</strong>。密码、登录限流与两步验证一个都不能少。
      </p>
    </UiFormItem>

    <UiAlert v-if="info && !info.enabled" type="warning" :title="'门禁已关闭：/ 直接可用'">
      这适合内网或已经有反向代理的场景；公网直连不建议长期关闭。
    </UiAlert>

    <template #actions>
      <UiPopconfirm
        content="旧入口立即失效，所有设备需要重新访问新地址（已登录的会话保留）。确定重置？"
        @ok="reset"
      >
        <UiButton status="warning" :disabled="loading || saving || !info?.enabled">
          生成新入口
        </UiButton>
      </UiPopconfirm>
      <UiButton type="primary" :loading="saving" @click="save">保存</UiButton>
    </template>
  </FormPage>
</template>
