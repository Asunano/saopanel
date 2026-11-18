<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  NAlert,
  NButton,
  NInput,
  NPopconfirm,
  NSelect,
  NSpin,
  NSwitch,
  NTag,
  useMessage,
} from 'naive-ui'
import { api, type EntranceInfo } from '../api'

// Entrance settings (06 §3.2.1). The path is read-only on purpose: it has one
// way to change (reset), and that call is the only thing that bumps the epoch
// and invalidates every gate cookie ever issued.
const message = useMessage()

const info = ref<EntranceInfo | null>(null)
const loading = ref(true)
const error = ref('')
const busy = ref(false)

const ttlOptions = [
  { label: '1 小时', value: '1h' },
  { label: '24 小时（默认）', value: '1d' },
  { label: '7 天', value: '7d' },
  { label: '30 天', value: '30d' },
]

const entranceURL = computed(() =>
  info.value ? `${location.origin}/${info.value.path}` : '',
)

async function load() {
  try {
    info.value = await api.entrance()
    error.value = ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : '读取失败'
  } finally {
    loading.value = false
  }
}

async function setEnabled(v: boolean) {
  busy.value = true
  try {
    info.value = await api.updateEntrance({ enabled: v })
    message.success(v ? '入口门禁已开启' : '入口门禁已关闭，根路径可直接访问')
  } catch (e) {
    message.error(e instanceof Error ? e.message : '保存失败')
    await load()
  } finally {
    busy.value = false
  }
}

async function setTTL(v: string) {
  busy.value = true
  try {
    info.value = await api.updateEntrance({ gate_ttl: v })
    message.success('门禁有效期已更新，只影响新下发的 Cookie')
  } catch (e) {
    message.error(e instanceof Error ? e.message : '保存失败')
    await load()
  } finally {
    busy.value = false
  }
}

async function reset() {
  busy.value = true
  try {
    info.value = await api.resetEntrance()
    message.success('入口已重置，旧地址立即失效')
    // The response already carried a cookie for the new epoch, so a reload
    // keeps this browser inside while every other device has to find the new
    // door.
    window.setTimeout(() => location.reload(), 1200)
  } catch (e) {
    message.error(e instanceof Error ? e.message : '重置失败')
  } finally {
    busy.value = false
  }
}

async function copy() {
  try {
    await navigator.clipboard.writeText(entranceURL.value)
    message.success('已复制')
  } catch {
    message.warning('浏览器不允许自动复制，请手动选中')
  }
}

onMounted(load)
</script>

<template>
  <div class="page">
    <NSpin v-if="loading" size="small" />

    <NAlert v-else-if="error" type="error" :bordered="false">{{ error }}</NAlert>

    <template v-else-if="info">
      <section class="card">
        <div class="card-head">
          <h2>入口门禁</h2>
          <NTag :type="info.enabled ? 'success' : 'warning'" size="small" :bordered="false">
            {{ info.enabled ? '已开启' : '已关闭' }}
          </NTag>
        </div>
        <p class="muted">
          面板监听在随机高位端口，入口路径只用于第一次访问：在那里的登录页登录后，所有页面与 API
          都在根路径，地址栏不再出现这段路径。
        </p>
        <p class="muted">
          这只挡机会型扫描，<strong>不是认证</strong>。密码、登录限流与两步验证一个都不能少。
        </p>

        <dl class="meta">
          <div>
            <dt>启停</dt>
            <dd>
              <NSwitch
                :value="info.enabled"
                :disabled="busy"
                @update:value="setEnabled"
              />
              <span class="muted small">
                {{ info.enabled ? '关闭后根路径直接可访问，原入口 404' : '开启后必须先走入口路径' }}
              </span>
            </dd>
          </div>
          <div>
            <dt>入口地址</dt>
            <dd class="entrance-line">
              <NInput
                :value="entranceURL"
                readonly
                size="small"
                style="width: min(58vw, 470px)"
              />
              <NButton size="small" quaternary :disabled="!info.path" @click="copy">复制</NButton>
            </dd>
          </div>
          <div>
            <dt>重置入口</dt>
            <dd>
              <NPopconfirm @positive-click="reset">
                <template #trigger>
                  <NButton size="small" type="warning" secondary :disabled="busy || !info.enabled">
                    生成新入口
                  </NButton>
                </template>
                旧入口立即失效，所有设备需要重新访问新地址（已登录的会话保留）。确定重置？
              </NPopconfirm>
            </dd>
          </div>
          <div>
            <dt>门禁有效期</dt>
            <dd class="entrance-line">
              <NSelect
                :value="info.gate_ttl"
                :options="ttlOptions"
                size="small"
                style="width: 190px"
                :disabled="busy"
                @update:value="setTTL"
              />
              <span class="muted small">只影响新下发的 Cookie</span>
            </dd>
          </div>
          <div>
            <dt>路径代数</dt>
            <dd><code>path_epoch = {{ info.path_epoch }}</code></dd>
          </div>
        </dl>

        <NAlert v-if="!info.enabled" type="warning" :bordered="false" style="margin-top: 14px">
          门禁已关闭：<code>/</code> 直接可用。这适合内网或已经有反代的场景；公网直连不建议长期关闭。
        </NAlert>
      </section>
    </template>
  </div>
</template>

<style scoped>
/* The shared .meta is a horizontal strip for key/value pairs; this panel is a
   form, so each row is label + control on one line. */
.meta {
  flex-direction: column;
  gap: 12px;
}

.meta div {
  flex-direction: row;
  align-items: center;
  gap: 12px;
}

.meta dt {
  min-width: 84px;
}

.meta dd {
  font-family: inherit;
  font-size: 13px;
  display: flex;
  align-items: center;
  gap: 8px;
}

.entrance-line :deep(.n-input) {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}
</style>
