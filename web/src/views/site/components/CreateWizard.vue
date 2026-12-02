<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { UiAlert, UiButton, UiModal, toast } from '../../../components/ui'
import { previewSite, saveSite, SiteError, type Site } from '../../../api/site'
import { domainWarnings } from '../format'
import PreviewDialog from './PreviewDialog.vue'
import SiteFormFields from './SiteFormFields.vue'
import {
  formFromSite,
  newSiteForm,
  nextSiteId,
  parseDomains,
  payloadFromForm,
  validateSiteForm,
  type SiteFormState,
} from './siteForm'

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

const form = ref<SiteFormState>(newSiteForm())
const attempted = ref(false)
const idTouched = ref(false)
const saving = ref(false)
const previewing = ref(false)
const formError = ref('')
const previewError = ref('')
const previewConf = ref('')
const previewOpen = ref(false)

const isEdit = computed(() => !!props.site?.created_at)
const takenIds = computed(() => new Set(props.sites.map((site) => site.id)))
const validation = computed(() =>
  validateSiteForm(form.value, { webRoot: props.webRoot }),
)
const errors = computed(() => (attempted.value ? validation.value : {}))
const warnings = computed(() => {
  const out = domainWarnings(parseDomains(form.value.domainsText), props.sites, props.site?.id)
  if (props.site?.conflict) out.push(props.site.conflict)
  return out
})

watch(
  () => props.visible,
  (open) => {
    if (!open) return
    form.value = props.site ? formFromSite(props.site) : newSiteForm()
    attempted.value = false
    idTouched.value = !!props.site
    formError.value = ''
    previewError.value = ''
    previewConf.value = ''
    previewOpen.value = false
    if (!props.site) syncAutoId()
  },
)

watch([() => form.value.domainsText, () => form.value.name], syncAutoId)

function syncAutoId() {
  if (isEdit.value || idTouched.value) return
  const domains = parseDomains(form.value.domainsText)
  const source = domains[0] || form.value.name.trim()
  const next = nextSiteId(source, takenIds.value)
  if (form.value.id !== next) form.value = { ...form.value, id: next }
}

function onIdInput() {
  idTouched.value = true
}

function validateForSubmit(): boolean {
  attempted.value = true
  formError.value = ''
  return Object.keys(validation.value).length === 0
}

function errorText(error: unknown): string {
  return error instanceof SiteError ? `${error.code}: ${error.message}` : String(error)
}

async function preview() {
  if (!validateForSubmit()) return
  previewing.value = true
  previewError.value = ''
  previewConf.value = ''
  try {
    previewConf.value = await previewSite(payloadFromForm(form.value, props.site))
    previewOpen.value = true
  } catch (error) {
    previewError.value = errorText(error)
  } finally {
    previewing.value = false
  }
}

async function submit() {
  if (!validateForSubmit()) return
  saving.value = true
  try {
    const res = await saveSite(payloadFromForm(form.value, props.site))
    for (const warning of res.warnings ?? []) toast.warning(warning)
    toast.success(isEdit.value ? '站点已更新' : '站点已创建')
    if (isEdit.value) emit('saved', res.site)
    else emit('created', res.site)
    saving.value = false
    close()
  } catch (error) {
    formError.value = errorText(error)
  } finally {
    saving.value = false
  }
}

function close() {
  if (saving.value) return
  previewOpen.value = false
  emit('update:visible', false)
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="isEdit ? `编辑站点：${site?.name || site?.id || ''}` : '新建站点'"
    :width="720"
    @cancel="close"
  >
    <div class="dialog-body">
      <UiAlert v-if="formError" type="error">{{ formError }}</UiAlert>
      <UiAlert v-if="previewError" type="error">{{ previewError }}</UiAlert>
      <UiAlert v-if="attempted && Object.keys(errors).length" type="error">
        请检查表单中标红的字段。
      </UiAlert>
      <UiAlert v-for="warning in warnings" :key="warning" type="warning">
        {{ warning }}
      </UiAlert>

      <SiteFormFields
        v-model="form"
        :errors="errors"
        :is-edit="isEdit"
        :web-root="webRoot"
        :conf-dir="confDir"
        @id-input="onIdInput"
      />
    </div>

    <template #footer>
      <div class="dialog-footer">
        <span class="footer-hint">保存后校验配置并 reload nginx；失败自动回滚。</span>
        <div class="footer-actions">
          <UiButton :loading="previewing" :disabled="saving" @click="preview">
            预览配置
          </UiButton>
          <UiButton :disabled="saving || previewing" @click="close">取消</UiButton>
          <UiButton
            type="primary"
            :loading="saving"
            :disabled="previewing"
            @click="submit"
          >
            {{ isEdit ? '保存更改' : '创建站点' }}
          </UiButton>
        </div>
      </div>
    </template>
  </UiModal>

  <PreviewDialog
    v-model:visible="previewOpen"
    title="将要写入的 nginx 配置"
    :conf="previewConf"
    :warnings="warnings"
    :error="previewError"
  />
</template>

<style scoped>
.dialog-body {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.dialog-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-16);
}

.footer-hint {
  min-width: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.footer-actions {
  display: flex;
  flex-shrink: 0;
  gap: var(--sp-8);
}

@media (max-width: 640px) {
  .dialog-footer {
    align-items: stretch;
    flex-direction: column;
    gap: var(--sp-8);
  }

  .footer-actions {
    justify-content: flex-end;
  }
}
</style>
