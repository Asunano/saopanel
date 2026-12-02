<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { UiButton, UiInput, UiTextarea } from '../../../components/ui'
import {
  RUNTIME_OPTIONS,
  defaultRoot,
  parseDomains,
  type SiteFormErrors,
  type SiteFormState,
} from './siteForm'

const model = defineModel<SiteFormState>({ required: true })
const props = withDefaults(
  defineProps<{
    errors: SiteFormErrors
    isEdit: boolean
    webRoot: string
    confDir?: string
  }>(),
  { confDir: '' },
)
const emit = defineEmits<{ (e: 'id-input'): void }>()

const advanced = ref(false)
const domainCount = computed(() => parseDomains(model.value.domainsText).length)
const rootHint = computed(() => `留空自动创建 ${defaultRoot(props.webRoot, model.value.id)}`)
const runtimeHint = computed(
  () => RUNTIME_OPTIONS.find((item) => item.value === model.value.runtime)?.hint ?? '',
)
const advancedError = computed(() => !!props.errors.id || !!props.errors.templateVersion)

watch(advancedError, (hasError) => {
  if (hasError) advanced.value = true
})

function update<K extends keyof SiteFormState>(key: K, value: SiteFormState[K]) {
  model.value = { ...model.value, [key]: value }
}

function chooseRuntime(value: SiteFormState['runtime']) {
  update('runtime', value)
  if (value === 'php' && !model.value.phpVersion) update('phpVersion', '8.3')
}

function onAdvancedToggle(event: Event) {
  advanced.value = (event.currentTarget as HTMLDetailsElement).open
}

function onIdInput(value: string) {
  update('id', String(value).toLowerCase())
  emit('id-input')
}
</script>

