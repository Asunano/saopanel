<script setup lang="ts">
import {
  SettingsRow,
  SettingsSection,
  UiAlert,
  UiButton,
  UiInput,
  UiInputPassword,
  UiSelect,
  UiSkeleton,
  UiSwitch,
  UiTag,
  statusColor,
} from '../../../components/ui'
import { formatBytes } from '../../logs/format'
import { useSettingsDirtyFlag } from '../useSettingsDirty'
import {
  formatRemoteTime,
  limitOptions,
  objectPrefixOptions,
  providerOptions,
} from './cloudBackupHelpers'
import { useCloudBackup } from './useCloudBackup'

const {
  form, view, loading, saving, testing, error, saved, testState, objects,
  objectsLoading, objectsError, objectPrefix, objectLimit, provider, dirty,
  endpointHint, webdavHint, rcloneHint, save, discard, testConnection,
  refreshObjects,
} = useCloudBackup()

useSettingsDirtyFlag('settings-backup', '云备份', 'backup', () => dirty.value)
</script>

<template>
  <div class="backup-stack">
    <SettingsSection
      title="云备份"
      description="本地备份为主副本；这里配置远端镜像，密钥不会回显。"
      :dirty="dirty"
      :saving="saving"
      :error="error"
      save-label="保存配置（需重启）"
      @save="save"
      @discard="discard"
    >
      <template #header>
        <UiTag size="small" :color="statusColor(view?.configured ? 'success' : 'neutral')">
          {{ view?.configured ? '已配置' : '未完成配置' }}
        </UiTag>
        <UiButton
          :loading="testing"
          :disabled="saving || !view?.enabled"
          :title="view?.enabled ? '' : '启用远端副本并保存后可测试连接'"
          @click="testConnection"
        >
          测试已保存配置
        </UiButton>
        <span v-if="view && !view.enabled" class="hint">启用远端副本并保存后可测试连接</span>
      </template>

      <UiSkeleton v-if="loading" :animation="true" />

      <template v-else>
        <UiAlert v-if="saved" type="warning" title="已保存，重启面板后生效">
          正在运行的备份服务不会热切换 Provider。确认新配置后重启 <code>saopanel</code>。
        </UiAlert>

        <div class="facts">
          <div class="fact"><span class="fact-label">Provider</span><span class="fact-value">{{ form.provider || 'local' }}</span></div>
          <div class="fact"><span class="fact-label">自动上传</span><span class="fact-value">{{ form.auto_upload ? '开启' : '关闭' }}</span></div>
          <div class="fact"><span class="fact-label">保留</span><span class="fact-value">{{ form.retention || '30' }} 天 / {{ form.keep || '不限' }} 份</span></div>
          <div class="fact"><span class="fact-label">单对象上限</span><span class="fact-value">{{ formatBytes(Number(form.max_bytes) || 0) }}</span></div>
        </div>

        <SettingsRow label="Provider" hint="Local 用于本机目录；S3、WebDAV 与远程 rclone RC 必须使用 HTTPS。">
          <template #control>
            <UiSelect v-model="form.provider" :options="providerOptions" aria-label="Provider" />
          </template>
        </SettingsRow>
        <SettingsRow label="启用远端副本" hint="关闭后不创建 Provider，本地备份继续工作。">
          <template #control><UiSwitch v-model="form.enabled" class="setting-switch" aria-label="启用远端副本" /></template>
        </SettingsRow>
        <SettingsRow label="自动上传" hint="站点/数据库备份成功后自动上传。">
          <template #control><UiSwitch v-model="form.auto_upload" class="setting-switch" aria-label="自动上传" /></template>
        </SettingsRow>
        <SettingsRow label="保留天数" hint="0 表示使用默认 30 天；范围 0–3650。" control-id="settings-backup-retention">
          <template #control><UiInput id="settings-backup-retention" v-model="form.retention" type="number" :input-attrs="{ inputmode: 'numeric' }" /></template>
        </SettingsRow>
        <SettingsRow label="保留份数" hint="0 表示不按数量清理；范围 0–1000。" control-id="settings-backup-keep">
          <template #control><UiInput id="settings-backup-keep" v-model="form.keep" type="number" :input-attrs="{ inputmode: 'numeric' }" /></template>
        </SettingsRow>
        <SettingsRow label="单对象上限（字节）" hint="0 表示默认 64 GiB；最大 1 TiB。" control-id="settings-backup-max">
          <template #control><UiInput id="settings-backup-max" v-model="form.max_bytes" type="number" :input-attrs="{ inputmode: 'numeric' }" /></template>
        </SettingsRow>

        <template v-if="provider === 'local'">
          <h3 class="subtitle">本地目录</h3>
          <SettingsRow label="根目录" hint="留空使用面板数据目录下的 state/backups/remote。" control-id="settings-backup-local-root">
            <template #control><UiInput id="settings-backup-local-root" v-model="form.local.root" placeholder="/opt/saopanel/state/backups/remote" /></template>
          </SettingsRow>
          <SettingsRow label="对象前缀" hint="Provider 内部前缀，用于隔离不同面板。" control-id="settings-backup-local-prefix">
            <template #control><UiInput id="settings-backup-local-prefix" v-model="form.local.prefix" placeholder="remote" /></template>
          </SettingsRow>
        </template>

        <template v-if="provider === 's3'">
          <h3 class="subtitle">S3 / 兼容对象存储</h3>
          <SettingsRow label="Endpoint" :hint="endpointHint">
            <template #control><UiInput v-model="form.s3.endpoint" placeholder="https://s3.example.com" /></template>
          </SettingsRow>
          <SettingsRow label="Region">
            <template #control><UiInput v-model="form.s3.region" placeholder="us-east-1" /></template>
          </SettingsRow>
          <SettingsRow label="Bucket">
            <template #control><UiInput v-model="form.s3.bucket" placeholder="saopanel-backups" /></template>
          </SettingsRow>
          <SettingsRow label="对象前缀">
            <template #control><UiInput v-model="form.s3.prefix" placeholder="saopanel" /></template>
          </SettingsRow>
          <SettingsRow label="Path-style 寻址" hint="MinIO 通常开启；AWS S3 通常关闭。">
            <template #control><UiSwitch v-model="form.s3.path_style" class="setting-switch" aria-label="Path-style 寻址" /></template>
          </SettingsRow>
          <SettingsRow
            label="Access Key"
            :hint="view?.s3.access_key_set ? '已配置，留空保留旧值；掩码值不会被写回。' : '尚未配置。'"
          >
            <template #control><UiInputPassword v-model="form.s3.access_key" :placeholder="view?.s3.access_key_set ? '已配置，留空保留' : 'AKIA...'" /></template>
          </SettingsRow>
          <SettingsRow
            label="Secret Key"
            :hint="view?.s3.secret_key_set ? '已配置，留空保留旧值；掩码值不会被写回。' : '尚未配置。'"
          >
            <template #control><UiInputPassword v-model="form.s3.secret_key" :placeholder="view?.s3.secret_key_set ? '已配置，留空保留' : 'Secret Key'" /></template>
          </SettingsRow>
        </template>

        <template v-if="provider === 'webdav'">
          <h3 class="subtitle">WebDAV</h3>
          <SettingsRow label="Base URL" :hint="webdavHint">
            <template #control><UiInput v-model="form.webdav.base_url" placeholder="https://dav.example.com/remote.php/dav/files/user" /></template>
          </SettingsRow>
          <SettingsRow label="用户名">
            <template #control><UiInput v-model="form.webdav.username" /></template>
          </SettingsRow>
          <SettingsRow
            label="密码"
            :hint="view?.webdav.password_set ? '已配置，留空保留旧值；掩码值不会被写回。' : '尚未配置。'"
          >
            <template #control><UiInputPassword v-model="form.webdav.password" :placeholder="view?.webdav.password_set ? '已配置，留空保留' : 'Password'" /></template>
          </SettingsRow>
          <SettingsRow label="对象前缀">
            <template #control><UiInput v-model="form.webdav.prefix" placeholder="saopanel" /></template>
          </SettingsRow>
        </template>

        <template v-if="provider === 'rclone'">
          <h3 class="subtitle">rclone Remote Control</h3>
          <p class="hint">
            面板不会启动 rclone 子进程；请先在本机运行 <code>rclone rcd</code>，并确保 remote 已配置。
            本机 HTTP 可用于 127.0.0.1，其他地址必须使用 HTTPS。
          </p>
          <SettingsRow label="RC URL" :hint="rcloneHint">
            <template #control><UiInput v-model="form.rclone.rc_url" placeholder="http://127.0.0.1:5572" /></template>
          </SettingsRow>
          <SettingsRow
            label="Basic Auth 用户名"
            :hint="view?.rclone.username_set ? '已配置，留空保留旧值。' : '可选。'"
          >
            <template #control><UiInput v-model="form.rclone.username" :placeholder="view?.rclone.username_set ? '已配置，留空保留' : 'rclone'" /></template>
          </SettingsRow>
          <SettingsRow
            label="Basic Auth 密码"
            :hint="view?.rclone.password_set ? '已配置，留空保留旧值；掩码值不会被写回。' : '可选。'"
          >
            <template #control><UiInputPassword v-model="form.rclone.password" :placeholder="view?.rclone.password_set ? '已配置，留空保留' : 'Password'" /></template>
          </SettingsRow>
          <SettingsRow label="Remote" hint="例如 s3:backup-bucket/panel 或 remote:path。">
            <template #control><UiInput v-model="form.rclone.remote" placeholder="s3:backup-bucket/panel" /></template>
          </SettingsRow>
          <SettingsRow label="对象前缀" hint="Provider 内部前缀，默认 saopanel。">
            <template #control><UiInput v-model="form.rclone.prefix" placeholder="saopanel" /></template>
          </SettingsRow>
        </template>

        <UiAlert
          v-if="testState"
          :type="testState.ok ? 'success' : 'error'"
          :title="testState.ok ? '测试连接成功' : '测试连接失败'"
        >
          {{ testState.message }}
        </UiAlert>
      </template>
    </SettingsSection>

    <SettingsSection
      v-if="!loading"
      title="远端对象"
      description="只允许浏览面板自身前缀；最多返回 200 条，不提供下载或删除入口。"
      :show-footer="false"
    >
      <template #header>
        <div class="object-controls">
          <UiSelect v-model="objectPrefix" :options="objectPrefixOptions" aria-label="对象前缀" class="object-select" />
          <UiSelect v-model="objectLimit" :options="limitOptions" aria-label="返回条数上限" class="object-select" />
          <UiButton :loading="objectsLoading" :disabled="!view?.enabled" @click="refreshObjects">刷新列表</UiButton>
        </div>
      </template>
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
    </SettingsSection>
  </div>
</template>

<style scoped src="./CloudBackupCard.css"></style>
