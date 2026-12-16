import { computed, onMounted, reactive, ref, watch } from 'vue'
import { ApiError } from '../../../api'
import {
  getPanelSettings,
  savePanelSettings,
  toPanelSettingsUpdate,
  type PanelSettingsUpdate,
} from '../../../api/settings'
import { toast } from '../../../components/ui'

// Docker access is a switch on its own module page now
// (views/docker/components/DockerAccessSettings.vue). This form still sends the
// docker section back unchanged: PUT /api/settings/panel replaces the whole
// document, so omitting the field would reset the switch.
type SectionKey = 'access' | 'tls'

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
}

export const logLevelOptions = [
  { label: 'debug', value: 'debug' },
  { label: 'info（默认）', value: 'info' },
  { label: 'warn', value: 'warn' },
  { label: 'error', value: 'error' },
]

const DOCKER_OFF: PanelSettingsUpdate['docker'] = {
  enabled: false,
  allowed_containers: [],
  allow_all_containers: false,
}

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
  })
  const sections: SectionKey[] = ['access', 'tls']
  const loading = ref(true)
  const loadError = ref('')
  const currentIP = ref('')
  const configPath = ref('')
  const committed = ref<PanelSettingsUpdate | null>(null)
  const saving = reactive<Record<SectionKey, boolean>>({ access: false, tls: false })
  const errors = reactive<Record<SectionKey, string>>({ access: '', tls: '' })
  const saved = reactive<Record<SectionKey, boolean>>({ access: false, tls: false })
  const dirty = reactive<Record<SectionKey, boolean>>({ access: false, tls: false })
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

  function payload(): PanelSettingsUpdate {
    return {
      log_level: form.log_level,
      http_port: Number.parseInt(form.http_port, 10) || 0,
      allowed_ips: splitLines(form.allowed_ips),
      trusted_proxies: splitLines(form.trusted_proxies),
      require_2fa_on_public: form.require_2fa_on_public,
      memory_profile: committed.value?.memory_profile || 'standard',
      panel_tls: {
        enabled: form.tls_enabled,
        listen: form.tls_listen.trim(),
        self_signed: form.tls_self_signed,
        cert_file: form.tls_cert_file.trim(),
        key_file: form.tls_key_file.trim(),
      },
      docker: committed.value?.docker ?? DOCKER_OFF,
    }
  }

  function accessOf(source: PanelSettingsUpdate) {
    const { log_level, http_port, allowed_ips, trusted_proxies, require_2fa_on_public } = source
    return { log_level, http_port, allowed_ips, trusted_proxies, require_2fa_on_public }
  }

  function sectionOf(source: PanelSettingsUpdate, key: SectionKey) {
    return key === 'access' ? accessOf(source) : source.panel_tls
  }

  function sectionPayload(key: SectionKey): PanelSettingsUpdate {
    const current = payload()
    const base = committed.value
    if (!base) return current
    return key === 'access'
      ? { ...current, panel_tls: base.panel_tls }
      : { ...current, ...accessOf(base) }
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
    form.tls_enabled = source.panel_tls.enabled
    form.tls_listen = source.panel_tls.listen
    form.tls_self_signed = source.panel_tls.self_signed
    form.tls_cert_file = source.panel_tls.cert_file
    form.tls_key_file = source.panel_tls.key_file
  }

  function apply(view: Awaited<ReturnType<typeof getPanelSettings>>) {
    const next = toPanelSettingsUpdate(view)
    syncSection('access', next)
    syncSection('tls', next)
    committed.value = next
    currentIP.value = view.current_client_ip
    configPath.value = view.config_path
    refreshDirty()
  }

  async function load() {
    loading.value = true
    saved.access = saved.tls = false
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

  async function save(key: SectionKey) {
    if (saving[key] || !committed.value) return
    saving[key] = true
    errors[key] = ''
    try {
      const next = toPanelSettingsUpdate(await savePanelSettings(sectionPayload(key)))
      committed.value = next
      syncSection(key, next)
      saved[key] = true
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
    allowedEmpty, anySaved, load, discard, save,
  }
}