<template>
  <div class="site-form">
    <label class="field field-full">
      <span class="field-label">
        域名
        <span class="required">必填</span>
        <span class="field-meta">{{ domainCount }}/16</span>
      </span>
      <UiTextarea
        :model-value="model.domainsText"
        :status="errors.domains ? 'error' : undefined"
        :auto-size="{ minRows: 3, maxRows: 6 }"
        placeholder="example.com&#10;www.example.com"
        :aria-invalid="!!errors.domains"
        @update:model-value="update('domainsText', $event)"
      />
      <span class="hint">每行一个域名；第一个作为主域名。支持逗号或空格分隔。</span>
      <span v-if="errors.domains" class="field-error">{{ errors.domains }}</span>
    </label>

    <div class="field">
      <span class="field-label">运行环境</span>
      <div class="runtime-group" role="group" aria-label="运行环境">
        <UiButton
          v-for="item in RUNTIME_OPTIONS"
          :key="item.value"
          size="small"
          :type="model.runtime === item.value ? 'primary' : 'secondary'"
          :aria-pressed="model.runtime === item.value"
          @click="chooseRuntime(item.value)"
        >
          {{ item.label }}
        </UiButton>
      </div>
      <span class="hint">{{ runtimeHint }}</span>
    </div>

    <label class="field">
      <span class="field-label">分类</span>
      <UiInput
        :model-value="model.category"
        placeholder="默认分类"
        maxlength="64"
        @update:model-value="update('category', $event)"
      />
      <span class="hint">用于按业务类型归组，最多 64 个字符。</span>
    </label>

    <label class="field">
      <span class="field-label">根目录</span>
      <UiInput
        :model-value="model.root"
        :status="errors.root ? 'error' : undefined"
        :placeholder="rootHint"
        :aria-invalid="!!errors.root"
        @update:model-value="update('root', $event)"
      />
      <span class="hint">只能位于 {{ webRoot }} 下；已有文件不会改动。</span>
      <span v-if="errors.root" class="field-error">{{ errors.root }}</span>
    </label>

    <label v-if="model.runtime === 'php'" class="field">
      <span class="field-label">
        PHP 版本
        <span class="required">必填</span>
      </span>
      <UiInput
        :model-value="model.phpVersion"
        :status="errors.phpVersion ? 'error' : undefined"
        placeholder="8.3"
        :aria-invalid="!!errors.phpVersion"
        @update:model-value="update('phpVersion', $event)"
      />
      <span class="hint">需先在应用商店安装对应 PHP-FPM。</span>
      <span v-if="errors.phpVersion" class="field-error">{{ errors.phpVersion }}</span>
    </label>

    <label v-if="model.runtime === 'proxy'" class="field field-full">
      <span class="field-label">
        上游地址
        <span class="required">必填</span>
      </span>
      <UiInput
        :model-value="model.upstream"
        :status="errors.upstream ? 'error' : undefined"
        placeholder="127.0.0.1:9000 或 unix:/run/app.sock"
        :aria-invalid="!!errors.upstream"
        @update:model-value="update('upstream', $event)"
      />
      <span class="hint">只接受 host:port 或 unix:/path；是否响应可在创建后探测。</span>
      <span v-if="errors.upstream" class="field-error">{{ errors.upstream }}</span>
    </label>

    <details class="advanced field-full" :open="advanced" @toggle="onAdvancedToggle">
      <summary>
        <span class="chevron" aria-hidden="true" />
        <span class="advanced-title">高级设置</span>
        <span class="advanced-hint">站点标识、显示名称、模板版本</span>
        <code class="advanced-id">{{ model.id || '自动生成' }}</code>
      </summary>
      <div class="advanced-grid">
        <label class="field">
          <span class="field-label">
            站点标识
            <span v-if="isEdit" class="field-meta">已锁定</span>
          </span>
          <UiInput
            :model-value="model.id"
            :disabled="isEdit"
            :status="errors.id ? 'error' : undefined"
            placeholder="自动生成"
            :aria-invalid="!!errors.id"
            @update:model-value="onIdInput"
          />
          <span class="hint">作为配置文件名；编辑已有站点时不可修改。</span>
          <span v-if="errors.id" class="field-error">{{ errors.id }}</span>
        </label>
        <label class="field">
          <span class="field-label">显示名称</span>
          <UiInput
            :model-value="model.name"
            placeholder="留空则使用站点标识"
            @update:model-value="update('name', $event)"
          />
          <span class="hint">用于列表中辨识，不影响域名访问。</span>
        </label>
        <label class="field">
          <span class="field-label">模板版本</span>
          <UiInput
            type="number"
            min="1"
            :model-value="model.templateVersion"
            :status="errors.templateVersion ? 'error' : undefined"
            :aria-invalid="!!errors.templateVersion"
            @update:model-value="update('templateVersion', String($event))"
          />
          <span v-if="errors.templateVersion" class="field-error">
            {{ errors.templateVersion }}
          </span>
        </label>
        <div class="field advanced-note">
          <span class="field-label">配置目录</span>
          <code>{{ confDir || '由节点决定' }}</code>
          <span class="hint">保存后由节点校验并 reload nginx。</span>
        </div>
      </div>
    </details>
  </div>
</template>

<style scoped>
.site-form {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--sp-16);
}

.field {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.field-full {
  grid-column: 1 / -1;
}

.field-label {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.required {
  color: rgb(var(--danger-6));
}

.field-meta {
  margin-left: auto;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.runtime-group {
  display: flex;
  min-height: var(--control-height);
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4);
}

.hint,
.field-error {
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
}

.field-error {
  color: rgb(var(--danger-6));
}

.advanced {
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.advanced summary {
  display: flex;
  min-height: var(--control-height);
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-8) var(--sp-12);
  color: var(--color-text-2);
  cursor: pointer;
  list-style: none;
}

.advanced summary::-webkit-details-marker {
  display: none;
}

.chevron {
  width: var(--sp-8);
  height: var(--sp-8);
  border-right: 1px solid currentColor;
  border-bottom: 1px solid currentColor;
  transform: rotate(-45deg);
  transition: transform 0.15s ease;
}

.advanced[open] .chevron {
  transform: rotate(45deg);
}

.advanced-title {
  font-size: var(--fs-body);
}

.advanced-hint {
  min-width: 0;
  overflow: hidden;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.advanced-id {
  margin-left: auto;
  padding: 0 var(--sp-8);
  border-radius: var(--border-radius-small);
  background: var(--color-fill-2);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.advanced-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--sp-16);
  padding: var(--sp-12);
  border-top: 1px solid var(--color-border-2);
}

.advanced-note code {
  overflow-wrap: anywhere;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

@media (max-width: 640px) {
  .site-form,
  .advanced-grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .field-full {
    grid-column: auto;
  }

  .advanced-hint {
    display: none;
  }
}
</style>
