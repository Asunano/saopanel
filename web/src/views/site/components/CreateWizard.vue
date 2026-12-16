<script setup lang="ts">
import { computed, ref, watch, type CSSProperties } from 'vue'
import { UiAlert, UiButton, UiModal, toast } from '../../../components/ui'
import { previewSite, saveSite, SiteError, type Site } from '../../../api/site'
import type { ManagedDatabase } from '../../../api/database'
import { domainWarnings } from '../format'
import PreviewDialog from './PreviewDialog.vue'
import SiteDatabaseFields from './SiteDatabaseFields.vue'
import SiteDatabaseOutcome from './SiteDatabaseOutcome.vue'
import SiteFormFields from './SiteFormFields.vue'
import { formFromSite, newSiteForm, nextSiteId, parseDomains } from './siteForm'
import { payloadFromForm, validateSiteForm, type SiteFormState } from './siteForm'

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
// A fixed modal frame is what keeps the footer put when the database branch or
// the advanced disclosure grows: only the body scrolls, never the whole dialog.
const modalStyle: CSSProperties = { height: 'min(760px, calc(100dvh - 48px))' }
const attempted = ref(false)
const idTouched = ref(false)
const saving = ref(false)
const previewing = ref(false)
const formError = ref('')
const previewError = ref('')
const previewConf = ref('')
const previewOpen = ref(false)

type DatabaseFailure = {
  site: Site
  database: ManagedDatabase | null
  error: string
  retryKind: 'create' | 'bind' | ''
}

const databaseFlow = ref<InstanceType<typeof SiteDatabaseFields> | null>(null)
const databaseBlocked = ref(false)
const databaseFailure = ref<DatabaseFailure | null>(null)
const createdSite = ref<Site | null>(null)
let createdEmitted = false

// The site type is the dialog's own tab strip; the tab list and the switch rule
// live in siteForm.ts so the form's arithmetic stays testable without a DOM.
// The copy drops the readonly marker Arco's items prop does not accept.

const isEdit = computed(() => !!props.site?.created_at)
const takenIds = computed(() => new Set(props.sites.map((site) => site.id)))
const validation = computed(() => validateSiteForm(form.value, { webRoot: props.webRoot }))
const errors = computed(() => (attempted.value ? validation.value : {}))
const showRecovery = computed(() => !!databaseFailure.value)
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
    databaseBlocked.value = false
    databaseFailure.value = null
    createdSite.value = null
    createdEmitted = false
    if (!props.site) syncAutoId()
  },
)

watch([() => form.value.domainsText, () => form.value.name], syncAutoId)

function syncAutoId() {
  if (isEdit.value || idTouched.value) return
  const domains = parseDomains(form.value.domainsText)
  const next = nextSiteId(domains[0] || form.value.name.trim(), takenIds.value)
  if (form.value.id !== next) form.value = { ...form.value, id: next }
}

function onIdInput() { idTouched.value = true }

function validateForSubmit(): boolean {
  attempted.value = true
  formError.value = ''
  return Object.keys(validation.value).length === 0
}

const databaseValid = () => databaseFlow.value?.validate() ?? true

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
  if (createdSite.value || !validateForSubmit() || !databaseValid()) return
  saving.value = true
  formError.value = ''
  let closeAfter = false
  try {
    const res = await saveSite(payloadFromForm(form.value, props.site))
    for (const warning of res.warnings ?? []) toast.warning(warning)
    if (isEdit.value) {
      toast.success('站点已更新')
      emit('saved', res.site)
      closeAfter = true
    } else {
      createdSite.value = res.site
      if (!databaseFlow.value?.shouldCreate()) {
        toast.success('站点已创建')
        closeAfter = true
      } else {
        await databaseFlow.value.createFor(res.site)
        if (!databaseFailure.value) {
          toast.success('站点和数据库已创建并绑定')
          closeAfter = true
        }
      }
    }
  } catch (error) {
    if (createdSite.value) {
      databaseFailure.value = {
        site: createdSite.value,
        database: null,
        error: `数据库操作失败：${errorText(error)}`,
        retryKind: 'create',
      }
    } else {
      formError.value = errorText(error)
    }
  } finally {
    saving.value = false
  }
  if (closeAfter) close()
}

async function retryDatabase() {
  if (!createdSite.value || saving.value) return
  saving.value = true
  try {
    await databaseFlow.value?.retry()
  } finally {
    saving.value = false
  }
  if (!databaseFailure.value) {
    toast.success('数据库已创建并绑定到站点')
    close()
  }
}

function emitCreatedOnce(site: Site) {
  if (!createdEmitted) { createdEmitted = true; emit('created', site) }
}

function close() {
  if (saving.value) return
  previewOpen.value = false
  if (createdSite.value) {
    if (databaseFailure.value) {
      toast.warning('站点已创建；数据库未完成，可在站点详情中继续处理')
    }
    emitCreatedOnce(createdSite.value)
  }
  emit('update:visible', false)
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="isEdit ? `编辑站点：${site?.name || site?.id || ''}` : '新建站点'"
    :width="880"
    title-align="center"
    :modal-style="modalStyle"
    @cancel="close"
  >
    <div class="dialog-body">
      <div v-show="!showRecovery" class="normal-body">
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
        >
          <!-- The optional database branch sits where the field order puts it:
             after the certificate row, before the runtime-specific one. -->
          <template #database>
            <SiteDatabaseFields
              v-if="!isEdit"
              ref="databaseFlow"
              :visible="visible"
              :site-id="form.id"
              @blocked-change="databaseBlocked = $event"
              @failure="databaseFailure = $event"
              @clear="databaseFailure = null"
            />
          </template>
        </SiteFormFields>
      </div>

      <SiteDatabaseOutcome
        v-if="databaseFailure"
        :site="databaseFailure.site"
        :database="databaseFailure.database"
        :error="databaseFailure.error"
      />
    </div>

    <template #footer>
      <div class="dialog-footer">
        <template v-if="databaseFailure">
          <span class="footer-hint">站点已保留；数据库操作可以稍后继续。</span>
          <div class="footer-actions">
            <UiButton :disabled="saving" @click="close">关闭</UiButton>
            <UiButton type="primary" :loading="saving" @click="retryDatabase">
              {{ databaseFailure.retryKind === 'bind' ? '重试绑定' : '重试建库' }}
            </UiButton>
          </div>
        </template>
        <template v-else>
          <div class="footer-rules">
            <span class="footer-hint">保存后校验配置并 reload nginx；失败自动回滚。</span>
            <UiButton
              type="text"
              size="small"
              :loading="previewing"
              :disabled="saving"
              @click="preview"
            >
              预览配置
            </UiButton>
          </div>
          <div class="footer-actions">
            <UiButton :disabled="saving || previewing" @click="close">取消</UiButton>
            <UiButton
              type="primary"
              :loading="saving"
              :disabled="previewing || databaseBlocked"
              @click="submit"
            >
              {{ isEdit ? '保存更改' : '创建站点' }}
            </UiButton>
          </div>
        </template>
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

.normal-body {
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

.footer-rules {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: var(--sp-8);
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

  .footer-rules {
    align-items: flex-start;
    flex-direction: column;
  }

  .footer-actions {
    justify-content: flex-end;
  }
}
</style>
