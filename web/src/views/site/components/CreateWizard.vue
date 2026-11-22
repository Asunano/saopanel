<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { UiAlert, UiButton, UiInput, UiModal, UiSelect, UiTag, UiTextarea, toast } from '../../../components/ui'
import { previewSite, saveSite, SiteError, type Site, type SiteRuntime } from '../../../api/site'
import { domainWarnings } from '../format'
import PreviewDialog from './PreviewDialog.vue'

const props = withDefaults(
  defineProps<{
    visible: boolean
    site?: Site | null
    sites?: Site[]
    webRoot?: string
    confDir?: string
  }>(),
  { site: null, sites: () => [], webRoot: '/www', confDir: '' },
)

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'created', site: Site): void
  (e: 'saved', site: Site): void
}>()

const step = ref(1)
const form = ref<Partial<Site>>({})
const domainsText = ref('')
const previewConf = ref('')
const previewError = ref('')
const previewing = ref(false)
const saving = ref(false)
const previewOpen = ref(false)

const isEdit = computed(() => !!props.site?.created_at)
const templateVersion = computed(() => form.value.template_version || 2)
const templateOptions = [
  { label: '静态站点 static', value: 'static' },
  { label: 'PHP 站点 php', value: 'php' },
  { label: '反向代理 proxy', value: 'proxy' },
]
const steps = [
  { n: 1, title: '域名' },
  { n: 2, title: '模板' },
  { n: 3, title: '确认' },
]

const warnings = computed(() => {
  const own = props.site?.id
  const out = domainWarnings(payload().domains ?? [], props.sites, own)
  if (props.site?.conflict) out.push(props.site.conflict)
  return out
})

watch(
  () => props.visible,
  (open) => {
    if (!open) return
    const s = props.site
    form.value = s
      ? { ...s, domains: [...s.domains], template_version: s.template_version || 1 }
      : { runtime: 'static', template: 'static', template_version: 2, listen: 80 }
    domainsText.value = (s?.domains ?? []).join('\n')
    step.value = 1
    previewConf.value = ''
    previewError.value = ''
  },
)

function payload(): Partial<Site> {
  const domains = domainsText.value
    .split(/[\s,]+/)
    .map((value) => value.trim())
    .filter(Boolean)
  const runtime = (form.value.runtime ?? 'static') as SiteRuntime
  return {
    ...form.value,
    id: (form.value.id ?? '').trim(),
    domains,
    runtime,
    template: form.value.template || runtime,
    template_version: form.value.template_version || 2,
    listen: 80,
  }
}

function close() {
  emit('update:visible', false)
}

function chooseRuntime(value: string) {
  const runtime = value as SiteRuntime
  form.value.runtime = runtime
  form.value.template = runtime
  form.value.template_version = 2
  if (runtime === 'php' && !form.value.php_version) form.value.php_version = '8.3'
  previewConf.value = ''
}

function stepOne() {
  previewError.value = ''
  if (!form.value.id) {
    previewError.value = 'id_required: 请填写站点标识'
    return
  }
  if (!payload().domains?.length) {
    previewError.value = 'domain_required: 至少填写一个域名'
    return
  }
  step.value = 2
}

function stepTwo() {
  previewError.value = ''
  if (form.value.runtime === 'php' && !form.value.php_version) {
    previewError.value = 'template_var_missing: PHP 站点需要 PHP 版本'
    return
  }
  if (form.value.runtime === 'proxy' && !form.value.upstream) {
    previewError.value = 'template_var_missing: 反向代理需要上游地址'
    return
  }
  step.value = 3
  void preview()
}

async function preview() {
  previewError.value = ''
  previewing.value = true
  try {
    previewConf.value = await previewSite(payload())
  } catch (e) {
    previewConf.value = ''
    previewError.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    previewing.value = false
  }
}

