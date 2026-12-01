<script setup lang="ts">
// Host runtime detection is read-only; the only write is the separate Nginx
// adoption dialog, which always starts with an agent dry-run.
import { computed, onMounted, ref, watch } from 'vue'
import {
  describeTakeoverError,
  getTakeoverRuntimes,
  type RuntimeDetectResult,
  type RuntimeStatus,
} from '../../../api/takeover'
import { UiAlert, UiButton, UiCard, UiEmpty, UiTag } from '../../../components/ui'
import NginxTakeoverDialog from './NginxTakeoverDialog.vue'

const props = defineProps<{ admin: boolean }>()

const runtimeOrder = ['nginx', 'php-fpm', 'mariadb', 'postgresql', 'redis'] as const
const runtimeLabels: Record<string, string> = {
  nginx: 'Nginx',
  'php-fpm': 'PHP-FPM',
  mariadb: 'MariaDB',
  postgresql: 'PostgreSQL',
  redis: 'Redis',
}

const data = ref<RuntimeDetectResult | null>(null)
const loading = ref(false)
const error = ref('')
const dialogOpen = ref(false)

const cards = computed(() =>
  runtimeOrder.map((name) => ({
    name,
    label: runtimeLabels[name],
    runtime: data.value?.runtimes.find((item) => item.name === name) ?? null,
  })),
)
const nginx = computed(
  () => data.value?.runtimes.find((item) => item.name === 'nginx') ?? null,
)
const nginxManaged = computed(() => !!nginx.value?.managed_by_panel)
const canAdopt = computed(
  () => props.admin && !!nginx.value?.available && !nginxManaged.value && !loading.value,
)

function stateColour(runtime: RuntimeStatus | null): string {
  return runtime?.available ? 'green' : 'gray'
}

function managedColour(runtime: RuntimeStatus): string {
  return runtime.managed_by_panel ? 'green' : 'orange'
}

function unitColour(state?: string): string {
  if (state === 'active') return 'green'
  if (state === 'failed') return 'red'
  return 'gray'
}

function unitSummary(runtime: RuntimeStatus): string {
  const units = runtime.units ?? []
  if (units.length === 0) return '未发现 systemd unit'
  return units.map((unit) => `${unit.name}: ${unit.active_state || unit.load_state || 'unknown'}`).join(' · ')
}

async function load() {
  if (!props.admin || loading.value) return
  loading.value = true
  error.value = ''
  try {
    data.value = await getTakeoverRuntimes()
  } catch (e) {
    data.value = null
    error.value = describeTakeoverError(e)
  } finally {
    loading.value = false
  }
}

function openNginxDialog() {
  if (canAdopt.value) dialogOpen.value = true
}

function onAdopted() {
  void load()
}

onMounted(() => {
  if (props.admin) void load()
})

watch(
  () => props.admin,
  (admin) => {
    if (admin && !data.value && !loading.value) void load()
  },
)
</script>

