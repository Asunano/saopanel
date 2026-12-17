<script setup lang="ts">
// Site settings stay in the list context: the table remains mounted behind the
// dialog, and the URL keeps both the site id and the active section. The dialog
// only owns presentation and the destructive actions; section components keep
// their existing business logic. The section rail is the shared vertical
// UiTabs strip so roles, roving tabindex and Up/Down/Home/End keys come from
// one place instead of hand-written aria-current buttons.
import { computed, nextTick, ref, useId, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  UiTabPane,
  UiTabs,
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
  { key: 'overview', title: '基础信息', hint: '域名、分类、根目录与运行环境；需要修改时点击右上角“编辑”。' },
  { key: 'config', title: '配置', hint: '查看当前 nginx 配置并比较版本。' },
  { key: 'runtime', title: '运行时', hint: 'PHP-FPM、FastCGI socket 和运行时状态。' },
  { key: 'databases', title: '数据库', hint: '查看站点绑定的数据库；不解绑不会改动数据。' },
  { key: 'logs', title: '日志', hint: '查看这个站点的访问日志与错误日志。' },
  { key: 'cert', title: '证书', hint: '签发、续期证书并设置 HTTPS 跳转。' },
  { key: 'backup', title: '备份', hint: '备份站点文件、配置和可选的数据库。' },
  { key: 'versions', title: '版本', hint: '查看配置版本记录并恢复历史配置。' },
  { key: 'trash', title: '回收站', hint: '恢复 30 天内删除的站点配置。' },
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

const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const tabId = (key: string) => `site-settings-tab-${uid}-${key}`
const panelId = () => `site-settings-panel-${uid}`

const deleteOpen = ref(false)
const deleteConfirm = ref('')
const deleteError = ref('')
const deleting = ref(false)
const serviceOpen = ref(false)
const navEl = ref<HTMLElement | null>(null)

function revealActiveNav() {
  const nav = navEl.value
  const item = document.getElementById(tabId(active.value))
  if (!nav || !item || !nav.contains(item)) return
  if (nav.scrollWidth > nav.clientWidth) {
    const left = item.offsetLeft
    const right = left + item.offsetWidth
    if (left < nav.scrollLeft) nav.scrollLeft = Math.max(0, left - 8)
    else if (right > nav.scrollLeft + nav.clientWidth) {
      nav.scrollLeft = Math.min(
        nav.scrollWidth - nav.clientWidth,
        right - nav.clientWidth + 8,
      )
    }
  }
  if (nav.scrollHeight > nav.clientHeight) {
    const top = item.offsetTop
    const bottom = top + item.offsetHeight
    if (top < nav.scrollTop) nav.scrollTop = Math.max(0, top - 8)
    else if (bottom > nav.scrollTop + nav.clientHeight) {
      nav.scrollTop = Math.min(
        nav.scrollHeight - nav.clientHeight,
        bottom - nav.clientHeight + 8,
      )
    }
  }
}

watch(
  active,
  async () => {
    await nextTick()
    revealActiveNav()
    requestAnimationFrame(() => requestAnimationFrame(revealActiveNav))
  },
  { immediate: true },
)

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
    :busy="deleting"
    :modal-style="modalStyle"
    :body-style="bodyStyle"
    body-class="site-settings-body"
    modal-class="site-settings-modal"
    title-align="start"
    @cancel="close"
  >
    <template #title>
      <div class="dialog-title" :title="`${site.id} · ${domains}`">
        <span class="dialog-kicker">站点设置</span>
        <strong class="dialog-name">{{ site.name || site.id }}</strong>
        <UiTag size="small" color="gray">{{ runtimeText[site.runtime] }}</UiTag>
      </div>
    </template>

    <div class="settings-shell">
      <div class="settings-main">
        <nav ref="navEl" class="settings-nav" aria-label="站点设置分区">
          <UiTabs
            class="settings-nav-tabs"
            :active-key="active"
            direction="vertical"
            size="small"
            aria-label="站点设置分区"
            :tab-id="tabId"
            :panel-id="panelId"
            hide-content
            @update:active-key="(key) => setTab(String(key))"
          >
            <UiTabPane v-for="item in sections" :key="item.key" :title="item.title" />
          </UiTabs>
        </nav>

        <div
          :id="panelId()"
          class="settings-content"
          role="tabpanel"
          :aria-labelledby="tabId(active)"
        >
          <header class="settings-content-head">
            <div class="settings-content-title">
              <h2>{{ section.title }}</h2>
              <p>{{ section.hint }}</p>
            </div>
            <div class="settings-content-actions">
              <span class="settings-updated">更新于 {{ formatDate(site.updated_at) }}</span>
              <div class="settings-actions">
                <UiButton size="small" @click="emit('edit', site)">编辑</UiButton>
                <UiButton size="small" :loading="probeBusy" @click="emit('probe', site)">
                  探测
                </UiButton>
                <UiButton size="small" @click="serviceOpen = true">服务</UiButton>
                <UiButton size="small" status="danger" @click="openDelete">删除</UiButton>
              </div>
            </div>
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
    :busy="deleting"
    @cancel="deleteOpen = false"
  >
    <div class="delete-dialog">
      <UiAlert type="warning">
        删除后配置和数据库绑定关系进入回收站 30 天，恢复站点时会一并恢复绑定；数据库、数据库服务器、
        <code>{{ site.root }}</code> 及网站内容全部保留，面板不会删除。
      </UiAlert>
      <div class="delete-field">
        <label for="site-delete-confirm">请输入站点 ID <code>{{ site.id }}</code> 确认</label>
        <UiInput
          id="site-delete-confirm"
          v-model="deleteConfirm"
          :placeholder="site.id"
          aria-label="输入站点 ID 确认删除"
        />
      </div>
      <p v-if="deleteError" class="delete-error" role="alert">{{ deleteError }}</p>
      <div class="delete-actions">
        <UiButton :disabled="deleting" @click="deleteOpen = false">取消</UiButton>
        <UiButton status="danger" :loading="deleting" @click="remove">确认删除</UiButton>
      </div>
    </div>
  </UiModal>
</template>

<style scoped src="./SiteSettingsModal.css"></style>
