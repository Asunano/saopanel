<script setup lang="ts">
// Remote backup settings. GET never returns credentials, so secret inputs are
// always blank and "blank means keep the stored value" is part of the contract.
import { computed, onMounted, reactive, ref } from 'vue'
import {
  getRemoteBackup,
  listRemoteObjects,
  saveRemoteBackup,
  testRemoteBackup,
  type RemoteBackupUpdate,
  type RemoteBackupView,
  type RemoteObjectList,
} from '../../../api/settings'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiForm,
  UiFormItem,
  UiInput,
  UiInputPassword,
  UiSelect,
  UiSkeleton,
  UiSwitch,
  UiTag,
  toast,
} from '../../../components/ui'
import { formatBytes } from '../../logs/format'
import {
  formatRemoteTime,
  limitOptions,
  objectPrefixOptions,
  providerOptions,
  remoteBackupError,
} from './cloudBackupHelpers'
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
const view = ref<RemoteBackupView | null>(null)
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
    toast.success('云备份配置已保存，重启面板后生效')
  } catch (e) {
    error.value = remoteBackupError(e)
    toast.error(error.value)
  } finally {
    saving.value = false
  }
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
</script>

<template>
  <UiCard :bordered="false" title="云备份">
    <template #extra>
      <UiTag :color="view?.configured ? 'green' : 'gray'" size="small">
        {{ view?.configured ? '已配置' : '未完成配置' }}
      </UiTag>
    </template>

    <UiAlert v-if="error" type="error" title="云备份操作失败">
      {{ error }}
      <template #action><UiButton size="small" @click="load">重新读取</UiButton></template>
    </UiAlert>

    <UiSkeleton v-else-if="loading" :animation="true" />

    <template v-else>
      <p class="hint">
        本地站点与数据库备份仍是主副本；这里配置远端镜像。密钥写入 <code>panel.yaml</code>，
        GET 只返回是否已配置，不会回显 access key、secret key 或密码；
        <code>SAOPANEL_BACKUP_*</code> 环境变量仍可能覆盖这里显示的值。
      </p>

      <UiAlert v-if="saved" type="warning" title="已保存，重启面板后生效">
        正在运行的备份服务不会热切换 Provider。确认新配置后重启 <code>saopanel</code>。
      </UiAlert>

      <div class="facts">
        <div class="fact"><span class="fact-label">Provider</span><span class="fact-value">{{ form.provider || 'local' }}</span></div>
        <div class="fact"><span class="fact-label">自动上传</span><span class="fact-value">{{ form.auto_upload ? '开启' : '关闭' }}</span></div>
        <div class="fact"><span class="fact-label">保留</span><span class="fact-value">{{ form.retention || '30' }} 天 / {{ form.keep || '不限' }} 份</span></div>
        <div class="fact"><span class="fact-label">单对象上限</span><span class="fact-value">{{ formatBytes(Number(form.max_bytes) || 0) }}</span></div>
      </div>

      <UiForm :model="form" layout="vertical" :disabled="saving" class="settings-form">
        <div class="grid">
          <UiFormItem label="Provider" extra="Local 用于本机目录；S3、WebDAV 与远程 rclone RC 必须使用 HTTPS。">
            <UiSelect v-model="form.provider" :options="providerOptions" />
          </UiFormItem>
          <UiFormItem label="启用远端副本" extra="关闭后不创建 Provider，本地备份继续工作。">
            <UiSwitch v-model="form.enabled" />
          </UiFormItem>
          <UiFormItem label="自动上传" extra="站点/数据库备份成功后自动上传。">
            <UiSwitch v-model="form.auto_upload" />
          </UiFormItem>
        </div>

        <div class="grid">
          <UiFormItem label="保留天数" extra="0 表示使用默认 30 天；范围 0–3650。">
            <UiInput v-model="form.retention" type="number" inputmode="numeric" />
          </UiFormItem>
          <UiFormItem label="保留份数" extra="0 表示不按数量清理；范围 0–1000。">
            <UiInput v-model="form.keep" type="number" inputmode="numeric" />
          </UiFormItem>
          <UiFormItem label="单对象上限（字节）" extra="0 表示默认 64 GiB；最大 1 TiB。">
            <UiInput v-model="form.max_bytes" type="number" inputmode="numeric" />
          </UiFormItem>
        </div>

        <div v-if="provider === 'local'" class="subsection">
          <h3 class="subtitle">本地目录</h3>
          <div class="grid">
            <UiFormItem label="根目录" extra="留空使用面板数据目录下的 state/backups/remote。">
              <UiInput v-model="form.local.root" placeholder="/opt/saopanel/state/backups/remote" />
            </UiFormItem>
            <UiFormItem label="对象前缀" extra="Provider 内部前缀，用于隔离不同面板。">
              <UiInput v-model="form.local.prefix" placeholder="remote" />
            </UiFormItem>
          </div>
        </div>

        <div v-if="provider === 's3'" class="subsection">
          <h3 class="subtitle">S3 / 兼容对象存储</h3>
          <UiFormItem label="Endpoint" :extra="endpointHint">
            <UiInput v-model="form.s3.endpoint" placeholder="https://s3.example.com" />
          </UiFormItem>
          <div class="grid">
            <UiFormItem label="Region"><UiInput v-model="form.s3.region" placeholder="us-east-1" /></UiFormItem>
            <UiFormItem label="Bucket"><UiInput v-model="form.s3.bucket" placeholder="saopanel-backups" /></UiFormItem>
            <UiFormItem label="对象前缀"><UiInput v-model="form.s3.prefix" placeholder="saopanel" /></UiFormItem>
          </div>
          <UiFormItem label="Path-style 寻址" extra="MinIO 通常开启；AWS S3 通常关闭。">
            <UiSwitch v-model="form.s3.path_style" />
          </UiFormItem>
          <div class="grid">
            <UiFormItem
              label="Access Key"
              :extra="view?.s3.access_key_set ? '已配置，留空保留旧值；掩码值不会被写回。' : '尚未配置。'"
            >
              <UiInputPassword v-model="form.s3.access_key" :placeholder="view?.s3.access_key_set ? '已配置，留空保留' : 'AKIA...'" />
            </UiFormItem>
            <UiFormItem
              label="Secret Key"
              :extra="view?.s3.secret_key_set ? '已配置，留空保留旧值；掩码值不会被写回。' : '尚未配置。'"
            >
              <UiInputPassword v-model="form.s3.secret_key" :placeholder="view?.s3.secret_key_set ? '已配置，留空保留' : 'Secret Key'" />
            </UiFormItem>
          </div>
        </div>

        <div v-if="provider === 'webdav'" class="subsection">
          <h3 class="subtitle">WebDAV</h3>
          <UiFormItem label="Base URL" :extra="webdavHint">
            <UiInput v-model="form.webdav.base_url" placeholder="https://dav.example.com/remote.php/dav/files/user" />
          </UiFormItem>
          <div class="grid">
            <UiFormItem label="用户名"><UiInput v-model="form.webdav.username" /></UiFormItem>
            <UiFormItem
              label="密码"
              :extra="view?.webdav.password_set ? '已配置，留空保留旧值；掩码值不会被写回。' : '尚未配置。'"
            >
              <UiInputPassword v-model="form.webdav.password" :placeholder="view?.webdav.password_set ? '已配置，留空保留' : 'Password'" />
            </UiFormItem>
            <UiFormItem label="对象前缀"><UiInput v-model="form.webdav.prefix" placeholder="saopanel" /></UiFormItem>
          </div>
        </div>

        <div v-if="provider === 'rclone'" class="subsection">
          <h3 class="subtitle">rclone Remote Control</h3>
          <p class="hint">
            面板不会启动 rclone 子进程；请先在本机运行 <code>rclone rcd</code>，并确保 remote 已配置。
            本机 HTTP 可用于 127.0.0.1，其他地址必须使用 HTTPS。
          </p>
          <UiFormItem label="RC URL" :extra="rcloneHint">
            <UiInput v-model="form.rclone.rc_url" placeholder="http://127.0.0.1:5572" />
          </UiFormItem>
          <div class="grid">
            <UiFormItem
              label="Basic Auth 用户名"
              :extra="view?.rclone.username_set ? '已配置，留空保留旧值。' : '可选。'"
            >
              <UiInput v-model="form.rclone.username" :placeholder="view?.rclone.username_set ? '已配置，留空保留' : 'rclone'" />
            </UiFormItem>
            <UiFormItem
              label="Basic Auth 密码"
              :extra="view?.rclone.password_set ? '已配置，留空保留旧值；掩码值不会被写回。' : '可选。'"
            >
              <UiInputPassword v-model="form.rclone.password" :placeholder="view?.rclone.password_set ? '已配置，留空保留' : 'Password'" />
            </UiFormItem>
          </div>
          <div class="grid">
            <UiFormItem label="Remote" extra="例如 s3:backup-bucket/panel 或 remote:path。">
              <UiInput v-model="form.rclone.remote" placeholder="s3:backup-bucket/panel" />
            </UiFormItem>
            <UiFormItem label="对象前缀" extra="Provider 内部前缀，默认 saopanel。">
              <UiInput v-model="form.rclone.prefix" placeholder="saopanel" />
            </UiFormItem>
          </div>
        </div>

        <div class="actions">
          <UiButton class="action-button" :loading="testing" :disabled="saving || !view?.enabled" @click="testConnection">测试已保存配置</UiButton>
          <UiButton class="action-button" type="primary" :loading="saving" @click="save">保存配置（需重启）</UiButton>
        </div>
      </UiForm>

      <UiAlert v-if="testState" :type="testState.ok ? 'success' : 'error'" :title="testState.ok ? '测试连接成功' : '测试连接失败'">
        {{ testState.message }}
      </UiAlert>

      <section class="objects">
        <div class="objects-head">
          <div>
            <h3 class="subtitle">远端对象</h3>
            <p class="hint">只允许浏览面板自身前缀；最多返回 200 条，不提供下载或删除入口。</p>
          </div>
          <div class="object-controls">
            <UiSelect v-model="objectPrefix" class="object-select" :options="objectPrefixOptions" />
            <UiSelect v-model="objectLimit" class="object-select" :options="limitOptions" />
            <UiButton :loading="objectsLoading" :disabled="!view?.enabled" @click="refreshObjects">刷新列表</UiButton>
          </div>
        </div>
        <UiAlert v-if="objectsError" type="error" title="读取远端对象失败">{{ objectsError }}</UiAlert>
        <p v-else-if="!objects" class="hint">选择前缀后读取已保存配置中的对象。测试连接请先保存配置。</p>
        <template v-else>
          <p class="hint">
            共 {{ objects.total }} 条，当前显示 {{ objects.count }} 条
            <span v-if="objects.truncated">；已截断，请缩小前缀或提高上限（最大 200）。</span>
          </p>
          <p v-if="!objects.objects.length" class="hint">该前缀下没有对象。</p>
          <div v-else class="object-list">
            <div v-for="object in objects.objects" :key="object.key" class="object-row">
              <span class="mono object-key">{{ object.key }}</span>
              <span class="object-meta">{{ formatBytes(object.size) }} · {{ formatRemoteTime(object.modified) }}</span>
            </div>
          </div>
        </template>
      </section>
    </template>
  </UiCard>
</template>

<style scoped src="./CloudBackupCard.css"></style>
