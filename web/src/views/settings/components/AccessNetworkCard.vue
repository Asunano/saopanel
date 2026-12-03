<script setup lang="ts">
import { ref } from 'vue'
import EntranceGateCard from '../../../components/EntranceGateCard.vue'
import {
  UiAlert,
  UiButton,
  UiSkeleton,
} from '../../../components/ui'
import { useSettingsDirtyFlag } from '../useSettingsDirty'
import AccessSourcesCard from './AccessSourcesCard.vue'
import PanelHttpsCard from './PanelHttpsCard.vue'
import { useAccessNetwork } from './useAccessNetwork'

// Docker access is not here: it is a module switch and now lives on the Docker
// page next to the containers it opens (views/docker/DockerAccessSettings.vue).
const {
  form, loading, loadError, currentIP, configPath, saving, errors, dirty,
  allowedEmpty, anySaved, load, discard, save,
} = useAccessNetwork()

const entranceDirty = ref(false)
useSettingsDirtyFlag('access-sources', '访问来源', 'access', () => dirty.access)
useSettingsDirtyFlag('access-entrance', '入口门禁', 'access', () => entranceDirty.value)
useSettingsDirtyFlag('access-tls', '面板 HTTPS', 'access', () => dirty.tls)
</script>

<template>
  <div class="access-stack">
    <UiAlert v-if="loadError" type="error" title="读取或保存失败">
      {{ loadError }}
      <template #action><UiButton size="small" @click="load">重新读取</UiButton></template>
    </UiAlert>

    <UiSkeleton v-else-if="loading" :animation="true" />

    <template v-else>
      <UiAlert v-if="anySaved" type="warning" title="已保存，重启面板后生效">
        本次保存不会自动重启，也不会立即锁死当前会话。请确认新地址可访问后再重启
        <code>saopanel</code> 服务。
      </UiAlert>

      <div class="access-grid">
        <AccessSourcesCard
          :form="form"
          :dirty="dirty.access"
          :saving="saving.access"
          :error="errors.access"
          :current-ip="currentIP"
          :config-path="configPath"
          :allowed-empty="allowedEmpty"
          @save="save('access')"
          @discard="discard('access')"
        />
        <div class="access-side">
          <PanelHttpsCard
            :form="form"
            :dirty="dirty.tls"
            :saving="saving.tls"
            :error="errors.tls"
            @save="save('tls')"
            @discard="discard('tls')"
          />
        </div>
      </div>

      <EntranceGateCard @update:dirty="entranceDirty = $event" />
    </template>
  </div>
</template>

<style scoped src="./AccessNetworkCard.css"></style>
