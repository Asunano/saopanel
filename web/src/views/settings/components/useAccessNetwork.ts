import { computed, onMounted, reactive, ref, watch } from 'vue'
import { ApiError } from '../../../api'
import {
  getPanelSettings,
  savePanelSettings,
  type PanelSettingsResponse,
  type PanelSettingsUpdate,
} from '../../../api/settings'
import { toast } from '../../../components/ui'

type SectionKey = 'access' | 'tls' | 'docker'

export interface AccessNetworkForm {
  log_level: string
  http_port: string
  allowed_ips: string
  trusted_proxies: string
  require_2fa_on_public: boolean
  tls_enabled: boolean
  tls_listen: string
  tls_self_signed: boolean
  tls_cert_file: string
  tls_key_file: string
  docker_enabled: boolean
  docker_allowed_containers: string
  docker_allow_all: boolean
}

export const logLevelOptions = [
  { label: 'debug', value: 'debug' },
  { label: 'info（默认）', value: 'info' },
  { label: 'warn', value: 'warn' },
  { label: 'error', value: 'error' },
]

export function useAccessNetwork() {
  const form = reactive<AccessNetworkForm>({
    log_level: 'info',
    http_port: '8080',
    allowed_ips: '',
    trusted_proxies: '',
    require_2fa_on_public: true,
    tls_enabled: false,
    tls_listen: ':8443',
    tls_self_signed: true,
    tls_cert_file: '',
    tls_key_file: '',
    docker_enabled: false,
    docker_allowed_containers: '',
    docker_allow_all: false,
  })
  const sections: SectionKey[] = ['access', 'tls', 'docker']
  const loading = ref(true)
  const loadError = ref('')
  const currentIP = ref('')
  const configPath = ref('')
  const committed = ref<PanelSettingsUpdate | null>(null)
  const saving = reactive<Record<SectionKey, boolean>>({ access: false, tls: false, docker: false })
  const errors = reactive<Record<SectionKey, string>>({ access: '', tls: '', docker: '' })
  const saved = reactive<Record<SectionKey, boolean>>({ access: false, tls: false, docker: false })
  const dirty = reactive<Record<SectionKey, boolean>>({ access: false, tls: false, docker: false })
  const allowAllConfirm = ref(false)
  const allowAllConfirmed = ref(false)
  const allowedEmpty = computed(() => splitLines(form.allowed_ips).length === 0)
  const anySaved = computed(() => sections.some((key) => saved[key]))

  function splitLines(value: string): string[] {
    return value.split(/\r?\n/).map((item) => item.trim()).filter(Boolean)
  }

  function messageOf(e: unknown): string {
    if (e instanceof ApiError && e.status === 403) return '只有管理员可以修改面板配置'
    if (e instanceof ApiError && e.status === 422) return e.message
    return e instanceof Error ? e.message : '请求失败'
  }

  function toUpdate(view: PanelSettingsResponse | PanelSettingsUpdate): PanelSettingsUpdate {
    return {
      log_level: view.log_level || 'info',
      http_port: view.http_port,
      allowed_ips: [...view.allowed_ips],
      trusted_proxies: [...view.trusted_proxies],
      require_2fa_on_public: view.require_2fa_on_public,
      panel_tls: { ...view.panel_tls },
      docker: {
        enabled: view.docker.enabled,
        allowed_containers: [...view.docker.allowed_containers],
        allow_all_containers: view.docker.allow_all_containers,
      },
    }
  }

  function payload(): PanelSettingsUpdate {
    return {
      log_level: form.log_level,
      http_port: Number.parseInt(form.http_port, 10) || 0,
      allowed_ips: splitLines(form.allowed_ips),
      trusted_proxies: splitLines(form.trusted_proxies),
      require_2fa_on_public: form.require_2fa_on_public,
      panel_tls: {
        enabled: form.tls_enabled,
        listen: form.tls_listen.trim(),
        self_signed: form.tls_self_signed,
        cert_file: form.tls_cert_file.trim(),
        key_file: form.tls_key_file.trim(),
      },
      docker: {
        enabled: form.docker_enabled,
        allowed_containers: splitLines(form.docker_allowed_containers),
        allow_all_containers: form.docker_allow_all,
      },
    }
  }

  function accessOf(source: PanelSettingsUpdate) {
    const { log_level, http_port, allowed_ips, trusted_proxies, require_2fa_on_public } = source
    return { log_level, http_port, allowed_ips, trusted_proxies, require_2fa_on_public }
  }

  function sectionOf(source: PanelSettingsUpdate, key: SectionKey) {
    if (key === 'access') return accessOf(source)
    return key === 'tls' ? source.panel_tls : source.docker
  }

  function sectionPayload(key: SectionKey): PanelSettingsUpdate {
    const current = payload()
    const base = committed.value
    if (!base) return current
    if (key === 'access') return { ...current, panel_tls: base.panel_tls, docker: base.docker }
    return key === 'tls'
      ? { ...current, ...accessOf(base), docker: base.docker }
      : { ...current, ...accessOf(base), panel_tls: base.panel_tls }
  }

  function refreshDirty() {
    if (!committed.value) return
    for (const key of sections) {
      dirty[key] =
        JSON.stringify(sectionOf(payload(), key)) !==
        JSON.stringify(sectionOf(committed.value, key))
    }
  }

  function syncSection(key: SectionKey, source: PanelSettingsUpdate) {
    if (key === 'access') {
      form.log_level = source.log_level || 'info'
      form.http_port = String(source.http_port || 8080)
      form.allowed_ips = source.allowed_ips.join('\n')
      form.trusted_proxies = source.trusted_proxies.join('\n')
      form.require_2fa_on_public = source.require_2fa_on_public
      return
    }
    if (key === 'tls') {
      form.tls_enabled = source.panel_tls.enabled
      form.tls_listen = source.panel_tls.listen
      form.tls_self_signed = source.panel_tls.self_signed
      form.tls_cert_file = source.panel_tls.cert_file
      form.tls_key_file = source.panel_tls.key_file
      return
    }
    form.docker_enabled = source.docker.enabled
    form.docker_allowed_containers = source.docker.allowed_containers.join('\n')
    form.docker_allow_all = source.docker.allow_all_containers
  }

  function apply(view: PanelSettingsResponse) {
    const next = toUpdate(view)
    form.log_level = next.log_level
    form.http_port = String(next.http_port || 8080)
    form.allowed_ips = next.allowed_ips.join('\n')
    form.trusted_proxies = next.trusted_proxies.join('\n')
    form.require_2fa_on_public = next.require_2fa_on_public
    form.tls_enabled = next.panel_tls.enabled
    form.tls_listen = next.panel_tls.listen
    form.tls_self_signed = next.panel_tls.self_signed
    form.tls_cert_file = next.panel_tls.cert_file
    form.tls_key_file = next.panel_tls.key_file
    form.docker_enabled = next.docker.enabled
    form.docker_allowed_containers = next.docker.allowed_containers.join('\n')
    form.docker_allow_all = next.docker.allow_all_containers
    committed.value = next
    currentIP.value = view.current_client_ip
    configPath.value = view.config_path
    allowAllConfirmed.value = false
    refreshDirty()
  }

  async function load() {
    loading.value = true
    saved.access = saved.tls = saved.docker = false
    try {
      apply(await getPanelSettings())
      loadError.value = ''
    } catch (e) {
      loadError.value = messageOf(e)
    } finally {
      loading.value = false
    }
  }

  function discard(key: SectionKey) {
    if (saving[key] || !committed.value) return
    syncSection(key, committed.value)
    errors[key] = ''
    refreshDirty()
  }

  function onAllowAll(value: string | number | boolean) {
    if (!Boolean(value)) {
      form.docker_allow_all = false
      allowAllConfirmed.value = false
      return
    }
    if (!form.docker_allow_all) allowAllConfirm.value = true
  }

  function confirmAllowAll() {
    form.docker_allow_all = true
    allowAllConfirmed.value = true
    allowAllConfirm.value = false
  }

  async function save(key: SectionKey) {
    if (saving[key] || !committed.value) return
    if (
      key === 'docker' &&
      form.docker_allow_all &&
      !committed.value.docker.allow_all_containers &&
      !allowAllConfirmed.value
    ) {
      allowAllConfirm.value = true
      return
    }
    saving[key] = true
    errors[key] = ''
    try {
      const next = toUpdate(await savePanelSettings(sectionPayload(key)))
      committed.value = next
      syncSection(key, next)
      saved[key] = true
      allowAllConfirmed.value = false
      refreshDirty()
      toast.success('配置已保存，重启面板后生效')
    } catch (e) {
      errors[key] = messageOf(e)
      toast.error(errors[key])
    } finally {
      saving[key] = false
    }
  }

  watch(form, refreshDirty, { deep: true })
  onMounted(load)

  return {
    form, loading, loadError, currentIP, configPath, saving, errors, saved, dirty,
    allowAllConfirm, allowedEmpty, anySaved, load, discard, onAllowAll, confirmAllowAll, save,
  }
}
