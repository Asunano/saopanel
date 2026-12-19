<script setup lang="ts">
// One page, label left and control right: the labels line up in a 120px column
// so the operator reads a list of questions instead of a grid of boxes. The
// runtime is a normal row in this form, not a modal tab strip: the reference
// dialog has no top tabs, and a select keeps the decision next to its fields.
import { computed, ref, useId, watch } from 'vue'
import {
  UiButton,
  UiCard,
  UiCollapse,
  UiCollapseItem,
  UiFormItem,
  UiInput,
  UiSelect,
  UiTag,
  UiTextarea,
} from '../../../components/ui'
import type { SiteRuntime } from '../../../api/site'
import {
  RUNTIME_TABS,
  defaultRoot,
  parseDomains,
  withRuntime,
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

const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const fieldId = (name: string) => `site-form-${uid}-${name}`

// Arco's collapse reports the open items as a list of keys, so the advanced block is `['advanced']`
// while it is open. The watch below opens it for the same reason it did before: a field the operator
// cannot see is one they cannot fix.
const advancedKeys = ref<string[]>([])
const domainCount = computed(() => parseDomains(model.value.domainsText).length)
const rootHint = computed(() => defaultRoot(props.webRoot, model.value.id))
const runtimeOptions = RUNTIME_TABS.map((item) => ({ label: item.title, value: item.key }))
const runtimeHint = computed(
  () => RUNTIME_TABS.find((item) => item.key === model.value.runtime)?.hint ?? '',
)
const advancedError = computed(() => !!props.errors.id || !!props.errors.templateVersion)

watch(advancedError, (hasError) => {
  if (hasError) advancedKeys.value = ['advanced']
})

function update<K extends keyof SiteFormState>(key: K, value: SiteFormState[K]) {
  model.value = { ...model.value, [key]: value }
}

// The derive button writes the path the placeholder promised: the form still
// validates it like a typed value, so a root outside web_root is refused either
// way.
function useDefaultRoot() {
  update('root', rootHint.value)
}

function chooseRuntime(value: string) {
  model.value = withRuntime(model.value, value as SiteRuntime)
}

function onIdInput(value: string) {
  update('id', String(value).toLowerCase())
  emit('id-input')
}
</script>

<template>
  <div class="site-form">
    <div class="form-row">
      <label class="row-label" :for="fieldId('domains')">
        域名
        <span class="required">必填</span>
        <span class="field-meta">{{ domainCount }}/16</span>
      </label>
      <span class="row-control">
        <UiTextarea
          :id="fieldId('domains')"
          :model-value="model.domainsText"
          :error="!!errors.domains"
          :auto-size="{ minRows: 3, maxRows: 6 }"
          placeholder="example.com 或 106.52.84.51&#10;www.example.com"
          :aria-invalid="!!errors.domains"
          @update:model-value="update('domainsText', $event)"
        />
        <span class="hint">每行一个域名或 IPv4 地址；第一个作为主域名。支持逗号或空格分隔。</span>
        <span v-if="errors.domains" class="field-error">{{ errors.domains }}</span>
      </span>
    </div>

    <div class="form-row">
      <label class="row-label" :for="fieldId('name')">备注</label>
      <span class="row-control">
        <UiInput
          :id="fieldId('name')"
          :model-value="model.name"
          placeholder="留空则使用站点标识"
          aria-label="备注"
          @update:model-value="update('name', $event)"
        />
        <span class="hint">用于列表中辨识，不影响域名访问。</span>
      </span>
    </div>

    <UiFormItem label="运行环境" class="form-row runtime-row">
      <div class="row-control">
        <UiSelect
          :model-value="model.runtime"
          :options="runtimeOptions"
          aria-label="运行环境"
          @update:model-value="(v) => chooseRuntime(String(v))"
        />
        <span class="hint">{{ runtimeHint }}</span>
      </div>
    </UiFormItem>

    <div class="form-row">
      <label class="row-label" :for="fieldId('root')">根目录</label>
      <div class="row-control">
        <div class="row-inline">
          <UiInput
            :id="fieldId('root')"
            :model-value="model.root"
            class="row-input"
            :error="!!errors.root"
            :placeholder="rootHint"
            aria-label="根目录"
            :aria-invalid="!!errors.root"
            @update:model-value="update('root', $event)"
          />
          <UiButton size="small" @click="useDefaultRoot">默认路径</UiButton>
        </div>
        <span class="hint">只能位于 {{ webRoot }} 下；“默认路径”会填入 {{ rootHint }}。</span>
        <span v-if="errors.root" class="field-error">{{ errors.root }}</span>
      </div>
    </div>

    <div class="form-row">
      <span class="row-label">证书</span>
      <div class="row-control">
        <span class="hint">
          {{
            isEdit
              ? '证书在「证书」Tab 查看、申请或续期；强制 HTTPS 与 HSTS 也在那里设置。'
              : '创建后到「证书」Tab 申请；这个表单不签发证书。'
          }}
        </span>
      </div>
    </div>

    <slot name="database" />

    <div v-if="model.runtime === 'php'" class="form-row">
      <label class="row-label" :for="fieldId('php-version')">
        PHP 版本
        <span class="required">必填</span>
      </label>
      <span class="row-control">
        <UiInput
          :id="fieldId('php-version')"
          :model-value="model.phpVersion"
          :error="!!errors.phpVersion"
          placeholder="8.3"
          :aria-invalid="!!errors.phpVersion"
          @update:model-value="update('phpVersion', $event)"
        />
        <span class="hint">需先在应用商店安装对应 PHP-FPM。</span>
        <span v-if="errors.phpVersion" class="field-error">{{ errors.phpVersion }}</span>
      </span>
    </div>

    <div v-if="model.runtime === 'proxy'" class="form-row">
      <label class="row-label" :for="fieldId('upstream')">
        上游地址
        <span class="required">必填</span>
      </label>
      <span class="row-control">
        <UiInput
          :id="fieldId('upstream')"
          :model-value="model.upstream"
          :error="!!errors.upstream"
          placeholder="https://example.com/、127.0.0.1:9000 或 unix:/run/app.sock"
          :aria-invalid="!!errors.upstream"
          @update:model-value="update('upstream', $event)"
        />
        <span class="hint">支持 http:// 或 https:// 地址（可带路径），也可填 host:port 或 unix:/path；是否响应可在创建后探测。</span>
        <span v-if="errors.upstream" class="field-error">{{ errors.upstream }}</span>
      </span>
    </div>

    <UiCard class="advanced" flush>
      <!-- The advanced block is a disclosure. Arco's collapse replaces the native details element:
           UiCollapseItem gives its header the Enter/Space a native summary answered, and the open state is
           v-model:active-key instead of the element's own `open`. The chevron is Arco's expand icon. -->
      <UiCollapse v-model:active-key="advancedKeys" :bordered="false">
        <UiCollapseItem value="advanced">
          <template #header>
            <!-- One flex row inside Arco's title box: the old summary was a flex row, and an inline
                 title would run the labels together. The id tag is Arco's `extra` slot, which is
                 where the header's right edge is. -->
            <span class="advanced-head">
              <span class="advanced-title">高级设置</span>
              <span class="advanced-hint">站点标识、分类、模板版本</span>
            </span>
          </template>
          <template #extra>
            <UiTag class="advanced-id" size="small" color="gray">
              {{ model.id || '自动生成' }}
            </UiTag>
          </template>
          <div class="advanced-grid">
            <div class="form-row">
              <label class="row-label" :for="fieldId('id')">
                站点标识
                <span v-if="isEdit" class="field-meta">已锁定</span>
              </label>
              <span class="row-control">
                <UiInput
                  :id="fieldId('id')"
                  :model-value="model.id"
                  :disabled="isEdit"
                  :error="!!errors.id"
                  placeholder="自动生成"
                  :aria-invalid="!!errors.id"
                  @update:model-value="onIdInput"
                />
                <span class="hint">默认与主域名一致（如 www.baidu.com 或 106.52.84.51）；作为配置文件名，编辑已有站点时不可修改。</span>
                <span v-if="errors.id" class="field-error">{{ errors.id }}</span>
              </span>
            </div>
            <div class="form-row">
              <label class="row-label" :for="fieldId('category')">分类</label>
              <span class="row-control">
                <UiInput
                  :id="fieldId('category')"
                  :model-value="model.category"
                  placeholder="默认分类"
                  :max-length="64"
                  @update:model-value="update('category', $event)"
                />
                <span class="hint">用于按业务类型归组，最多 64 个字符。</span>
              </span>
            </div>
            <div class="form-row">
              <label class="row-label" :for="fieldId('template-version')">模板版本</label>
              <span class="row-control">
                <UiInput
                  :id="fieldId('template-version')"
                  type="number"
                  :input-attrs="{ min: 1 }"
                  :model-value="model.templateVersion"
                  :error="!!errors.templateVersion"
                  :aria-invalid="!!errors.templateVersion"
                  @update:model-value="update('templateVersion', String($event))"
                />
                <span v-if="errors.templateVersion" class="field-error">
                  {{ errors.templateVersion }}
                </span>
              </span>
            </div>
            <div class="form-row">
              <span class="row-label">配置目录</span>
              <div class="row-control">
                <code>{{ confDir || '由节点决定' }}</code>
                <span class="hint">保存后由节点校验并 reload nginx。</span>
              </div>
            </div>
          </div>
        </UiCollapseItem>
      </UiCollapse>
    </UiCard>
  </div>
</template>

<style scoped>
.site-form { display: flex; flex-direction: column; gap: var(--sp-16); }
/* Label column, field column. The 120px rail is the same width on every row. */
.form-row { display: grid; grid-template-columns: var(--size-120) minmax(0, 1fr); align-items: start; gap: var(--sp-4) var(--sp-16); }
.row-label { display: flex; flex-wrap: wrap; align-items: center; gap: var(--sp-4); padding-top: var(--sp-4); color: var(--color-text-2); font-size: var(--fs-hint); }
.runtime-row { grid-template-columns: var(--size-120) minmax(0, 1fr); }
.runtime-row :deep(label) { color: var(--color-text-2); font-size: var(--fs-hint); font-weight: normal; }
.row-control { display: flex; min-width: 0; flex-direction: column; gap: var(--sp-4); }
.row-inline { display: flex; min-width: 0; align-items: center; gap: var(--sp-8); }
.row-input { flex: 1 1 auto; min-width: 0; }
.required { color: rgb(var(--danger-6)); }
.field-meta { color: var(--color-text-3); font-size: var(--fs-hint); }
.hint, .field-error { font-size: var(--fs-hint); }
.hint { color: var(--color-text-3); }
.field-error { color: rgb(var(--danger-6)); }
.advanced-head { display: flex; min-width: 0; flex: 1 1 auto; align-items: center; gap: var(--sp-8); }
.advanced-title { font-size: var(--fs-body); }
.advanced-hint { min-width: 0; overflow: hidden; color: var(--color-text-3); font-size: var(--fs-hint); text-overflow: ellipsis; white-space: nowrap; }
.advanced-grid { display: flex; flex-direction: column; gap: var(--sp-12); padding: var(--sp-12); }
.advanced code { color: var(--color-text-2); font-size: var(--fs-hint); overflow-wrap: anywhere; }
@media (max-width: 640px) {
  .form-row { grid-template-columns: minmax(0, 1fr); }
  .row-label { padding-top: 0; }
  .advanced-hint { display: none; }
}
</style>
