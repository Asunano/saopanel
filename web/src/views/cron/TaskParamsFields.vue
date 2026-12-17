<script setup lang="ts">
// The type-specific half of the task form. Keeping it in one component means
// the dialog owns the common fields (id, expression, timeout) and this file
// owns exactly the questions each task type asks.

import { computed, ref, watch } from 'vue'
import { UiInput, UiSelect, UiSwitch, UiTextarea } from '../../components/ui'
import { listSites, type Site } from '../../api/site'
import type { CronParams, CronPresets, TaskType } from '../../api/cron'

const props = defineProps<{ type: TaskType; presets: CronPresets }>()
const params = defineModel<CronParams>('params', { required: true })

const sites = ref<Site[]>([])
const sitesError = ref('')

async function loadSites() {
  if (sites.value.length > 0) return
  try {
    sites.value = (await listSites()).sites
    sitesError.value = ''
  } catch (e) {
    sitesError.value = e instanceof Error ? e.message : '站点列表读取失败'
  }
}

watch(
  () => props.type,
  (type) => {
    if (type === 'backup') void loadSites()
  },
  { immediate: true },
)

const siteOptions = computed(() =>
  sites.value.map((site) => ({ label: `${site.name || site.id} · ${site.root}`, value: site.root })),
)

const presetOptions = computed(() =>
  [
    { label: `数据库备份目录 · ${props.presets.database_backups}`, value: props.presets.database_backups },
    { label: `面板备份目录 · ${props.presets.backups}`, value: props.presets.backups },
  ].filter((option) => option.value),
)

const headersText = computed({
  get: () =>
    Object.entries(params.value.headers ?? {})
      .map(([name, value]) => `${name}: ${value}`)
      .join('\n'),
  set: (text: string) => {
    params.value.headers = parseHeaders(text)
  },
})

function parseHeaders(text: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const raw of text.split('\n')) {
    const line = raw.trim()
    const colon = line.indexOf(':')
    if (colon <= 0) continue
    out[line.slice(0, colon).trim()] = line.slice(colon + 1).trim()
  }
  return out
}

function setNumber(key: 'keep' | 'expect_status' | 'older_than_days', value: string | number) {
  const n = Number(value)
  params.value = { ...params.value, [key]: Number.isFinite(n) ? n : 0 }
}

function pickSite(path: string | number) {
  params.value = { ...params.value, source: String(path) }
}
</script>

