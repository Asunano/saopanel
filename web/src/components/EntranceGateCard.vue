<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { api, type EntranceInfo } from '../api'
import { describeApiError } from '../errors'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiForm,
  UiFormItem,
  UiInput,
  UiPopconfirm,
  UiSelect,
  UiSkeleton,
  UiSwitch,
  UiTag,
  toast,
} from './ui'

// Entrance settings are owned here so the security tab can embed the settings
// without wrapping a second PageShell inside the security page.
const info = ref<EntranceInfo | null>(null)
const loading = ref(true)
const saving = ref(false)
const error = ref('')
const emit = defineEmits<{
  (e: 'status', enabled: boolean): void
  (e: 'update:dirty', dirty: boolean): void
}>()

const form = reactive({ enabled: true, gate_ttl: '1d' })
const loaded = reactive({ enabled: true, gate_ttl: '1d' })

const ttlOptions = [
  { label: '1 小时', value: '1h' },
  { label: '24 小时（默认）', value: '1d' },
  { label: '7 天', value: '7d' },
  { label: '30 天', value: '30d' },
]

const entranceURL = computed(() => (info.value ? `${location.origin}/${info.value.path}` : ''))

function reason(e: unknown, fallback: string): string {
  const text = describeApiError(e, fallback)
  // The gate cannot be enabled without a path. Say what to click instead of
  // echoing the API's "entrance path is empty".
  if (text.includes('entrance path is empty')) {
    return '入口路径为空：先点「生成新入口」，再开启门禁。'
  }
  return text
}

async function load() {
  loading.value = true
  try {
    info.value = await api.entrance()
    form.enabled = info.value.enabled
    form.gate_ttl = info.value.gate_ttl
    loaded.enabled = form.enabled
    loaded.gate_ttl = form.gate_ttl
    emit('status', info.value.enabled)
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
    loaded.enabled = form.enabled
    loaded.gate_ttl = form.gate_ttl
    emit('status', info.value.enabled)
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
    emit('status', info.value.enabled)
    toast.success('入口已重置，旧地址立即失效')
    // The response already carried a cookie for the new epoch, so a reload
    // keeps this browser inside while other devices must find the new door.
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

// The settings page registers this flag in its leave guard; the standalone
// page ignores the event.
watch(
  () => form.enabled !== loaded.enabled || form.gate_ttl !== loaded.gate_ttl,
  (dirty) => emit('update:dirty', dirty),
  { immediate: true },
)

onMounted(load)
</script>

<template>
  <UiCard :bordered="false" title="入口门禁">
    <template #extra>
      <UiTag v-if="info" :color="info.enabled ? 'green' : 'orange'" size="small">
        {{ info.enabled ? '已开启' : '已关闭' }}
      </UiTag>
    </template>

    <UiAlert v-if="error" type="error" title="入口设置读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>

    <UiSkeleton v-else-if="loading" :animation="true" />

    <div v-else class="entrance-layout">
      <div class="form-body">
        <UiForm :model="form" layout="vertical" :disabled="saving">
          <UiFormItem
            label="启停"
            :extra="
              info?.path
                ? '关闭后根路径直接可访问，原入口返回 404；开启后必须先走入口路径。'
                : '入口路径为空，暂时无法开启：先点下方「生成新入口」，再打开这个开关。'
            "
          >
            <UiSwitch v-model="form.enabled" />
          </UiFormItem>

          <UiFormItem label="入口地址">
            <div class="row">
              <UiInput class="url-input" :model-value="entranceURL" readonly />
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

          <UiAlert v-if="info && !info.enabled" type="warning" title="门禁已关闭：/ 直接可用">
            这适合内网或已经有反向代理的场景；公网直连不建议长期关闭。
          </UiAlert>
        </UiForm>

        <div class="actions">
          <UiPopconfirm
            content="旧入口立即失效，所有设备需要重新访问新地址（已登录的会话保留）。确定重置？"
            @ok="reset"
          >
            <!-- Reset also works while the gate is off: it is the only way to
                 create the path an already-off gate needs before it can be
                 turned on. -->
            <UiButton status="warning" :disabled="saving || !info">生成新入口</UiButton>
          </UiPopconfirm>
          <UiButton type="primary" :loading="saving" @click="save">保存</UiButton>
        </div>
      </div>

      <aside class="entrance-aside" aria-label="入口状态摘要">
        <div class="aside-head">
          <span class="aside-title">当前入口</span>
          <UiTag :color="info?.enabled ? 'green' : 'orange'" size="small">
            {{ info?.enabled ? '已开启' : '已关闭' }}
          </UiTag>
        </div>
        <dl class="aside-list">
          <div>
            <dt>门禁有效期</dt>
            <dd>{{ ttlOptions.find((option) => option.value === info?.gate_ttl)?.label ?? '—' }}</dd>
          </div>
          <div>
            <dt>路径代数</dt>
            <dd class="mono">{{ info?.path_epoch ?? 0 }}</dd>
          </div>
          <div>
            <dt>入口路径</dt>
            <dd class="mono break">{{ info?.path ?? '—' }}</dd>
          </div>
        </dl>
        <p class="aside-note">
          重置入口会让旧链接立即失效；已登录的会话保留。它只能减少扫描噪音，不能替代认证。
        </p>
      </aside>
    </div>
  </UiCard>
</template>

<style scoped>
.entrance-layout {
  display: grid;
  grid-template-columns: minmax(0, 1.3fr) minmax(260px, 0.7fr);
  gap: var(--sp-24);
  align-items: start;
}

.actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.form-body {
  min-width: 0;
  max-width: var(--page-form);
}

.entrance-aside {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
  min-width: 0;
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.aside-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.aside-title {
  font-size: var(--fs-section);
  font-weight: 600;
}

.aside-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin: 0;
}

.aside-list div {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--sp-12);
}

.aside-list dt {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.aside-list dd {
  margin: 0;
  overflow-wrap: anywhere;
  text-align: right;
}

.aside-note {
  margin: 0;
  padding-top: var(--sp-12);
  border-top: 1px solid var(--color-border-2);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.6;
}

.break {
  word-break: break-all;
}

.url-input {
  min-width: 0;
  flex: 1;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 1080px) {
  .entrance-layout {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
