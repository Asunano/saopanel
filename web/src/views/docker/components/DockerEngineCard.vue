<script setup lang="ts">
// 「整体情况」卡。Engine 事实仍然来自 GET /api/v1/docker/host —— 唯一在 Docker
// 存在之前就能回答的端点；右栏的磁盘占用是同一次响应里的 system df 采样，容器
// 状态则由总览把页面自己的 status 传进来，所以这一栏不额外发第二个请求。
import { computed, onMounted, ref } from 'vue'
import {
  describeDockerError,
  getDockerHost,
  type DockerHostStatus,
  type DockerStatus,
} from '../../../api/docker'
import { UiAlert, UiButton, UiCard, UiSpin, UiTag } from '../../../components/ui'
import { formatBytes } from '../format'
import DockerNote from './DockerNote.vue'

const props = defineProps<{ status: DockerStatus }>()

const host = ref<DockerHostStatus | null>(null)
const loading = ref(false)
const error = ref('')

const engine = computed(() => host.value?.engine ?? null)
// The daemon can answer and still fail to hand over the engine facts; the card says so in the tip.
const readingTip = computed(() =>
  host.value?.engine_error
    ? `正在读取 Engine 信息…（${host.value.engine_error}）`
    : '正在读取 Engine 信息…',
)
const df = computed(() => engine.value?.system_df ?? null)

const facts = computed(() => {
  const info = engine.value
  if (!info) return []
  return [
    { label: 'Server', value: info.version || '—', mono: true },
    { label: 'API', value: info.api_version || '—', mono: true },
    { label: '存储驱动', value: info.storage_driver || '—', mono: true },
    { label: 'Docker Root', value: info.root_dir || '—', mono: true },
    { label: '容器', value: `${info.containers_running} / ${info.containers}`, mono: false },
    { label: '镜像', value: String(info.images), mono: false },
    { label: '存储卷', value: String(info.volumes), mono: false },
    { label: '网络', value: String(info.networks), mono: false },
  ]
})

// The three sizes system df reports. The bar splits them by bytes, so a kind
// with nothing on disk takes no width, but the legend still lists it —
// otherwise 「卷 0 B」 reads as a missing sample rather than a measured zero.
const diskKinds = computed(() => {
  const value = df.value
  if (!value) return []
  return [
    { key: 'images', label: '镜像', size: value.images_size || 0 },
    { key: 'containers', label: '容器', size: value.containers_size || 0 },
    { key: 'volumes', label: '卷', size: value.volumes_size || 0 },
  ]
})

const diskTotal = computed(() => diskKinds.value.reduce((sum, kind) => sum + kind.size, 0))

// Segments are laid out in a 0–100 user-unit viewBox, so a rect's width is the
// share itself and no element needs an inline width to be drawn.
const diskSegments = computed(() => {
  const total = diskTotal.value
  if (!total) return []
  let x = 0
  return diskKinds.value
    .filter((kind) => kind.size > 0)
    .map((kind) => {
      const width = (kind.size / total) * 100
      const segment = { key: kind.key, x, width }
      x += width
      return segment
    })
})

const diskLabel = computed(() =>
  diskKinds.value.length
    ? `磁盘占用：${diskKinds.value.map((kind) => `${kind.label} ${formatBytes(kind.size)}`).join('，')}`
    : '磁盘占用：暂无数据',
)

// system df 的另外三个数字。占比条只画镜像 / 容器 / 卷，但合计、可回收与构建缓存
// 仍然是「整体情况」的一部分，不该因为换了呈现方式就消失。
const diskExtra = computed(() => {
  const value = df.value
  if (!value) return []
  return [
    { label: '合计', size: value.total_size || 0 },
    { label: '可回收', size: value.reclaimable || 0 },
    { label: '构建缓存', size: value.build_cache_size || 0 },
  ]
})

const running = computed(() => props.status.containers_running)
const stopped = computed(() =>
  Math.max(0, props.status.containers_total - props.status.containers_running),
)

