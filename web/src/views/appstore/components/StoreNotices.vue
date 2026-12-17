<script setup lang="ts">
import { computed } from 'vue'
import type { AppIndexStatus } from '../../../api/appstore'
import { UiAlert, UiButton, UiCollapse, UiCollapseItem } from '../../../components/ui'

const props = withDefaults(
  defineProps<{
    index: AppIndexStatus | null
    indexError: string
    indexErrorTitle?: string
    error: string
    hasApps: boolean
    isAdmin: boolean
    indexLoading: boolean
  }>(),
  { indexErrorTitle: '索引状态读取失败' },
)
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
    <UiAlert v-if="indexError" type="error" :title="indexErrorTitle">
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
      <!-- The rule list is a disclosure inside the alert. Arco's collapse
           replaces the native details element: UiCollapseItem gives its header
           the Enter/Space a summary answered, and borderless keeps a second
           box out of the alert. -->
      <UiCollapse class="notice-detail" :bordered="false">
        <UiCollapseItem value="rules" header="校验规则">
          <p>生产环境只接受 HTTPS；索引和每个 manifest 都会校验大小、签名与 sha256。</p>
        </UiCollapseItem>
      </UiCollapse>
    </UiAlert>
  </div>
</template>

<style scoped>
.store-notices {
  display: flex;
  flex: 0 0 auto;
  flex-direction: column;
  gap: var(--sp-8);
  padding: var(--sp-12) var(--store-gutter, var(--sp-16)) 0;
  /* Same reserved gutter as the scrolling card grid below, so the right edge
     of these notices lines up with the filter row and the cards. */
  overflow: hidden;
  scrollbar-gutter: stable;
}

.env {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4) var(--sp-8);
  margin: var(--sp-8) 0 0;
}

.env code {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  overflow-wrap: anywhere;
}

/* Layout only: the disclosure's surface and type are Arco's. */
.notice-detail {
  margin-top: var(--sp-8);
}

.notice-detail p {
  margin: 0;
}
</style>
