<script setup lang="ts">
// Registry mirror settings (P9-3). It edits the four daemon.json keys the agent
// owns; the agent merges the document, backs it up, restarts Docker, verifies
// `docker info` and rolls back on failure. This component only sends the
// validated shape and shows the result.
//
// It is a dialog now: the settings page keeps one summary row and opens the
// five fields on demand, so the page never scrolls past a half-edited form.
import { computed, reactive, ref, watch } from 'vue'
import {
  describeDockerError,
  updateDockerMirror,
  type DockerHostStatus,
  type DockerMirrorConfig,
  type DockerMirrorResult,
} from '../../../api/docker'
import {
  SettingsRow,
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  UiTextarea,
  UiTypedConfirm,
  toast,
} from '../../../components/ui'

const props = defineProps<{ host: DockerHostStatus | null }>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{
  (e: 'saved', config: DockerMirrorConfig): void
  (e: 'refresh'): void
}>()

// Saving restarts Docker and briefly interrupts every container, so an
// installed engine needs an explicit acknowledgement. Before install there is
// no daemon to restart and the write only lands in daemon.json.
const RESTART_CONFIRM = '重启 Docker'
const saving = ref(false)
const saveError = ref('')
const result = ref<DockerMirrorResult | null>(null)
const confirmOpen = ref(false)

const form = reactive({
  mirrors: '',
  insecure: '',
  httpProxy: '',
  httpsProxy: '',
  noProxy: '',
})

const mirrorLines = computed(() => splitLines(form.mirrors))
const insecureLines = computed(() => splitLines(form.insecure))
const proxyConfigured = computed(
  () => !!(form.httpProxy.trim() || form.httpsProxy.trim() || form.noProxy.trim()),
)
const canSave = computed(
  () => !!props.host && !saving.value && !props.host.daemon_config_error,
)
const willRestart = computed(() => props.host?.installed === true)

const daemonConfig = computed(
  () => props.host?.daemon_config || '/etc/docker/daemon.json',
)

function splitLines(raw: string): string[] {
  return raw
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean)
}

function applyHost(next: DockerHostStatus | null) {
  form.mirrors = (next?.mirrors ?? []).join('\n')
  form.insecure = (next?.insecure_registries ?? []).join('\n')
  form.httpProxy = next?.proxy?.http_proxy ?? ''
  form.httpsProxy = next?.proxy?.https_proxy ?? ''
  form.noProxy = next?.proxy?.no_proxy ?? ''
}

watch(() => props.host, applyHost, { immediate: true })

// Reopening starts from the saved daemon.json again: an abandoned edit must not
// come back as if it had been applied, and a stale result must not claim the
// last save is still the current state.
watch(visible, (open) => {
  if (!open) return
  applyHost(props.host)
  saveError.value = ''
  result.value = null
})

function requestSave() {
  if (!canSave.value) return
  if (willRestart.value) {
    confirmOpen.value = true
    return
  }
  void save()
}

