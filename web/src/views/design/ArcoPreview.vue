<script setup lang="ts">
// Native Arco preview. Every widget below is an <a-*> component imported by
// ArcoResolver with its own stylesheet; no .ui-* wrapper and no styles.css
// surface rule participates. Use this page to judge the library's real look,
// typography and motion before changing the production shell.
import { computed, ref } from 'vue'

const collapsed = ref(false)
const selectedMenu = ref(['overview'])
const activeTab = ref('cards')
const modalVisible = ref(false)
const fontMode = ref<'arco' | 'system'>('arco')
const smoothing = ref<'antialiased' | 'auto'>('antialiased')
const skin = ref<'white' | 'komari'>('komari')
const selectedRow = ref('node-1')

const menuTitle = computed(() => {
  const map: Record<string, string> = {
    overview: '运行概览',
    nodes: '节点管理',
    monitor: '监控中心',
    settings: '系统设置',
  }
  return map[selectedMenu.value[0] ?? 'overview'] ?? '运行概览'
})

const columns = [
  { title: '节点', dataIndex: 'name', slotName: 'name' },
  { title: '状态', dataIndex: 'status', slotName: 'status' },
  { title: 'CPU', dataIndex: 'cpu' },
  { title: '内存', dataIndex: 'mem' },
  { title: '更新', dataIndex: 'updated' },
]
const rows = [
  { id: 'node-1', name: 'debian-server', status: 'online', cpu: '42%', mem: '78%', updated: '刚刚' },
  { id: 'node-2', name: 'backup-box', status: 'online', cpu: '18%', mem: '46%', updated: '8 秒前' },
  { id: 'node-3', name: 'test-vm', status: 'offline', cpu: '—', mem: '—', updated: '3 天前' },
]
const selected = computed(() => rows.find((row) => row.id === selectedRow.value) ?? rows[0])

function rowClass(record: Record<string, unknown>): string {
  return record.id === selectedRow.value ? 'is-selected-row' : ''
}
</script>

