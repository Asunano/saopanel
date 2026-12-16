<script setup lang="ts">
// Property sheet. It is a read: the dialog never blocks or mutates. The
// permission editor is a separate action because chmod/chown are writes.
import type { FileProperties } from '../../../api/file'
import { UiAlert, UiButton, UiModal } from '../../../components/ui'
import { formatSize, formatTime } from '../useFileExplorer'

const props = defineProps<{ entry: FileProperties | null }>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'permissions', entry: FileProperties): void }>()

function typeLabel(type: string): string {
  switch (type) {
    case 'directory': return '文件夹'
    case 'file': return '文件'
    case 'symlink': return '符号链接'
    default: return type
  }
}
</script>

<template>
  <UiModal :visible="visible" title="属性" :width="640" :footer="false" @cancel="visible = false">
    <template v-if="entry">
      <p class="mono path">{{ entry.path }}</p>
      <UiAlert v-if="entry.sensitive" type="warning" title="敏感文件">
        该文件带敏感标记（密钥、密码或面板 secret）。读取和修改仍然允许，操作会进入审计。
      </UiAlert>
      <dl class="props">
        <dt>名称</dt><dd>{{ entry.name }}</dd>
        <dt>类型</dt><dd>{{ typeLabel(entry.type) }}</dd>
        <dt>大小</dt><dd>{{ entry.dir ? '—' : formatSize(entry.size) }}（{{ entry.size }} 字节）</dd>
        <dt>权限</dt><dd class="mono">{{ entry.perm }} · {{ entry.mode }}</dd>
        <dt>所有者</dt><dd>{{ entry.owner || entry.uid }} / {{ entry.group || entry.gid }}</dd>
        <dt>修改时间</dt><dd>{{ formatTime(entry.mod_time) }}</dd>
        <dt>可读 / 可写</dt><dd>{{ entry.readable ? '是' : '否' }} / {{ entry.writable ? '是' : '否' }}</dd>
        <template v-if="entry.link_target">
          <dt>链接目标</dt><dd class="mono">{{ entry.link_target }}</dd>
        </template>
      </dl>
    </template>
    <div class="actions">
      <UiButton @click="visible = false">关闭</UiButton>
      <UiButton v-if="entry" type="primary" @click="emit('permissions', entry)">权限与所有者</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.path { margin: 0 0 var(--sp-8); color: var(--color-text-3); font-size: var(--fs-hint); word-break: break-all; }
.props { display: grid; grid-template-columns: 120px 1fr; gap: var(--sp-8) var(--sp-16); margin: var(--sp-12) 0; }
.props dt { color: var(--color-text-3); }
.props dd { margin: 0; word-break: break-all; }
.actions { display: flex; justify-content: flex-end; gap: var(--sp-8); margin-top: var(--sp-16); }
</style>
