<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { UiAlert, UiButton, UiDescriptions, UiTag, reportError } from '../../../components/ui'
import { listApps, type AppView } from '../../../api/appstore'
import type { Site } from '../../../api/site'

const props = defineProps<{ site: Site }>()

const apps = ref<AppView[]>([])
// Start in the loading state: before the first listApps() returns, the tab has
// no evidence that PHP-FPM is down, so it must not claim that it is.
const loading = ref(true)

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
const phpState = computed(() => {
  if (loading.value) return '正在检查…'
  if (!phpApp.value) return '清单未加载'
  return stateText[phpApp.value.state] ?? phpApp.value.state
})
const facts = computed(() => [
  { label: '站点运行时', value: runtimeLabel(props.site.runtime) },
  { label: 'PHP 版本', value: props.site.php_version || '—' },
  { label: 'FastCGI socket', value: socket.value },
  { label: 'PHP-FPM 应用', value: phpState.value },
  { label: '已安装版本', value: loading.value ? '正在检查…' : phpApp.value?.installed_version || '—' },
])

function runtimeLabel(value: Site['runtime']): string {
  return { static: '静态', php: 'PHP-FPM', proxy: '反向代理' }[value]
}

async function load() {
  loading.value = true
  try {
    apps.value = await listApps()
  } catch (e) {
    reportError(e)
  } finally {
    loading.value = false
  }
}

onMounted(load)
watch(() => props.site.id, load)
</script>

<template>
  <div class="runtime">
    <UiAlert v-if="loading" type="info">正在检查运行时状态…</UiAlert>
    <UiAlert v-else-if="site.runtime === 'php' && phpApp && phpApp.state !== 'running'" type="warning">
      PHP-FPM 未运行。站点配置仍然有效，但请求会返回 502；在应用商店安装并启动 php-fpm 后恢复。
    </UiAlert>
    <UiAlert v-else-if="site.runtime === 'php' && !phpApp" type="warning">
      未找到 php-fpm 清单；请检查应用商店的 manifest 目录。
    </UiAlert>
    <UiDescriptions :data="facts" :column="1" />
    <div class="row">
      <UiButton size="small" :loading="loading" @click="load">刷新运行时状态</UiButton>
      <UiTag v-if="phpApp" :color="phpApp.state === 'running' ? 'green' : 'gray'" size="small">
        {{ phpApp.name }} {{ phpApp.installed_version || phpApp.version }}
      </UiTag>
      <span v-if="site.runtime === 'php'" class="hint">
        PHP 站点使用共享 {{ site.php_version || '—' }} FPM pool；socket 由 php-fpm 应用创建，面板不写 pool 文件。
      </span>
      <span v-else class="hint">站点运行时由 nginx 直接处理；需要 PHP 或反向代理时在编辑向导中切换。</span>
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
