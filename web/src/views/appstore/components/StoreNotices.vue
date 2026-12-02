<script setup lang="ts">
import { computed } from 'vue'
import type { AppIndexStatus } from '../../../api/appstore'
import { UiAlert, UiButton } from '../../../components/ui'

const props = defineProps<{
  index: AppIndexStatus | null
  indexError: string
  error: string
  hasApps: boolean
  isAdmin: boolean
  indexLoading: boolean
}>()
const emit = defineEmits<{
  (e: 'retry-index'): void
  (e: 'reload-apps'): void
}>()

const unconfigured = computed(() => !!props.index && !props.index.configured)
const visible = computed(
  () =>
    !!props.indexError ||
    (!!props.error && props.hasApps) ||
    !props.isAdmin ||
    unconfigured.value,
)
</script>

<template>
  <div v-if="visible" class="store-notices">
    <UiAlert v-if="indexError" type="error" title="索引状态读取失败">
      {{ indexError }}
      <template #action>
        <UiButton size="small" :loading="indexLoading" @click="emit('retry-index')">重试</UiButton>
      </template>
    </UiAlert>

    <UiAlert v-else-if="error && hasApps" type="error" title="应用操作失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="emit('reload-apps')">重新读取</UiButton>
      </template>
    </UiAlert>

    <UiAlert v-else-if="!isAdmin" type="info" title="索引状态仅管理员可见">
      当前账号可以查看和操作本地应用清单；签名索引配置与刷新不向非管理员开放。
    </UiAlert>

    <UiAlert v-else-if="unconfigured" type="warning" title="签名索引尚未配置">
      <p>当前使用本地清单；配置索引地址与公钥后重启，即可启用热更新。</p>
      <p class="env">
        <code>SAOPANEL_APPSTORE_INDEX_URL</code>
        <code>SAOPANEL_APPSTORE_INDEX_PUBKEY</code>
      </p>
      <details class="notice-detail">
        <summary>校验规则</summary>
        <p>生产环境只接受 HTTPS；索引和每个 manifest 都会校验大小、签名与 sha256。</p>
      </details>
    </UiAlert>
  </div>
</template>

<style scoped>
.store-notices {
  display: flex;
  flex: 0 0 auto;
  flex-direction: column;
  gap: var(--sp-8);
  padding: var(--sp-12) var(--sp-16) 0;
}

.env {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4) var(--sp-8);
  margin: var(--sp-8) 0 0;
}

.env code {
  font-family: var(--font-family-code);
  font-size: var(--fs-hint);
  overflow-wrap: anywhere;
}

.notice-detail {
  margin-top: var(--sp-8);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.notice-detail summary {
  cursor: pointer;
}

.notice-detail p {
  margin: var(--sp-4) 0 0;
}

@media (max-width: 480px) {
  .store-notices {
    padding-right: var(--sp-12);
    padding-left: var(--sp-12);
  }
}
</style>
