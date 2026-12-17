<script setup lang="ts">
// The Docker module's own switch. It edits panel.yaml's docker section, but it
// belongs next to the containers it opens: the page that says "Docker 管理默认
// 关闭" must also be the page that can turn it on. PUT /api/settings/panel
// replaces the whole document, so the request is built from the response and
// only the docker section is replaced (see toPanelSettingsUpdate).
import { computed, reactive, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiModal,
  UiSpin,
  UiSwitch,
  UiTextarea,
  UiTypedConfirm,
  toast,
} from '../../../components/ui'
import {
  getPanelSettings,
  savePanelSettings,
  toPanelSettingsUpdate,
  type PanelSettingsUpdate,
} from '../../../api/settings'

const props = defineProps<{ visible: boolean }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'saved'): void
}>()

const form = reactive({ enabled: false, allowAll: false, allowed: '' })
const loaded = ref<PanelSettingsUpdate | null>(null)
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const confirmOpen = ref(false)
const allowAllConfirmed = ref(false)

const allowedLines = computed(() =>
  form.allowed.split(/\r?\n/).map((line) => line.trim()).filter(Boolean),
)
const canSave = computed(() => !!loaded.value && !loading.value && !saving.value)

function messageOf(e: unknown): string {
  return e instanceof Error ? e.message : '请求失败'
}

function apply(next: PanelSettingsUpdate) {
  loaded.value = next
  form.enabled = next.docker.enabled
  form.allowAll = next.docker.allow_all_containers
  form.allowed = next.docker.allowed_containers.join('\n')
  allowAllConfirmed.value = false
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    apply(toPanelSettingsUpdate(await getPanelSettings()))
  } catch (e) {
    error.value = messageOf(e)
  } finally {
    loading.value = false
  }
}

watch(
  () => props.visible,
  (open) => {
    if (open) void load()
  },
)

// Turning allow-all on needs the typed confirmation every time it is enabled,
// not only when it changes on disk: the operator must see the warning again.
function onAllowAll(value: string | number | boolean) {
  if (!Boolean(value)) {
    form.allowAll = false
    allowAllConfirmed.value = false
    return
  }
  if (!form.allowAll) confirmOpen.value = true
}

function confirmAllowAll() {
  form.allowAll = true
  allowAllConfirmed.value = true
  confirmOpen.value = false
}

async function save() {
  if (!canSave.value || !loaded.value) return
  if (form.allowAll && !loaded.value.docker.allow_all_containers && !allowAllConfirmed.value) {
    confirmOpen.value = true
    return
  }
  saving.value = true
  error.value = ''
  let saved = false
  try {
    const body: PanelSettingsUpdate = {
      ...loaded.value,
      docker: {
        enabled: form.enabled,
        allowed_containers: allowedLines.value,
        allow_all_containers: form.allowAll,
      },
    }
    const res = await savePanelSettings(body)
    apply(toPanelSettingsUpdate(res))
    toast.success(
      res.restart_required ? '已保存；重启面板后生效' : '已保存',
    )
    emit('saved')
    saved = true
  } catch (e) {
    // The dialog stays open; its alert is the single place this failure is
    // reported (no second toast of the same text).
    error.value = messageOf(e)
  } finally {
    saving.value = false
  }
  // Close after the busy flag drops: close() refuses while a save is running,
  // so calling it inside try would leave a saved form open.
  if (saved) close()
}

function close() {
  if (saving.value) return
  emit('update:visible', false)
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="容器访问设置"
    :width="560"
    :busy="saving"
    @cancel="close"
  >
    <UiAlert v-if="error" type="error" title="读取或保存失败" role="alert">
      {{ error }}
      <template #action>
        <UiButton size="small" :disabled="loading" @click="load">重新读取</UiButton>
      </template>
    </UiAlert>

    <!-- The sentence names what is being read, so it stays as the tip of Arco's spin. -->
    <UiSpin v-if="loading" tip="正在读取面板配置…" />

    <UiForm v-else :model="form" layout="vertical">
      <UiAlert type="warning" title="Docker socket 等同 root 权限">
        关闭时 Docker 页面只显示不可用状态，也不发布任何 Docker AI 工具。开启只写入配置，
        重启面板后才生效，且仍受下面的容器白名单约束。
      </UiAlert>

      <UiFormItem label="启用容器管理">
        <UiSwitch v-model="form.enabled" />
      </UiFormItem>

      <UiFormItem label="允许所有容器">
        <div class="allow-all">
          <UiSwitch :model-value="form.allowAll" @update:model-value="onAllowAll" />
          <span class="hint">绕过容器白名单（docker.allow_all_containers），仅建议专用测试机。</span>
        </div>
      </UiFormItem>

      <UiFormItem
        label="容器白名单"
        extra="每行一个容器名，支持 web-* 这样的前缀通配。开启“允许所有容器”后本列表被绕过。"
      >
        <UiTextarea
          v-model="form.allowed"
          :auto-size="{ minRows: 3, maxRows: 8 }"
          placeholder="web-*&#10;db"
          :disabled="form.allowAll"
        />
      </UiFormItem>

      <p class="hint">保存后需要重启面板；非默认 socket 还要同时改 agent 侧配置。</p>
    </UiForm>

    <template #footer>
      <div class="actions">
        <UiButton :disabled="saving" @click="close">取消</UiButton>
        <UiButton type="primary" :loading="saving" :disabled="!canSave" @click="save">
          保存
        </UiButton>
      </div>
    </template>
  </UiModal>

  <UiTypedConfirm
    v-model:visible="confirmOpen"
    title="允许所有 Docker 容器"
    expected="允许所有容器"
    description="开启后容器白名单会被绕过，任何能登录管理员账号的人都可能操作宿主机上的所有容器。确认仍要开启？"
    confirm-label="确认开启"
    danger
    @confirm="confirmAllowAll"
  />
</template>

<style scoped>
.allow-all {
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

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
}
</style>
