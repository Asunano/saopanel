<script setup lang="ts">
// Read-only view. The only writer for panel settings is Settings → 访问与网络;
// echoing the whole settings object from a second page could roll back TLS,
// Docker or log-level changes made in another tab.
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { getPanelSettings, type PanelSettingsResponse } from '../../../api/settings'
import {
  StatusTag,
  UiAlert,
  UiButton,
  UiCard,
  UiSkeleton,
  reportError,
} from '../../../components/ui'

const router = useRouter()
const loading = ref(true)
const error = ref('')
const response = ref<PanelSettingsResponse | null>(null)

const allowed = computed(() => response.value?.allowed_ips ?? [])
const proxies = computed(() => response.value?.trusted_proxies ?? [])
const currentIP = computed(() => response.value?.current_client_ip ?? '')
const configPath = computed(() => response.value?.config_path ?? 'panel.yaml')

async function load() {
  loading.value = true
  try {
    response.value = await getPanelSettings()
    error.value = ''
  } catch (e) {
    response.value = null
    error.value = reportError(e, '读取来源白名单失败')
  } finally {
    loading.value = false
  }
}

function openSettings() {
  void router.push({ path: '/settings', query: { tab: 'access' } })
}

onMounted(load)
</script>

<template>
  <UiCard :bordered="false" title="IP 白名单与受信代理">
    <template #extra>
      <StatusTag
        :tone="allowed.length ? 'success' : 'warning'"
        :text="allowed.length ? `${allowed.length} 条规则` : '不限制来源'"
      />
    </template>

    <UiAlert v-if="error" type="error" title="读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重新读取</UiButton>
      </template>
    </UiAlert>

    <UiSkeleton v-if="loading && !response" :animation="true" />

    <div v-else-if="response" class="whitelist-body">
      <UiAlert v-if="allowed.length === 0" type="warning" title="白名单为空：不限制来源">
        空列表表示接受所有来源，不是默认拒绝。请确认入口门禁与两步验证已经开启。
      </UiAlert>

      <div class="fact-row">
        <span class="fact-label">当前 IP</span>
        <span class="mono">{{ currentIP || '未知' }}</span>
      </div>
      <div class="fact-row">
        <span class="fact-label">配置文件</span>
        <span class="mono">{{ configPath }}</span>
      </div>

      <section class="list-block">
        <div class="block-head">
          <h3>允许来源</h3>
          <span class="hint">127.0.0.1 与 ::1 始终放行，作为本机救援路径。</span>
        </div>
        <div v-if="allowed.length" class="chips">
          <span v-for="item in allowed" :key="item" class="chip mono">{{ item }}</span>
        </div>
        <p v-else class="hint">未设置来源限制。</p>
      </section>

      <section class="list-block">
        <div class="block-head">
          <h3>受信反向代理</h3>
          <span class="hint">只有这些地址可以携带 X-Forwarded-For。</span>
        </div>
        <div v-if="proxies.length" class="chips">
          <span v-for="item in proxies" :key="item" class="chip mono">{{ item }}</span>
        </div>
        <p v-else class="hint">不信任任何代理头。</p>
      </section>

      <UiAlert type="info" title="本页只读">
        修改白名单会重建面板的访问控制配置。请到“设置 → 访问与网络”保存，避免把其他设置回写成旧值。
        <template #action>
          <UiButton type="primary" size="small" @click="openSettings">前往设置</UiButton>
        </template>
      </UiAlert>
    </div>
  </UiCard>
</template>

<style scoped>
.whitelist-body {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
  min-width: 0;
}

.fact-row {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--sp-8);
  padding-bottom: var(--sp-8);
  border-bottom: 1px solid var(--color-border-2);
}

.fact-label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.list-block {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.block-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: var(--sp-8);
}

.block-head h3 {
  margin: 0;
  font-size: var(--fs-body);
  font-weight: 600;
}

.chips {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.chip {
  padding: var(--sp-4) var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
  background: var(--color-fill-1);
  font-size: var(--fs-hint);
  overflow-wrap: anywhere;
}

.mono {
  font-family: var(--font-family-code);
  overflow-wrap: anywhere;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
