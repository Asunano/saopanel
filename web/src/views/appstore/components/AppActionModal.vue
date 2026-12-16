<script setup lang="ts">
import { computed } from 'vue'
import { UiAlert, UiButton, UiModal, UiTag } from '../../../components/ui'
import type { AppConflict, AppView } from '../../../api/appstore'

const props = defineProps<{
  app: AppView | null
  mode: 'install' | 'upgrade' | 'uninstall'
  conflict?: AppConflict | null
  busy: boolean
  error: string
}>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'confirm'): void }>()

const title = computed(() => {
  if (!props.app) return '应用操作'
  if (props.mode === 'uninstall') return `卸载 ${props.app.name}`
  return props.mode === 'upgrade' ? `升级 ${props.app.name}` : `安装 ${props.app.name}`
})
const dockerApp = computed(() => props.app?.runtime === 'docker')
const actionTitle = computed(() => {
  if (props.mode === 'uninstall') {
    return dockerApp.value ? '卸载会移除容器，持久数据保留' : '卸载会移除服务与托管程序'
  }
  if (props.mode === 'upgrade') return '升级会重启应用服务'
  return dockerApp.value ? '安装会创建面板托管容器' : '安装会写入面板托管目录'
})

const capabilityText: Record<string, string> = {
  'web-server': 'Web 服务器',
  php83_fpm: 'PHP-FPM 8.3',
  mysql: 'MySQL / MariaDB',
}
</script>

<template>
  <UiModal
    v-model:visible="visible"
    :title="title"
    :footer="false"
    :width="620"
    :mask-closable="!busy"
    @cancel="!busy && (visible = false)"
  >
    <template v-if="app">
      <UiAlert
        :type="mode === 'upgrade' ? 'info' : 'warning'"
        :title="actionTitle"
      >
        <template v-if="mode === 'uninstall'">
          <template v-if="dockerApp">
            面板会停止并移除托管容器与镜像引用；命名卷和 <code>{data}</code>
            目录不会在此操作中删除。重新安装后可继续使用原有数据。
          </template>
          <template v-else>
            面板会停止并移除应用服务或静态文件；持久数据目录不会在此操作中删除。
            重新安装后可继续使用原有数据。
          </template>
        </template>
        <template v-else-if="mode === 'upgrade'">
          <template v-if="dockerApp">
            将从 <strong>{{ app.installed_version }}</strong> 升级到
            <strong>{{ app.version }}-{{ app.build }}</strong>。安装器会拉取新镜像，
            先创建并验证新容器，再替换旧容器；失败时旧容器保持运行，数据卷不会删除。
          </template>
          <template v-else>
            将从 <strong>{{ app.installed_version }}</strong> 升级到
            <strong>{{ app.version }}-{{ app.build }}</strong>。安装器会先下载并校验新版本，
            失败时保留或回滚旧版本；成功后应用服务会短暂重启。
          </template>
        </template>
        <template v-else>
          <template v-if="dockerApp">
            面板会通过 Docker Engine API 拉取镜像并创建托管容器，容器带有来源标签；
            命名卷与 <code>{data}</code> 目录在卸载后保留。安装过程可能需要数分钟，
            关闭页面不会取消后台安装。
          </template>
          <template v-else>
            应用包由面板托管，安装完成后会注册服务或静态文件。安装过程可能需要数十秒，
            关闭页面不会取消后台安装。
          </template>
        </template>
      </UiAlert>

      <UiAlert
        v-if="mode === 'install' && conflict"
        type="warning"
        title="应用互斥，无法安装"
      >
        已安装 <strong>{{ conflict.app.name }}</strong>。{{ app.name }} 与
        <strong>{{ conflict.app.name }}</strong> 都提供
        {{ capabilityText[conflict.capability] ?? conflict.capability }} 能力，两者互斥，
        只能安装一个。请先卸载 {{ conflict.app.name }}，再安装 {{ app.name }}。
      </UiAlert>

      <UiAlert v-if="error" type="error" title="操作失败">{{ error }}</UiAlert>

      <div v-if="mode !== 'uninstall'" class="section">
        <span class="label">索引版本</span>
        <div class="tags">
          <UiTag size="small">{{ app.version }}-{{ app.build }}</UiTag>
          <UiTag v-if="app.installed_version" size="small" color="gray">
            已安装 {{ app.installed_version }}
          </UiTag>
        </div>
      </div>

      <div v-if="dockerApp && mode !== 'uninstall'" class="section">
        <span class="label">容器</span>
        <div class="tags">
          <UiTag v-if="app.image" size="small">{{ app.image }}</UiTag>
          <UiTag v-if="app.container_name" size="small" color="gray">
            {{ app.container_name }}
          </UiTag>
        </div>
        <p class="hint">Docker daemon 不可用时安装会直接失败，不会留下半装容器。</p>
      </div>

      <div v-if="mode !== 'uninstall'" class="section">
        <span class="label">安装前检查</span>
        <ul v-if="app.requires.length" class="checks">
          <li v-for="need in app.requires" :key="need">{{ capabilityText[need] ?? need }}</li>
        </ul>
        <p v-else class="hint">没有额外运行时依赖。</p>
      </div>

      <div v-if="app.ports.length && mode !== 'uninstall'" class="section">
        <span class="label">监听端口</span>
        <p class="hint">
          {{ app.ports.join(' / ') }}。公开访问前请确认防火墙与域名配置。
        </p>
      </div>

      <p v-if="app.capabilities.includes('phpmyadmin') && mode !== 'uninstall'" class="hint">
        安装后从「数据库」页或 <code>/phpmyadmin/</code> 打开；登录仍需数据库账号密码。
      </p>

      <div class="actions">
        <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
        <UiButton
          type="primary"
          :loading="busy"
          :disabled="busy || (mode === 'install' && !!conflict)"
          @click="emit('confirm')"
        >
          {{ mode === 'upgrade' ? '确认升级' : mode === 'uninstall' ? '确认卸载' : '确认安装' }}
        </UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.section {
  margin-top: var(--sp-16);
}

.label {
  display: block;
  margin-bottom: var(--sp-8);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  font-weight: 600;
}

.tags {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
}

.checks {
  margin: 0;
  padding-left: var(--sp-24);
  color: var(--color-text-2);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.6;
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-24);
}
</style>