<template>
  <UiCard :bordered="false" title="宿主运行时与 Nginx 接管">
    <UiAlert v-if="!admin" type="info" title="仅管理员可查看和操作">
      当前账号没有管理员权限。宿主运行时探测与 Nginx 接管都会修改或读取宿主状态，因此只对管理员开放；
      页面其他系统信息不受影响。
    </UiAlert>

    <template v-else>
      <div class="toolbar">
        <p class="hint">
          通过节点 root agent 固定工具只读探测 systemd、版本与配置路径；Nginx 接管需先预演、再输入主机名确认。
          不接受任意命令、路径或二进制参数。
        </p>
        <UiButton :loading="loading" @click="load">重新探测</UiButton>
      </div>

      <UiAlert v-if="error" type="warning" title="宿主运行时探测不可用">
        {{ error }}
      </UiAlert>
      <div v-if="loading && !data" class="hint">正在探测宿主运行时…</div>
      <UiEmpty
        v-else-if="!data && !error"
        description="暂未取得宿主运行时信息"
      >
        点击“重新探测”读取 systemd unit、版本与配置路径。
      </UiEmpty>

      <template v-if="data">
        <div class="systemd-row">
          <UiTag :color="data.systemd ? 'green' : 'orange'" size="small">
            systemd {{ data.systemd ? '可用' : '不可用' }}
          </UiTag>
          <span v-if="data.systemd_code" class="mono hint">{{ data.systemd_code }}</span>
          <span class="hint">
            探测结果只读；{{
              data.systemd
                ? 'unit 状态来自宿主 systemd。'
                : '没有 systemd 时仍可检查二进制与配置路径，但不能读取 unit 状态。'
            }}
          </span>
        </div>

        <div class="runtime-grid">
          <article v-for="card in cards" :key="card.name" class="runtime-card">
            <div class="runtime-head">
              <strong>{{ card.label }}</strong>
              <UiTag :color="stateColour(card.runtime)" size="small">
                {{ card.runtime?.available ? '可用' : '不可用' }}
              </UiTag>
              <UiTag
                v-if="card.runtime"
                :color="managedColour(card.runtime)"
                size="small"
              >
                {{ card.runtime.managed_by_panel ? '面板已管理' : '面板未接管' }}
              </UiTag>
            </div>

            <p v-if="!card.runtime" class="hint">本次探测未返回此运行时。</p>
            <template v-else>
              <div class="fact">
                <span class="fact-label">版本</span>
                <span class="fact-value">
                  {{ card.runtime.version || '—' }}
                  <span v-if="card.runtime.version_code" class="mono hint">
                    {{ card.runtime.version_code }}
                  </span>
                </span>
              </div>
              <div v-if="card.runtime.binary" class="fact">
                <span class="fact-label">二进制</span>
                <code class="fact-value path">{{ card.runtime.binary }}</code>
              </div>
              <div class="fact">
                <span class="fact-label">systemd</span>
                <span class="fact-value">{{ unitSummary(card.runtime) }}</span>
              </div>
              <div v-if="card.runtime.units?.length" class="unit-list">
                <div v-for="unit in card.runtime.units" :key="unit.name" class="unit-row">
                  <span class="mono">{{ unit.name }}</span>
                  <UiTag :color="unitColour(unit.active_state)" size="small">
                    {{ unit.active_state || unit.load_state || 'unknown' }}
                  </UiTag>
                  <span v-if="unit.fragment_path" class="path hint">{{ unit.fragment_path }}</span>
                </div>
              </div>
              <div class="config-list">
                <span class="fact-label">配置路径</span>
                <div
                  v-for="item in card.runtime.config_paths || []"
                  :key="item.path"
                  class="config-row"
                >
                  <code class="path">{{ item.path }}</code>
                  <UiTag :color="item.exists ? 'green' : 'red'" size="small">
                    {{ item.exists ? '存在' : '缺失' }}
                  </UiTag>
                </div>
                <span v-if="!card.runtime.config_paths?.length" class="hint">未返回配置路径。</span>
              </div>
            </template>
          </article>
        </div>

        <section class="nginx-box">
          <div class="nginx-head">
            <div>
              <strong>Nginx 接管</strong>
              <p class="hint">
                预演会展示主配置、include、软链、备份目标和 diff；应用需要 plan token 与主机名确认。
              </p>
            </div>
            <UiButton v-if="canAdopt" type="primary" @click="openNginxDialog">
              接管 Nginx
            </UiButton>
          </div>
          <UiAlert v-if="nginxManaged" type="success">
            面板已管理，无需接管。
          </UiAlert>
          <UiAlert v-else-if="!nginx?.available" type="info">
            当前未检测到可用的 Nginx；安装 Nginx 后重新探测，才能进入接管预演。
          </UiAlert>
          <UiAlert v-else type="warning" title="Nginx 尚未由面板管理">
            点击“接管 Nginx”先读取宿主计划；预演不会写入文件，只有输入正确主机名后才可能应用。
          </UiAlert>
        </section>
      </template>
    </template>
  </UiCard>

  <NginxTakeoverDialog
    v-if="admin"
    v-model:visible="dialogOpen"
    @applied="onAdopted"
  />
</template>

<style scoped>
.toolbar,
.systemd-row,
.runtime-head,
.unit-row,
.config-row,
.nginx-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.toolbar {
  justify-content: space-between;
  margin-bottom: var(--sp-12);
}

.toolbar .hint {
  flex: 1 1 520px;
  margin: 0;
}

.runtime-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
  gap: var(--sp-12);
  margin-top: var(--sp-12);
}

.runtime-card {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  min-width: 0;
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--sp-8);
  background: var(--color-fill-1);
}

.runtime-head {
  min-width: 0;
}

.fact,
.unit-list,
.config-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  min-width: 0;
}

.fact {
  flex-direction: row;
  align-items: flex-start;
}

.fact-label {
  flex: 0 0 auto;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.fact-value {
  min-width: 0;
  overflow-wrap: anywhere;
}

.unit-row,
.config-row {
  align-items: flex-start;
}

.path {
  max-width: 100%;
  overflow-wrap: anywhere;
  font-family: var(--font-family-code);
  font-size: var(--fs-hint);
}

.nginx-box {
  margin-top: var(--sp-16);
  padding-top: var(--sp-16);
  border-top: 1px solid var(--color-border-2);
}

.nginx-head {
  align-items: flex-start;
  justify-content: space-between;
  margin-bottom: var(--sp-8);
}

.nginx-head .hint {
  margin: var(--sp-4) 0 0;
}

.mono {
  font-family: var(--font-family-code);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