<template>
  <div
    class="arco-preview"
    :class="[`font-${fontMode}`, `smooth-${smoothing}`, `skin-${skin}`]"
  >
    <a-layout class="preview-layout">
      <a-layout-sider
        v-model:collapsed="collapsed"
        :width="220"
        collapsible
        breakpoint="lg"
      >
        <div class="brand">Arco Preview</div>
        <a-menu
          v-model:selected-keys="selectedMenu"
          :style="{ width: '100%' }"
        >
          <a-menu-item key="overview">运行概览</a-menu-item>
          <a-menu-item key="nodes">节点管理</a-menu-item>
          <a-menu-item key="monitor">监控中心</a-menu-item>
          <a-sub-menu key="system">
            <template #title>系统</template>
            <a-menu-item key="settings">设置</a-menu-item>
            <a-menu-item key="audit">审计</a-menu-item>
          </a-sub-menu>
        </a-menu>
      </a-layout-sider>

      <a-layout class="preview-body">
        <a-layout-header class="preview-header">
          <div class="header-left">
            <a-button type="text" @click="collapsed = !collapsed">☰</a-button>
            <span class="crumb">Arco / {{ menuTitle }}</span>
          </div>
          <a-space>
            <a-input placeholder="搜索页面、操作…" style="width: 220px" />
            <a-button>帮助</a-button>
            <a-avatar :size="28" style="background: #165dff">A</a-avatar>
          </a-space>
        </a-layout-header>

        <a-layout-content class="preview-content">
          <div class="page-head">
            <div>
              <h1>{{ menuTitle }}</h1>
              <p>原生 Arco 组件、默认字体、默认动效；用于与当前自定义皮肤对比。</p>
            </div>
            <a-space>
              <a-button>次要操作</a-button>
              <a-button type="primary" @click="modalVisible = true">打开模态框</a-button>
            </a-space>
          </div>

          <a-alert
            type="info"
            title="这是 Arco 原生预览"
            style="margin-bottom: 16px"
          >
            本页不含 <code>.ui-card</code> / <code>.ui-table</code> / <code>UiPageTabs</code>；
            字体与平滑可在右下角切换，用来判断当前“模糊感”来自字体栈还是渲染。
          </a-alert>

          <a-row :gutter="16" class="stat-row">
            <a-col :xs="24" :sm="12" :lg="6">
              <a-card>
                <a-statistic title="在线节点" :value="2"><template #suffix>/ 3</template></a-statistic>
              </a-card>
            </a-col>
            <a-col :xs="24" :sm="12" :lg="6">
              <a-card>
                <a-statistic title="CPU 使用率" :value="42"><template #suffix>%</template></a-statistic>
                <a-progress :percent="0.42" :show-text="false" style="margin-top: 12px" />
              </a-card>
            </a-col>
            <a-col :xs="24" :sm="12" :lg="6">
              <a-card>
                <a-statistic title="内存使用率" :value="78"><template #suffix>%</template></a-statistic>
                <a-progress :percent="0.78" status="warning" :show-text="false" style="margin-top: 12px" />
              </a-card>
            </a-col>
            <a-col :xs="24" :sm="12" :lg="6">
              <a-card>
                <a-statistic title="未关闭告警" :value="3"><template #suffix>条</template></a-statistic>
                <div style="margin-top: 12px">
                  <a-tag color="red">1 严重</a-tag>
                  <a-tag color="orange">2 警告</a-tag>
                </div>
              </a-card>
            </a-col>
          </a-row>

          <a-card class="table-card">
            <a-tabs v-model:active-key="activeTab">
              <a-tab-pane key="cards" title="组件">
                <div class="demo-grid">
                  <div class="demo-block">
                    <h2>按钮与标签</h2>
                    <a-space wrap>
                      <a-button type="primary">主要</a-button>
                      <a-button>次要</a-button>
                      <a-button type="outline">描边</a-button>
                      <a-button type="text">文本</a-button>
                      <a-button status="danger">危险</a-button>
                      <a-tag>默认</a-tag>
                      <a-tag color="blue">信息</a-tag>
                      <a-tag color="green">成功</a-tag>
                      <a-tag color="orange">警告</a-tag>
                      <a-tag color="red">错误</a-tag>
                    </a-space>
                  </div>
                  <div class="demo-block">
                    <h2>表格与选中联动</h2>
                    <a-table
                      :columns="columns"
                      :data="rows"
                      :pagination="false"
                      row-key="id"
                      :row-class="rowClass"
                      @row-click="(record: Record<string, unknown>) => selectedRow = String(record.id)"
                    >
                      <template #name="{ record }">
                        <a-space>
                          <a-badge :status="record.status === 'online' ? 'success' : 'normal'" />
                          <strong>{{ record.name }}</strong>
                        </a-space>
                      </template>
                      <template #status="{ record }">
                        <a-tag :color="record.status === 'online' ? 'green' : 'gray'">
                          {{ record.status === 'online' ? '在线' : '离线' }}
                        </a-tag>
                      </template>
                    </a-table>
                    <div class="selected-card">
                      <span class="muted">当前选中</span>
                      <strong>{{ selected.name }}</strong>
                      <span>CPU {{ selected.cpu }} · 内存 {{ selected.mem }}</span>
                      <a-button size="mini" type="text">打开详情</a-button>
                    </div>
                  </div>
                </div>
              </a-tab-pane>

              <a-tab-pane key="motion" title="原生动效">
                <div class="demo-grid">
                  <div class="demo-block">
                    <h2>Modal / Dropdown / Tooltip</h2>
                    <a-space wrap>
                      <a-button type="primary" @click="modalVisible = true">打开 Modal</a-button>
                      <a-dropdown>
                        <a-button>打开 Dropdown</a-button>
                        <template #content>
                          <a-doption>查看详情</a-doption>
                          <a-doption>复制链接</a-doption>
                          <a-doption>删除</a-doption>
                        </template>
                      </a-dropdown>
                      <a-tooltip content="这是 Arco 原生 Tooltip 动效">
                        <a-button>悬浮 Tooltip</a-button>
                      </a-tooltip>
                    </a-space>
                    <p class="muted" style="margin-top: 12px">
                      这些都是 Arco 自带过渡；当前生产页大量使用自写动画，观感会不同。
                    </p>
                  </div>
                  <div class="demo-block">
                    <h2>Tabs 指示条</h2>
                    <a-radio-group v-model="activeTab" type="button">
                      <a-radio value="cards">组件</a-radio>
                      <a-radio value="motion">原生动效</a-radio>
                    </a-radio-group>
                    <p class="muted" style="margin-top: 12px">
                      切换上方 Tabs 看 Arco 的 ink bar 过渡。
                    </p>
                  </div>
                </div>
              </a-tab-pane>
            </a-tabs>
          </a-card>
        </a-layout-content>

        <a-layout-footer class="preview-footer">
          Native Arco Design Vue 2.59.0 · no ConfigProvider · no theme overrides
        </a-layout-footer>
      </a-layout>
    </a-layout>

    <div class="compare-bar">
      <span class="muted">对比</span>
      <a-radio-group v-model="fontMode" type="button" size="small">
        <a-radio value="arco">Arco 字体</a-radio>
        <a-radio value="system">系统字体</a-radio>
      </a-radio-group>
      <a-radio-group v-model="smoothing" type="button" size="small">
        <a-radio value="antialiased">抗锯齿</a-radio>
        <a-radio value="auto">清晰</a-radio>
      </a-radio-group>
      <a-radio-group v-model="skin" type="button" size="small">
        <a-radio value="komari">Komari 玻璃</a-radio>
        <a-radio value="white">Arco 白底</a-radio>
      </a-radio-group>
    </div>

    <a-modal v-model:visible="modalVisible" title="Arco 原生 Modal" @ok="modalVisible = false">
      <p>这是 Arco 默认的遮罩、缩放和淡入动效，没有使用自定义 Transition。</p>
      <a-alert type="warning" title="对比点" style="margin-top: 12px">
        当前生产页的页面切换、Tab 淡入和骨架屏是自定义动画；这里只展示库自带动效。
      </a-alert>
    </a-modal>
  </div>