async function save() {
  if (!canSave.value) return
  saving.value = true
  saveError.value = ''
  result.value = null
  try {
    const proxy = proxyConfigured.value
      ? {
          http_proxy: form.httpProxy.trim(),
          https_proxy: form.httpsProxy.trim(),
          no_proxy: form.noProxy.trim(),
        }
      : undefined
    const config: DockerMirrorConfig = {
      registry_mirrors: mirrorLines.value,
      insecure_registries: insecureLines.value,
      proxy,
    }
    result.value = await updateDockerMirror(config)
    confirmOpen.value = false
    toast.success(
      result.value.restart_skipped
        ? '已写入 daemon.json；Docker 尚未安装，安装时会先应用该配置'
        : '镜像源已保存，Docker 已重启并验证',
    )
    // The host card installs with the mirror that was just saved, even when its
    // own host snapshot predates this write.
    emit('saved', config)
  } catch (e) {
    saveError.value = describeDockerError(e)
    // Close the typed gate so the inline error and retry stay reachable; the
    // modal has no error surface of its own, and one alert is the whole report.
    confirmOpen.value = false
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <!-- v-model:visible lets Arco's own `update:visible` close the dialog on Esc
       and on the close icon, so @cancel alone cannot hold a save open: the guard
       has to be on-before-cancel (same contract as CreateContainerModal). -->
  <UiModal
    v-model:visible="visible"
    title="镜像源与代理"
    :width="640"
    :mask-closable="!saving"
    :on-before-cancel="() => !saving"
    @cancel="!saving && (visible = false)"
  >
    <div class="body">
      <header class="head">
        <p class="hint">
          写入 <code>{{ daemonConfig }}</code>：保留其他键、备份原文件、重启 Docker 后用
          <code>docker info</code> 验证，失败自动回滚。只做 Docker registry 加速，不改 apt 源。
        </p>
        <UiButton size="small" @click="emit('refresh')">刷新</UiButton>
      </header>

      <UiAlert v-if="host?.daemon_config_error" type="warning" title="daemon.json 当前不可解析">
        {{ host.daemon_config_error }}。请先修复该文件；保存会被拒绝，避免覆盖唯一副本。
      </UiAlert>

      <div class="rows">
        <SettingsRow compact label="加速URL" control-id="docker-mirror-urls">
          <UiTextarea
            id="docker-mirror-urls"
            v-model="form.mirrors"
            :auto-size="{ minRows: 2, maxRows: 6 }"
            placeholder="https://mirror.example.com"
          />
          <p class="hint">每行一个 https://host[:port]，可留空表示清除。</p>
        </SettingsRow>
        <SettingsRow compact label="私有仓库" control-id="docker-insecure-registries">
          <UiTextarea
            id="docker-insecure-registries"
            v-model="form.insecure"
            :auto-size="{ minRows: 2, maxRows: 5 }"
            placeholder="registry.local:5000"
          />
          <p class="hint">每行一个 host[:port] 或 CIDR，用于没有有效 TLS 证书的私有仓库。</p>
        </SettingsRow>
        <SettingsRow compact label="HTTP proxy" control-id="docker-http-proxy">
          <UiInput
            id="docker-http-proxy"
            v-model="form.httpProxy"
            placeholder="http://proxy.example:3128"
          />
          <p class="hint">可选；只写入 Docker daemon 的代理字段。</p>
        </SettingsRow>
        <SettingsRow compact label="HTTPS proxy" control-id="docker-https-proxy">
          <UiInput
            id="docker-https-proxy"
            v-model="form.httpsProxy"
            placeholder="http://proxy.example:3128"
          />
          <p class="hint">可选。</p>
        </SettingsRow>
        <SettingsRow compact label="no_proxy" control-id="docker-no-proxy">
          <UiInput
            id="docker-no-proxy"
            v-model="form.noProxy"
            placeholder="localhost,127.0.0.1"
          />
          <p class="hint">逗号分隔，例如 localhost,127.0.0.1,10.0.0.0/8</p>
        </SettingsRow>
      </div>

      <UiAlert v-if="saveError" type="error" title="保存失败">
        {{ saveError }}
      </UiAlert>

      <UiAlert v-if="result" type="success" title="已保存">
        已写入 <code>{{ result.daemon_config }}</code>。
        <template v-if="result.backup">备份：<code>{{ result.backup }}</code>。</template>
        <template v-if="result.restart_skipped">
          Docker 尚未安装，配置会在安装计划启动服务前应用。
        </template>
        <template v-else>
          Docker 已重启<template v-if="result.verified">，并确认
            {{ (result.verified_mirrors || []).length }} 个镜像源</template>。
        </template>
      </UiAlert>

      <p class="hint">
        当前 {{ mirrorLines.length }} 个镜像源、{{ insecureLines.length }} 个 insecure registry。
        <template v-if="willRestart">保存会重启 Docker，所有容器会短暂中断。</template>
        <template v-else>Docker 尚未安装，配置只写入 daemon.json。</template>
      </p>
    </div>

    <template #footer>
      <div class="actions">
        <UiButton :disabled="saving" @click="visible = false">取消</UiButton>
        <UiButton type="primary" :loading="saving" :disabled="!canSave" @click="requestSave">
          保存并应用
        </UiButton>
      </div>
    </template>
  </UiModal>

  <UiTypedConfirm
    v-model:visible="confirmOpen"
    title="保存镜像源并重启 Docker"
    :expected="RESTART_CONFIRM"
    description="保存后 agent 会重启 Docker 服务并用 docker info 验证；重启期间所有容器（包括正在运行的业务容器）会短暂中断，没有 restart 策略的容器不会自动回来。请输入“重启 Docker”确认。"
    confirm-label="保存并重启"
    :busy="saving"
    @confirm="save"
  />
</template>

<style scoped>
.body {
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

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.rows {
  display: flex;
  min-width: 0;
  flex-direction: column;
}

.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: var(--sp-12);
}
</style>
