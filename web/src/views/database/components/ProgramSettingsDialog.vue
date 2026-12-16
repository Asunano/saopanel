<script setup lang="ts">
// Settings of one installed database program. The facts repeat what the
// program strip already reports, and the MySQL/MariaDB section is the home of
// the phpMyAdmin entry that used to sit in the page header.
import { computed } from 'vue'
import { UiButton, UiDescriptions, UiModal } from '../../../components/ui'
import type { DatabaseProgram } from '../../../api/database'
import {
  duration,
  engineLabel,
  programStateLabel,
  size,
  timeLabel,
} from './databaseFormat'

const props = defineProps<{
  visible: boolean
  program: DatabaseProgram
  phpMyAdminInstalled?: boolean
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'goto-appstore'): void
}>()

const isMysql = computed(
  () => props.program.engine === 'mariadb' || props.program.engine === 'mysql',
)
const title = computed(() => (isMysql.value ? 'MySQL 设置' : 'PostgreSQL 设置'))

function engineName(engine: string): string {
  if (engine === 'mariadb' || engine === 'mysql') return 'MariaDB / MySQL'
  if (engine === 'postgresql' || engine === 'postgres') return 'PostgreSQL'
  return engineLabel(engine)
}

function listening(program: DatabaseProgram): string {
  const parts: string[] = []
  if (program.listen?.startsWith('/')) {
    if (program.ports.length) parts.push(`端口 ${program.ports.join(' / ')}`)
    parts.push(`socket ${program.listen}`)
  } else if (program.listen) {
    parts.push(program.listen)
  } else if (program.ports.length) {
    parts.push(`端口 ${program.ports.join(' / ')}`)
  } else if (program.socket) {
    parts.push(`socket ${program.socket}`)
  }
  return parts.length ? parts.join(' · ') : '未报告监听地址'
}

const items = computed(() => {
  const program = props.program
  return [
    { label: '名称', value: program.name || engineLabel(program.engine) },
    { label: '引擎', value: engineName(program.engine) },
    { label: '版本', value: program.version ? `v${program.version}` : '—' },
    { label: '状态', value: programStateLabel(program.state) },
    { label: '监听', value: listening(program) },
    { label: '数据目录', value: program.data_dir || '未登记数据目录' },
    {
      label: '数据大小',
      value: program.data_dir ? size(program.data_size_bytes) : '未登记数据目录',
    },
    {
      label: '备份数量',
      value: program.server_id ? `${program.backup_count} 份` : '未登记连接',
    },
    { label: '运行时长', value: duration(program.uptime_seconds) },
    { label: '更新时间', value: program.updated_at ? timeLabel(program.updated_at) : '—' },
  ]
})

function openPhpMyAdmin() {
  window.open('/phpmyadmin/', '_blank', 'noopener,noreferrer')
}

function close() {
  emit('update:visible', false)
}

function goAppstore() {
  close()
  emit('goto-appstore')
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="title"
    :width="560"
    :footer="false"
    @cancel="close"
  >
    <div class="program-settings">
      <UiDescriptions
        :data="items"
        :column="{ xs: 1, sm: 1, md: 2, lg: 2, xl: 2, xxl: 2 }"
      />

      <section v-if="isMysql" class="pma" aria-label="phpMyAdmin">
        <h3 class="pma-title">phpMyAdmin</h3>
        <div v-if="phpMyAdminInstalled" class="pma-row">
          <p class="hint">phpMyAdmin 已安装，可在新窗口打开并登录数据库。</p>
          <UiButton type="primary" size="small" @click="openPhpMyAdmin">
            打开 phpMyAdmin
          </UiButton>
        </div>
        <div v-else class="pma-row">
          <p class="hint">未检测到 phpMyAdmin，可在应用商店安装 phpmyadmin 应用</p>
          <UiButton size="small" @click="goAppstore">去应用商店</UiButton>
        </div>
      </section>
    </div>

    <div class="actions">
      <UiButton @click="close">关闭</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.program-settings {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
}

.pma {
  padding-top: var(--sp-12);
  border-top: 1px solid var(--color-border-2);
}

.pma-title {
  margin: 0 0 var(--sp-8);
  font-size: var(--fs-section);
  font-weight: 600;
}

.pma-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.pma-row .hint {
  margin: 0;
}

.actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}
</style>
