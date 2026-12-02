<script setup lang="ts">
// Site settings stay in the list context: the table remains mounted behind the
// dialog, and the URL keeps both the site id and the active section. The dialog
// only owns presentation and the destructive actions; section components keep
// their existing business logic.
import { computed, ref } from 'vue'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  UiTag,
  toast,
} from '../../../components/ui'
import { deleteSite, SiteError, type Site } from '../../../api/site'
import { formatDate, runtimeText } from '../format'
import ServiceDialog from '../../service/ServiceDialog.vue'
import SiteSettingsContent from '../detail.vue'

const props = defineProps<{
  visible: boolean
  site: Site
  activeKey: string
  webRoot: string
  confDir: string
  probeBusy: boolean
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'update:activeKey', key: string): void
  (e: 'edit', site: Site): void
  (e: 'probe', site: Site): void
  (e: 'refresh'): void
  (e: 'updated', site: Site): void
  (e: 'trash-restored', site: Site): void
  (e: 'deleted'): void
}>()

const sections = [
  { key: 'overview', title: '概览', hint: '站点身份、nginx 状态与最近一次探测结果。' },
  { key: 'config', title: '配置', hint: '比较配置版本，必要时回滚到旧版本。' },
  { key: 'runtime', title: '运行时', hint: 'PHP-FPM、FastCGI socket 和运行时状态。' },
  { key: 'databases', title: '数据库', hint: '查看站点绑定的数据库，不解绑时不会改动数据。' },
  { key: 'logs', title: '日志', hint: '查看这个站点的访问与错误日志。' },
  { key: 'cert', title: '证书', hint: '签发、续期证书并设置 HTTPS 跳转。' },
  { key: 'backup', title: '备份', hint: '备份站点文件、配置和可选的数据库。' },
  { key: 'versions', title: '版本', hint: '查看配置版本记录并恢复历史配置。' },
  { key: 'trash', title: '回收站', hint: '恢复 30 天内删除的站点配置。' },
]

const navGroups = [
  { title: '站点', items: sections.slice(0, 3) },
  { title: '资源', items: sections.slice(3, 5) },
  { title: '保护', items: sections.slice(5) },
]

const active = computed(() =>
  sections.some((section) => section.key === props.activeKey) ? props.activeKey : 'overview',
)
const section = computed(() => sections.find((item) => item.key === active.value) ?? sections[0])
const domains = computed(() => props.site.domains.join(' · ') || '未绑定域名')
const serviceApps = computed(() =>
  props.site.runtime === 'php' ? ['nginx', 'php-fpm'] : ['nginx'],
)
const modalStyle = { height: '85vh' }
const bodyStyle = { padding: 0, overflow: 'hidden' }

const deleteOpen = ref(false)
const deleteConfirm = ref('')
const deleteError = ref('')
const deleting = ref(false)
const serviceOpen = ref(false)

function close() {
  if (deleting.value) return
  emit('update:visible', false)
}

function setTab(key: string) {
  if (key !== active.value) emit('update:activeKey', key)
}

function openDelete() {
  deleteConfirm.value = ''
  deleteError.value = ''
  deleteOpen.value = true
}

async function remove() {
  deleteError.value = ''
  if (deleteConfirm.value.trim() !== props.site.id) {
    deleteError.value = '输入的站点 ID 不匹配'
    return
  }
  deleting.value = true
  try {
    await deleteSite(props.site.id, deleteConfirm.value.trim())
    toast.success('配置进入回收站，网站目录保留')
    deleteOpen.value = false
    emit('deleted')
  } catch (e) {
    deleteError.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    deleting.value = false
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    :width="1100"
    :footer="false"
    :mask-closable="false"
    :modal-style="modalStyle"
    :body-style="bodyStyle"
    body-class="site-settings-body"
    modal-class="site-settings-modal"
    title-align="start"
    @cancel="close"
  >
    <template #title>
      <div class="dialog-title">
        <span class="dialog-kicker">站点设置</span>
        <strong class="dialog-name">{{ site.name || site.id }}</strong>
      </div>
    </template>

    <div class="settings-shell">
      <div class="settings-toolbar">
        <div class="settings-identity">
          <code>{{ site.id }}</code>
          <span class="identity-separator">·</span>
          <span class="identity-domains">{{ domains }}</span>
          <UiTag size="small" color="gray">{{ runtimeText[site.runtime] }}</UiTag>
        </div>
        <div class="settings-actions">
          <UiButton size="small" @click="emit('edit', site)">编辑</UiButton>
          <UiButton
            size="small"
            :loading="probeBusy"
            @click="emit('probe', site)"
          >
            探测
          </UiButton>
          <UiButton size="small" @click="serviceOpen = true">服务</UiButton>
          <UiButton size="small" status="danger" @click="openDelete">删除</UiButton>
        </div>
      </div>

      <div class="settings-main">
        <nav class="settings-nav" aria-label="站点设置分区">
          <div v-for="group in navGroups" :key="group.title" class="settings-nav-group">
            <span class="settings-nav-caption">{{ group.title }}</span>
            <button
              v-for="item in group.items"
              :key="item.key"
              type="button"
              class="settings-nav-button"
              :class="{ 'is-active': active === item.key }"
              :aria-current="active === item.key ? 'page' : undefined"
              @click="setTab(item.key)"
            >
              {{ item.title }}
            </button>
          </div>
        </nav>

        <div class="settings-content">
          <header class="settings-content-head">
            <div class="settings-content-title">
              <h2>{{ section.title }}</h2>
              <p>{{ section.hint }}</p>
            </div>
            <span class="settings-updated">更新于 {{ formatDate(site.updated_at) }}</span>
          </header>
          <SiteSettingsContent
            :site="site"
            :active-key="active"
            :web-root="webRoot"
            :conf-dir="confDir"
            @updated="emit('updated', $event)"
            @refresh="emit('refresh')"
            @trash-restored="emit('trash-restored', $event)"
          />
        </div>
      </div>
    </div>
  </UiModal>

  <ServiceDialog
    :visible="serviceOpen"
    :apps="serviceApps"
    title="站点服务"
    @close="serviceOpen = false"
  />

  <UiModal
    :visible="deleteOpen"
    title="删除站点"
    :width="520"
    :footer="false"
    @cancel="deleteOpen = false"
  >
    <div class="delete-dialog">
      <UiAlert type="warning">
        删除后配置和数据库绑定关系进入回收站 30 天，恢复站点时会一并恢复绑定；数据库、数据库服务器、
        <code>{{ site.root }}</code> 及网站内容全部保留，面板不会删除。
      </UiAlert>
      <p>请输入站点 ID <code>{{ site.id }}</code> 确认：</p>
      <UiInput v-model="deleteConfirm" :placeholder="site.id" />
      <p v-if="deleteError" class="delete-error">{{ deleteError }}</p>
      <div class="delete-actions">
        <UiButton @click="deleteOpen = false">取消</UiButton>
        <UiButton status="danger" :loading="deleting" @click="remove">确认删除</UiButton>
      </div>
    </div>
  </UiModal>
</template>

<style scoped src="./SiteSettingsModal.css"></style>
