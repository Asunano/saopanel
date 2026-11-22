<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { UiAlert, UiButton, UiDescriptions, UiTag } from '../../../components/ui'
import { listApps, type AppView } from '../../../api/appstore'
import type { Site } from '../../../api/site'

const props = defineProps<{ site: Site }>()

const apps = ref<AppView[]>([])
const loading = ref(false)
const error = ref('')

const phpApp = computed(() => apps.value.find((app) => app.id === 'php-fpm'))
const socket = computed(() => {
  if (props.site.runtime !== 'php' || !props.site.php_version) return '—'
  return `/var/run/saopanel/php/php-fpm${props.site.php_version.replace(/\./g, '')}.sock`
})
const stateText: Record<string, string> = {
  not_installed: '未安装',
  installing: '安装中',
  running: '运行中',
  stopped: '已停止',
  removing: '卸载中',
}
const facts = computed(() => [
  { label: '站点运行时', value: runtimeLabel(props.site.runtime) },
  { label: 'PHP 版本', value: props.site.php_version || '—' },
  { label: 'FastCGI socket', value: socket.value },
  { label: 'PHP-FPM 应用', value: phpApp.value ? stateText[phpApp.value.state] ?? phpApp.value.state : '清单未加载' },
  { label: '已安装版本', value: phpApp.value?.installed_version || '—' },
])

function runtimeLabel(value: Site['runtime']): string {
  return { static: '静态', php: 'PHP-FPM', proxy: '反向代理' }[value]
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    apps.value = await listApps()
  } catch (e) {
    error.value = String(e)
  } finally {
    loading.value = false
  }
}

onMounted(load)
watch(() => props.site.id, load)
</script>

<template>
  <div class="runtime">
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
    <UiAlert v-if="site.runtime === 'php' && phpApp?.state !== 'running'" type="warning">
      PHP-FPM 未运行。站点配置仍然有效，但请求会返回 502；在应用商店安装并启动 php-fpm 后恢复。
    </UiAlert>
    <UiDescriptions :data="facts" :column="1" />
    <div class="row">
      <UiButton size="small" :loading="loading" @click="load">刷新运行时状态</UiButton>
      <UiTag v-if="phpApp" :color="phpApp.state === 'running' ? 'green' : 'gray'" size="small">
        {{ phpApp.name }} {{ phpApp.installed_version || phpApp.version }}
      </UiTag>
      <span class="hint">PHP 站点使用共享 8.3 FPM pool；socket 由 php-fpm 应用创建，面板不写 pool 文件。</span>
    </div>
  </div>
</template>

<style scoped>
.runtime {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
