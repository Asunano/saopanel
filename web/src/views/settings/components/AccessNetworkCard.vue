<script setup lang="ts">
import {
  UiAlert,
  UiButton,
  UiSkeleton,
  UiTypedConfirm,
} from '../../../components/ui'
import { useSettingsDirtyFlag } from '../useSettingsDirty'
import AccessSourcesCard from './AccessSourcesCard.vue'
import DockerAccessCard from './DockerAccessCard.vue'
import PanelHttpsCard from './PanelHttpsCard.vue'
import { useAccessNetwork } from './useAccessNetwork'

const {
  form, loading, loadError, currentIP, configPath, saving, errors, dirty,
  allowAllConfirm, allowedEmpty, anySaved, load, discard, onAllowAll, confirmAllowAll, save,
} = useAccessNetwork()

useSettingsDirtyFlag('access-sources', '访问来源', 'access', () => dirty.access)
useSettingsDirtyFlag('access-tls', '面板 HTTPS', 'access', () => dirty.tls)
useSettingsDirtyFlag('access-docker', 'Docker 容器访问', 'access', () => dirty.docker)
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
          <DockerAccessCard
            :form="form"
            :dirty="dirty.docker"
            :saving="saving.docker"
            :error="errors.docker"
            @save="save('docker')"
            @discard="discard('docker')"
            @allow-all="onAllowAll"
          />
        </div>
      </div>
    </template>

    <UiTypedConfirm
      v-model:visible="allowAllConfirm"
      title="允许所有 Docker 容器"
      expected="允许所有容器"
      description="开启后容器白名单会被绕过，任何管理员都能操作宿主机上的所有容器。确认仍要开启？"
      confirm-label="确认开启"
      danger
      @confirm="confirmAllowAll"
    />
  </div>
</template>

<style scoped src="./AccessNetworkCard.css"></style>
