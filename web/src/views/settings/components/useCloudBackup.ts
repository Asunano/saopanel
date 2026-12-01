import { computed, onMounted, reactive, ref } from 'vue'
import {
  getRemoteBackup,
  listRemoteObjects,
  saveRemoteBackup,
  testRemoteBackup,
  type RemoteBackupResponse,
  type RemoteBackupUpdate,
  type RemoteBackupView,
  type RemoteObjectList,
} from '../../../api/settings'
import { remoteBackupError } from './cloudBackupHelpers'

export function useCloudBackup() {
  const form = reactive({
    provider: 'local',
    enabled: false,
    auto_upload: true,
    retention: '30',
    keep: '7',
    max_bytes: String(64 * 1024 * 1024 * 1024),
    local: { root: '', prefix: 'remote' },
    s3: {
      endpoint: '',
      region: 'us-east-1',
      bucket: '',
      access_key: '',
      secret_key: '',
      path_style: true,
      prefix: 'saopanel',
    },
    webdav: { base_url: '', username: '', password: '', prefix: 'saopanel' },
    rclone: { rc_url: '', username: '', password: '', remote: '', prefix: 'saopanel' },
  })
  const view = ref<RemoteBackupResponse | null>(null)
  const baseline = ref('')
  const loading = ref(true)
  const saving = ref(false)
  const testing = ref(false)
  const error = ref('')
  const saved = ref(false)
  const testState = ref<{ ok: boolean; message: string } | null>(null)
  const objects = ref<RemoteObjectList | null>(null)
  const objectsLoading = ref(false)
  const objectsError = ref('')
  const objectPrefix = ref('site/')
  const objectLimit = ref(100)
  const provider = computed(() => form.provider)
  const dirty = computed(() => !!view.value && JSON.stringify(payload()) !== baseline.value)
  const endpointHint = computed(() => {
    const host = view.value?.s3.endpoint_host
    return host ? `已保存：${host}；留空保留原地址` : '例如 https://s3.example.com'
  })
  const webdavHint = computed(() => {
    const host = view.value?.webdav.endpoint_host
    return host ? `已保存：${host}；留空保留原地址` : '例如 https://dav.example.com/remote.php/dav/files/user'
  })
  const rcloneHint = computed(() => {
    const host = view.value?.rclone.rc_url_host
    return host ? `当前：${host}；留空保留当前地址` : '默认 http://127.0.0.1:5572'
  })

  function apply(next: RemoteBackupView) {
    view.value = next
    form.provider = next.provider || 'local'
    form.enabled = next.enabled
    form.auto_upload = next.auto_upload
    form.retention = String(next.retention || 30)
    form.keep = String(next.keep || 0)
    form.max_bytes = String(next.max_bytes || 64 * 1024 * 1024 * 1024)
    form.local.root = next.local.root
    form.local.prefix = next.local.prefix
    form.s3.region = next.s3.region
    form.s3.bucket = next.s3.bucket
    form.s3.path_style = next.s3.path_style
    form.s3.prefix = next.s3.prefix
    form.webdav.username = next.webdav.username
    form.webdav.prefix = next.webdav.prefix
    form.rclone.remote = next.rclone.remote
    form.rclone.prefix = next.rclone.prefix
    form.s3.endpoint = ''
    form.s3.access_key = ''
    form.s3.secret_key = ''
    form.webdav.base_url = ''
    form.webdav.password = ''
    form.rclone.rc_url = ''
    form.rclone.username = ''
    form.rclone.password = ''
    baseline.value = JSON.stringify(payload())
    saved.value = false
  }

  function payload(): RemoteBackupUpdate {
    return {
      provider: form.provider,
      enabled: form.enabled,
      auto_upload: form.auto_upload,
      retention: Number.parseInt(form.retention, 10) || 0,
      keep: Number.parseInt(form.keep, 10) || 0,
      max_bytes: Number.parseInt(form.max_bytes, 10) || 0,
      local: { root: form.local.root.trim(), prefix: form.local.prefix.trim() },
      s3: {
        endpoint: form.s3.endpoint.trim(),
        region: form.s3.region.trim(),
        bucket: form.s3.bucket.trim(),
        access_key: form.s3.access_key.trim(),
        secret_key: form.s3.secret_key.trim(),
        path_style: form.s3.path_style,
        prefix: form.s3.prefix.trim(),
      },
      webdav: {
        base_url: form.webdav.base_url.trim(),
        username: form.webdav.username.trim(),
        password: form.webdav.password.trim(),
        prefix: form.webdav.prefix.trim(),
      },
      rclone: {
        rc_url: form.rclone.rc_url.trim(),
        username: form.rclone.username.trim(),
        password: form.rclone.password.trim(),
        remote: form.rclone.remote.trim(),
        prefix: form.rclone.prefix.trim(),
      },
    }
  }

  async function load() {
    loading.value = true
    error.value = ''
    try {
      apply(await getRemoteBackup())
    } catch (e) {
      error.value = remoteBackupError(e)
    } finally {
      loading.value = false
    }
  }

  async function save() {
    if (saving.value) return
    saving.value = true
    error.value = ''
    try {
      apply(await saveRemoteBackup(payload()))
      saved.value = true
      objects.value = null
    } catch (e) {
      error.value = remoteBackupError(e)
    } finally {
      saving.value = false
    }
  }

  function discard() {
    if (!view.value || saving.value) return
    apply(view.value)
    error.value = ''
  }

  async function testConnection() {
    if (testing.value) return
    testing.value = true
    testState.value = null
    try {
      const res = await testRemoteBackup()
      testState.value = { ok: true, message: `${res.provider}：${res.message}` }
    } catch (e) {
      testState.value = { ok: false, message: remoteBackupError(e) }
    } finally {
      testing.value = false
    }
  }

  async function refreshObjects() {
    if (objectsLoading.value) return
    objectsLoading.value = true
    objectsError.value = ''
    try {
      objects.value = await listRemoteObjects(objectPrefix.value, objectLimit.value)
    } catch (e) {
      objectsError.value = remoteBackupError(e)
    } finally {
      objectsLoading.value = false
    }
  }

  onMounted(load)

  return {
    form, view, loading, saving, testing, error, saved, testState, objects,
    objectsLoading, objectsError, objectPrefix, objectLimit, provider, dirty,
    endpointHint, webdavHint, rcloneHint, save, discard, testConnection,
    refreshObjects,
  }
}