async function load() {
  if (loading.value) return
  loading.value = true
  error.value = ''
  try {
    host.value = await getDockerHost()
  } catch (e) {
    error.value = describeDockerError(e)
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <UiCard class="engine" role="group" aria-labelledby="docker-engine-title">
    <div class="engine-body">
      <header class="head">
        <div class="head-title">
          <h2 id="docker-engine-title">整体情况</h2>
          <DockerNote title="整体情况">
            <p>
              daemon 自己报告的版本、驱动、根目录与资源数量；磁盘占用来自
              <code>system df</code>，数据量大时可能稍慢。
            </p>
          </DockerNote>
        </div>
        <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
      </header>

      <UiAlert v-if="error" type="error" title="Engine 信息读取失败">
        {{ error }}
      </UiAlert>

      <p v-else-if="!engine && host && (!host.installed || !host.daemon_running)" class="hint">
        <template v-if="!host.installed">Docker 未安装，安装完成后这里会显示 Engine 信息。</template>
        <template v-else>守护进程未响应，Engine 信息暂不可用。</template>
        <span v-if="host.engine_error" class="inline-error">（{{ host.engine_error }}）</span>
      </p>
      <!-- Reading is the one state that is not a sentence in the card: it is Arco's spin, whose tip
           keeps the words (and the daemon's own error beside them, as before). -->
      <UiSpin v-else-if="!engine" :tip="readingTip" />

      <div v-else class="columns">
        <section class="col">
          <h3 class="sub-title">Docker Engine</h3>
          <dl class="facts">
            <div v-for="item in facts" :key="item.label" class="fact">
              <dt>{{ item.label }}</dt>
              <dd :class="{ mono: item.mono }" :title="item.value">{{ item.value }}</dd>
            </div>
          </dl>
        </section>

        <section class="col">
          <h3 class="sub-title">
            磁盘占用
            <UiTag v-if="!df" size="small" color="orange">不可用</UiTag>
          </h3>
          <p v-if="engine.system_df_error" class="hint">{{ engine.system_df_error }}</p>
          <template v-if="df">
            <div class="split-bar" role="img" :aria-label="diskLabel">
              <svg class="split-svg" viewBox="0 0 100 8" preserveAspectRatio="none" aria-hidden="true">
                <rect
                  v-for="segment in diskSegments"
                  :key="segment.key"
                  :x="segment.x"
                  y="0"
                  :width="segment.width"
                  height="8"
                  :class="`seg-${segment.key}`"
                />
              </svg>
            </div>
            <ul class="legend">
              <li v-for="kind in diskKinds" :key="kind.key">
                <i class="swatch" :class="`seg-${kind.key}`" aria-hidden="true" />
                {{ kind.label }} {{ formatBytes(kind.size) }}
              </li>
            </ul>
            <ul v-if="diskExtra.length" class="legend legend-extra">
              <li v-for="item in diskExtra" :key="item.label">
                {{ item.label }} {{ formatBytes(item.size) }}
              </li>
            </ul>
          </template>

          <h3 class="sub-title status-title">容器状态</h3>
          <div class="status-row">
            <UiTag size="small" color="green">{{ `运行中 ${running}` }}</UiTag>
            <UiTag size="small" color="gray">{{ `已停止 ${stopped}` }}</UiTag>
          </div>
        </section>
      </div>
    </div>
  </UiCard>
</template>

<style scoped>
.engine {
  flex: 0 0 auto;
}

.engine-body {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-12);
}

.head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-8);
}

.head-title {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.head h2 {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.inline-error {
  color: rgb(var(--danger-6));
}

/* Wide screens: the facts take the room they need, the disk column the rest. */
.columns {
  display: grid;
  grid-template-columns: minmax(0, 1.9fr) minmax(0, 1fr);
  gap: var(--sp-16);
  align-items: start;
}

.col {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.sub-title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin: 0;
  font-size: var(--fs-body);
  font-weight: 600;
}

.status-title {
  margin-top: var(--sp-8);
}

.facts {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: var(--sp-8);
  margin: 0;
}

.fact {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-1);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-1);
}

.fact dt {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.fact dd {
  margin: 0;
  overflow: hidden;
  color: var(--color-text-1);
  font-size: var(--fs-body);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.split-bar {
  height: var(--sp-8);
  overflow: hidden;
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-2);
}

.split-svg {
  display: block;
  width: 100%;
  height: 100%;
}

/* One colour per kind, shared by the bar segment (fill) and its legend swatch
   (background), so a segment can never be paired with the wrong legend entry. */
.seg-images {
  --seg-color: rgb(var(--primary-6));
}

.seg-containers {
  --seg-color: var(--color-text-3);
}

.seg-volumes {
  --seg-color: var(--color-text-4);
}

.split-svg rect {
  fill: var(--seg-color);
}

.legend {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-12);
  margin: 0;
  padding: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  list-style: none;
}

.legend li {
  display: inline-flex;
  min-width: 0;
  align-items: center;
  gap: var(--sp-4);
}

/* 合计 / 可回收 / 构建缓存：同一组数字的第二行，弱一档，不带色块。 */
.legend-extra {
  margin-top: var(--sp-8);
  font-size: var(--fs-hint);
}

.swatch {
  width: var(--sp-8);
  height: var(--sp-8);
  flex: 0 0 var(--sp-8);
  border-radius: var(--border-radius-small);
  background: var(--seg-color);
}

.status-row {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
}

@media (max-width: 1180px) {
  .columns {
    grid-template-columns: minmax(0, 1fr);
  }

  .facts {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