</template>

<style scoped>
/* No web font: the panel promises no external resources and its CSP is
   default-src 'self'. A CDN @import here would also land in the single
   stylesheet (cssCodeSplit: false) and make every page request it. */

.arco-preview {
  min-height: 100vh;
  background: var(--color-bg-2);
}

.arco-preview.font-arco {
  font-family: Inter, -apple-system, BlinkMacSystemFont, 'PingFang SC', 'Hiragino Sans GB',
    'Noto Sans', 'Microsoft YaHei', 'Helvetica Neue', Helvetica, Arial, sans-serif;
}

.arco-preview.font-system {
  font-family: var(--font-sans);
}

.arco-preview.smooth-antialiased {
  -webkit-font-smoothing: antialiased;
  -moz-osx-font-smoothing: grayscale;
}

.arco-preview.smooth-auto {
  -webkit-font-smoothing: auto;
  -moz-osx-font-smoothing: auto;
}

.preview-layout,
.preview-body,
.preview-content {
  background: #fff;
}

.preview-body {
  min-height: 100%;
}

/* Komari-style skin: animated pastel gradient + translucent cards.
   This is a preview-only skin; it uses Arco components, not Naive UI. */
.arco-preview.skin-komari {
  background: linear-gradient(
    135deg,
    #f5f7fa 0%,
    #e4e8f0 25%,
    #d4e5f7 50%,
    #e8e0f0 75%,
    #f5f0e8 100%
  );
  background-size: 400% 400%;
  animation: komari-gradient 15s ease infinite;
  font-family: var(--font-sans);
  --primary-6: 24, 160, 88;
  --primary-5: 54, 173, 106;
  --primary-7: 12, 122, 67;
}