<template>
  <div v-if="type === 'shell'" class="group">
    <p class="hint">
      Shell 任务的命令在上方“命令”字段填写。命令由调度器拆成 argv，不经过 shell：
      管道、重定向与通配符都不会生效。
    </p>
  </div>

  <div v-else-if="type === 'backup'" class="group">
    <div v-if="siteOptions.length > 0" class="field" role="group" aria-labelledby="cron-backup-site-label">
      <span id="cron-backup-site-label">从站点选择</span>
      <UiSelect
        :model-value="params.source"
        :options="siteOptions"
        aria-label="从站点选择"
        placeholder="选择站点根目录"
        @update:model-value="(v) => pickSite(String(v))"
      />
    </div>
    <div class="field" role="group" aria-labelledby="cron-backup-preset-label">
      <span id="cron-backup-preset-label">快捷目标</span>
      <UiSelect
        model-value=""
        :options="presetOptions"
        aria-label="快捷目标"
        placeholder="选择数据库或面板备份目录"
        @update:model-value="(v) => pickSite(String(v))"
      />
    </div>
    <label class="field">
      <span>源目录</span>
      <UiInput v-model="params.source" :placeholder="presets.web_root" />
    </label>
    <label class="field">
      <span>备份目录</span>
      <UiInput v-model="params.dest" :placeholder="presets.backups" />
    </label>
    <div class="row">
      <label class="field grow">
        <span>保留份数</span>
        <UiInput
          :model-value="params.keep"
          type="number"
          :input-attrs="{ min: 1, max: 30 }"
          @update:model-value="(v: string) => setNumber('keep', v)"
        />
      </label>
      <label class="field grow">
        <span>文件名前缀</span>
        <UiInput v-model="params.prefix" placeholder="默认取源目录名" />
      </label>
    </div>
    <p class="hint">
      每次运行生成一个 <code>.tar.gz</code>，只清理同前缀的旧归档。数据库备份选择
      “数据库备份目录”（由数据库模块生成的逻辑备份），或把站点与数据库的组合交给站点模块的备份功能。
    </p>
    <p v-if="sitesError" class="hint warn">站点列表不可用：{{ sitesError }}（仍可手动填写路径）</p>
  </div>

  <div v-else-if="type === 'url'" class="group">
    <label class="field">
      <span>URL</span>
      <UiInput v-model="params.url" placeholder="https://example.com/health" />
    </label>
    <div class="row">
      <label class="field grow">
        <span>方法</span>
        <UiSelect
          v-model="params.method"
          aria-label="请求方法"
          :options="[
            { label: 'GET', value: 'GET' },
            { label: 'HEAD', value: 'HEAD' },
            { label: 'POST', value: 'POST' },
          ]"
        />
      </label>
      <label class="field grow">
        <span>期望状态码</span>
        <UiInput
          :model-value="params.expect_status"
          type="number"
          :input-attrs="{ min: 100, max: 599 }"
          @update:model-value="(v: string) => setNumber('expect_status', v)"
        />
      </label>
    </div>
    <label class="field">
      <span>响应包含关键字（可选）</span>
      <UiInput v-model="params.expect_contains" placeholder="healthy" />
    </label>
    <label class="field">
      <span>请求头（每行一条 <code>Name: value</code>）</span>
      <UiTextarea v-model="headersText" :auto-size="{ minRows: 2, maxRows: 5 }" placeholder="Authorization: Bearer ..." />
    </label>
    <label v-if="params.method === 'POST'" class="field">
      <span>请求体（最多 8KB）</span>
      <UiTextarea v-model="params.body" :auto-size="{ minRows: 2, maxRows: 5 }" />
    </label>
    <div class="row">
      <UiSwitch v-model="params.allow_private" size="small" aria-label="允许访问内网或回环地址" />
      <span>允许访问内网/回环地址</span>
    </div>
    <p class="hint">
      默认拒绝 loopback、私有地址、链路本地与云元数据地址；开启后仍拒绝元数据地址。
      超时使用下方的任务超时（默认 30 秒）。
    </p>
  </div>

  <div v-else-if="type === 'log'" class="group">
    <label class="field">
      <span>目录</span>
      <UiInput v-model="params.path" :placeholder="presets.logs" />
      <span class="hint">只允许面板日志目录与 /var/log 之下；符号链接不会被跟随。</span>
    </label>
    <div class="row">
      <label class="field grow">
        <span>文件名匹配</span>
        <UiInput v-model="params.pattern" placeholder="*.log" />
      </label>
      <label class="field grow">
        <span>早于（天）</span>
        <UiInput
          :model-value="params.older_than_days"
          type="number"
          :input-attrs="{ min: 1, max: 3650 }"
          @update:model-value="(v: string) => setNumber('older_than_days', v)"
        />
      </label>
    </div>
    <div class="row">
      <UiSwitch v-model="params.recursive" size="small" aria-label="包含子目录" />
      <span>包含子目录</span>
    </div>
    <div class="row">
      <UiSwitch v-model="params.dry_run" size="small" aria-label="仅演练（只记录将删除的文件）" />
      <span>仅演练（只记录将删除的文件）</span>
    </div>
  </div>

  <div v-else class="group">
    <p class="hint">
      数据库备份任务由节点创建备份目录行并调用打包的 mysqldump / pg_dumpall。
      填 database_id 备份单个库；填 app_id 或 server_id 备份整个实例。
    </p>
    <label class="field">
      <span>数据库 ID（单库）</span>
      <UiInput v-model="params.database_id" placeholder="可留空" />
    </label>
    <div class="row">
      <label class="field grow">
        <span>应用 ID（整实例）</span>
        <UiInput v-model="params.app_id" placeholder="例如 mariadb" />
      </label>
      <label class="field grow">
        <span>服务器 ID（整实例）</span>
        <UiInput v-model="params.server_id" placeholder="例如 mariadb" />
      </label>
    </div>
    <label class="field">
      <span>保留份数</span>
      <UiInput
        :model-value="params.keep"
        type="number"
        :input-attrs="{ min: 1, max: 30 }"
        @update:model-value="(v: string) => setNumber('keep', v)"
      />
    </label>
    <p class="hint">保留策略只清理本任务创建（名称以 cron- 开头）的归档，手动备份不会被删除。</p>
  </div>
</template>

<style scoped>
.group {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  font-size: var(--fs-hint);
  color: var(--color-text-2);
}

.grow {
  flex: 1;
  min-width: 0;
}

.row {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.6;
}

.warn {
  color: rgb(var(--warning-6));
}
</style>
