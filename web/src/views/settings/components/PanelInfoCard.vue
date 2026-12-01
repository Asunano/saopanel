<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { RouterLink } from 'vue-router'
import { api, type Health, type ModuleInfo, type NodeView } from '../../../api'
import {
  SettingsRow,
  SettingsSection,
  StatusTag,
  UiAlert,
} from '../../../components/ui'

// Health is owned by the settings page so this card never asks /api/health a
// second time. Nodes and modules are independent reads: each failure only
// blanks its own fact and leaves the rest of the card usable.

const props = withDefaults(
  defineProps<{
    health: Health | null
    loading?: boolean
  }>(),
  { loading: false },
)

const nodes = ref<NodeView[]>([])
const modules = ref<ModuleInfo[]>([])
const nodesState = ref<'loading' | 'ok' | 'error'>('loading')
const modulesState = ref<'loading' | 'ok' | 'error'>('loading')

const healthText = computed(() => {
  if (!props.health) return props.loading ? '读取中' : '不可用'
  return props.health.ok && props.health.db === 'ok' ? '健康' : '异常'
})

const healthTone = computed(() => {
  if (!props.health) return 'neutral' as const
  return props.health.ok && props.health.db === 'ok' ? ('success' as const) : ('danger' as const)
})

const databaseHealth = computed(() => {
  if (!props.health) return props.loading ? '读取中' : '不可用'
  if (props.health.db === 'ok') return '正常'
  if (props.health.db === 'error') return '异常'
  return props.health.db || '—'
})

const onlineNodes = computed(
  () => nodes.value.filter((node) => node.status === 'online').length,
)

const nodesValue = computed(() => {
  if (nodesState.value === 'loading') return '读取中'
  if (nodesState.value === 'error') return '不可用'
  return `${onlineNodes.value} / ${nodes.value.length}`
})

const tlsState = computed(() => {
  if (!props.health) return props.loading ? '读取中' : '不可用'
  const tls = props.health.panel_tls
  if (!tls) return '未知'
  if (tls.running) return '已启用'
  return tls.enabled ? '启动失败' : '未启用'
})

const listenAddress = computed(() => {
  if (!props.health) return props.loading ? '读取中' : '不可用'
  if (props.health.panel_tls?.listen) return props.health.panel_tls.listen
  return props.health.panel_tls?.enabled ? 'HTTPS 未运行' : '—'
})

const systemPath = computed(
  () => modules.value.find((entry) => entry.name === 'system' && entry.enabled)?.path ?? '',
)

const securityPath = computed(
  () => modules.value.find((entry) => entry.name === 'security' && entry.enabled)?.path ?? '',
)

const facts = computed(() => [
  {
    label: '版本',
    value: props.health?.version || (props.loading ? '读取中' : '不可用'),
  },
  {
    label: 'commit',
    value: props.health?.commit || (props.loading ? '读取中' : '不可用'),
  },
  {
    label: '数据目录',
    value: props.health?.data_dir || (props.loading ? '读取中' : '不可用'),
  },
  { label: '监听地址', value: listenAddress.value },
  { label: '数据库健康', value: databaseHealth.value },
  { label: '在线节点', value: nodesValue.value },
  { label: '面板 HTTPS', value: tlsState.value },
])

async function loadAuxiliary() {
  nodesState.value = 'loading'
  modulesState.value = 'loading'
  const [nodeResult, moduleResult] = await Promise.allSettled([api.nodes(), api.modules()])

  if (nodeResult.status === 'fulfilled') {
    nodes.value = nodeResult.value.nodes ?? []
    nodesState.value = 'ok'
  } else {
    nodes.value = []
    nodesState.value = 'error'
  }

  if (moduleResult.status === 'fulfilled') {
    modules.value = moduleResult.value.modules ?? []
    modulesState.value = 'ok'
  } else {
    modules.value = []
    modulesState.value = 'error'
  }
}

onMounted(loadAuxiliary)
</script>

<template>
  <SettingsSection
    title="面板信息"
    description="健康接口只返回 HTTPS 第二监听；HTTP 入口与模块开关由 panel.yaml 决定。"
    :show-footer="false"
  >
    <template #header>
      <StatusTag :tone="healthTone" :text="healthText" dot />
    </template>

    <SettingsRow
      v-for="fact in facts"
      :key="fact.label"
      :label="fact.label"
    >
      <span class="value mono">{{ fact.value }}</span>
    </SettingsRow>

    <SettingsRow label="模块入口" hint="链接只在对应模块启用时出现。">
      <template #control>
        <div class="links">
          <RouterLink v-if="systemPath" class="open-link" :to="systemPath">查看系统页</RouterLink>
          <span v-else-if="modulesState === 'ok'" class="hint">系统页未启用</span>
          <RouterLink v-if="securityPath" class="open-link" :to="securityPath">查看安全页</RouterLink>
          <span v-else-if="modulesState === 'ok'" class="hint">安全页未启用</span>
        </div>
      </template>
      <template #hint>
        <span v-if="nodesState === 'error'">节点列表不可用，在线节点数暂时无法确认。</span>
        <span v-if="modulesState === 'error'">模块列表不可用，系统页和安全页链接暂时无法确认。</span>
        <span>数据来自 /api/health、/api/nodes 和 /api/modules。</span>
      </template>
    </SettingsRow>

    <UiAlert type="info" title="panel.yaml 修改需重启">
      监听地址、模块开关、数据库路径等配置在 panel.yaml 中修改；保存后需要重启面板，
      不支持热切换。
    </UiAlert>
  </SettingsSection>
</template>

<style scoped>
.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.value {
  overflow-wrap: anywhere;
  color: var(--color-text-1);
}

.links {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-12);
}

.open-link {
  color: rgb(var(--primary-6));
  font-size: var(--fs-body);
  text-decoration: none;
}

.open-link:hover {
  text-decoration: underline;
}
</style>