.arco-preview.skin-komari .preview-layout,
.arco-preview.skin-komari .preview-body,
.arco-preview.skin-komari .preview-content {
  background: transparent;
}

.arco-preview.skin-komari .preview-header,
.arco-preview.skin-komari .preview-footer {
  background: rgba(255, 255, 255, 0.62);
  border-color: rgba(255, 255, 255, 0.45);
}

.arco-preview.skin-komari :deep(.arco-card),
.arco-preview.skin-komari .demo-block,
.arco-preview.skin-komari .selected-card,
.arco-preview.skin-komari .compare-bar {
  background: rgba(255, 255, 255, 0.68);
  border: 1px solid rgba(255, 255, 255, 0.5);
  box-shadow:
    inset 0 1px rgba(255, 255, 255, 0.35),
    0 8px 24px rgba(16, 24, 40, 0.1);
  backdrop-filter: blur(12px) saturate(1.18);
}

.arco-preview.skin-komari :deep(.arco-layout-sider) {
  background: rgba(255, 255, 255, 0.55);
  border-right: 1px solid rgba(255, 255, 255, 0.45);
  backdrop-filter: blur(12px);
}

@keyframes komari-gradient {
  0% { background-position: 0% 50%; }
  50% { background-position: 100% 50%; }
  100% { background-position: 0% 50%; }
}

.brand {
  display: flex;
  height: 56px;
  align-items: center;
  padding: 0 20px;
  color: var(--color-text-1);
  font-size: 15px;
  font-weight: 600;
}

.preview-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  height: 56px;
  padding: 0 20px;
  background: var(--color-bg-2);
  border-bottom: 1px solid var(--color-border-2);
}

.header-left {
  display: flex;
  align-items: center;
  gap: 8px;
}

.crumb {
  color: var(--color-text-2);
  font-size: 13px;
}

.preview-content {
  padding: 20px 24px 32px;
}

.page-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 16px;
}

.page-head h1 {
  margin: 0;
  font-size: 20px;
  font-weight: 600;
}

.page-head p {
  margin: 4px 0 0;
  color: var(--color-text-3);
  font-size: 12px;
}

.stat-row {
  margin-bottom: 16px;
}

.table-card {
  margin-top: 0;
}

.demo-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 16px;
}

.demo-block {
  min-width: 0;
  padding: 14px;
  border: 1px solid var(--color-border-2);
  border-radius: 8px;
}

.demo-block h2 {
  margin: 0 0 12px;
  font-size: 14px;
  font-weight: 600;
}

.selected-card {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  margin-top: 12px;
  padding: 10px 12px;
  border: 1px solid var(--color-border-2);
  border-radius: 8px;
  background: var(--color-fill-1);
}

.selected-card strong {
  font-size: 13px;
}

.muted {
  color: var(--color-text-3);
  font-size: 12px;
}

.preview-footer {
  padding: 16px 24px;
  color: var(--color-text-3);
  font-size: 11px;
  text-align: center;
}

.compare-bar {
  position: fixed;
  right: 20px;
  bottom: 20px;
  z-index: 100;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 10px 12px;
  border: 1px solid var(--color-border-2);
  border-radius: 10px;
  background: var(--color-bg-2);
  box-shadow: var(--shadow-card);
}

:deep(.is-selected-row) td {
  background: var(--color-primary-light-1);
}

@media (max-width: 900px) {
  .preview-content {
    padding: 14px;
  }

  .demo-grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .compare-bar {
    right: 10px;
    bottom: 10px;
    left: 10px;
    justify-content: center;
  }
}
</style>