async function submit() {
  previewError.value = ''
  saving.value = true
  try {
    const res = await saveSite(payload())
    for (const warning of res.warnings ?? []) toast.warning(warning)
    toast.success(isEdit.value ? '站点已更新' : '站点已创建')
    if (isEdit.value) emit('saved', res.site)
    else emit('created', res.site)
    close()
  } catch (e) {
    previewError.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <UiModal :visible="visible" :title="isEdit ? '编辑站点' : '新建站点'" :width="720" :footer="false" @cancel="close">
    <div class="wizard">
      <div class="steps">
        <UiTag v-for="s in steps" :key="s.n" :color="step === s.n ? 'arcoblue' : 'gray'" size="small">
          {{ s.n }} · {{ s.title }}
        </UiTag>
      </div>

      <UiAlert v-if="previewError" type="error">{{ previewError }}</UiAlert>

      <template v-if="step === 1">
        <label>
          站点标识
          <UiInput v-model="form.id" :disabled="isEdit" placeholder="blog" />
          <span class="hint">1-32 位小写字母、数字或连字符；它就是配置文件名</span>
        </label>
        <label>显示名称<UiInput v-model="form.name" placeholder="博客" /></label>
        <label>
          域名
          <UiTextarea
            v-model="domainsText"
            :auto-size="{ minRows: 2, maxRows: 6 }"
            placeholder="example.com&#10;www.example.com"
          />
          <span class="hint">每行一个，最多 16 个；第一个是探针使用的 Host</span>
        </label>
        <label>
          根目录
          <UiInput v-model="form.root" :placeholder="`留空则为 ${webRoot}/${form.id || 'blog'}`" />
          <span class="hint">只能建在 {{ webRoot }} 之下；已有文件不会改动</span>
        </label>
      </template>

      <template v-else-if="step === 2">
        <div class="field">
          <span>模板</span>
          <UiSelect :model-value="form.runtime || 'static'" :options="templateOptions" @change="chooseRuntime" />
        </div>
        <label v-if="form.runtime === 'php'">
          PHP 版本
          <UiInput v-model="form.php_version" placeholder="8.3" />
          <span class="hint">需先在应用商店安装 PHP-FPM；未安装时站点保留，请求返回 502</span>
        </label>
        <label v-if="form.runtime === 'proxy'">
          上游地址
          <UiInput v-model="form.upstream" placeholder="127.0.0.1:9000 或 unix:/run/app.sock" />
          <span class="hint">只接受 host:port 或 unix:/path；是否响应由探针检查</span>
        </label>
        <p class="hint">模板版本：{{ templateVersion }} · 配置文件目录：{{ confDir || '由服务器决定' }}</p>
      </template>

      <template v-else>
        <div class="summary">
          <span>标识：<code>{{ form.id }}</code></span>
          <span>模板：{{ form.template || form.runtime }}@{{ templateVersion }}</span>
          <span>域名：{{ payload().domains?.join(' ') || '—' }}</span>
          <span>根目录：{{ form.root || `${webRoot}/${form.id}` }}</span>
        </div>
        <UiAlert v-for="warning in warnings" :key="warning" type="warning">{{ warning }}</UiAlert>
        <p class="hint">保存前服务器会再检查域名、模板、输出大小；失败会保留旧站并返回错误码。</p>
        <div class="row">
          <UiButton size="small" :loading="previewing" @click="preview">刷新预览</UiButton>
          <UiButton size="small" :disabled="!previewConf" @click="previewOpen = true">放大预览</UiButton>
        </div>
        <pre v-if="previewConf" class="conf">{{ previewConf }}</pre>
        <p v-else-if="!previewing" class="hint">点击“刷新预览”查看将要写入的完整配置。</p>
      </template>

      <div class="actions">
        <UiButton @click="close">取消</UiButton>
        <UiButton v-if="step > 1" @click="step -= 1">上一步</UiButton>
        <UiButton v-if="step === 1" type="primary" @click="stepOne">下一步</UiButton>
        <UiButton v-if="step === 2" type="primary" @click="stepTwo">预览并继续</UiButton>
        <UiButton v-if="step === 3" type="primary" :loading="saving" @click="submit">保存并应用</UiButton>
      </div>
    </div>
  </UiModal>

  <PreviewDialog
    v-model:visible="previewOpen"
    title="将要写入的配置"
    :conf="previewConf"
    :warnings="warnings"
    :error="previewError"
  />
</template>

<style scoped>
.wizard {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.steps,
.row,
.actions {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-8);
}

.wizard label,
.wizard .field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  font-size: var(--fs-hint);
}

.summary {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4) var(--sp-16);
  font-size: var(--fs-hint);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.conf {
  max-height: 280px;
  overflow: auto;
  margin: 0;
  padding: var(--sp-12);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-2);
  font-size: var(--fs-hint);
  white-space: pre-wrap;
}
</style>
