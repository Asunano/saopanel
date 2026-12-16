<script setup lang="ts">
// The restore answer. RolledBack is the field that matters: it is true when a
// failure removed everything this run created, and RollbackErrors names the
// cleanups that could not be completed. Images are always kept — they are
// reusable and were not created by the run.
import { computed } from 'vue'
import type { DockerBackupRestoreResult } from '../../../api/docker'
import { UiAlert, UiTag } from '../../../components/ui'

const props = defineProps<{ result: DockerBackupRestoreResult }>()

// A refused preflight — or a failure before the first write — records the
// conflicts and no project: nothing was restored, so this summary must never
// claim a finished restore. The dialog normally does not pass such a result at
// all; this is the guard for the one that slips through.
const refused = computed(
  () => (props.result.conflicts?.length ?? 0) > 0 || !props.result.project,
)
const failed = computed(
  () =>
    refused.value ||
    props.result.rolled_back ||
    (props.result.rollback_errors?.length ?? 0) > 0,
)
const objects = computed(() => [
  { title: '镜像', items: props.result.images ?? [] },
  { title: '命名卷', items: props.result.volumes ?? [] },
  { title: 'bind', items: props.result.binds ?? [] },
])
const published = computed(() => props.result.published_ports ?? [])
const changes = computed(() => props.result.port_changes ?? [])
const ownership = computed(() => props.result.ownership ?? [])

const OWNER_SOURCE: Record<string, string> = {
  manifest: '按归档原样',
  global: '全局 uid/gid',
  bind_ownership: '逐项 bind',
  volume_ownership: '逐项卷',
}

function ownerSource(source: string): string {
  return OWNER_SOURCE[source] ?? source
}

function ownerText(item: { uid?: number; gid?: number }): string {
  if (item.uid === undefined && item.gid === undefined) return '逐条目保留'
  const uid = item.uid === undefined ? '保持' : String(item.uid)
  const gid = item.gid === undefined ? '保持' : String(item.gid)
  return `${uid}:${gid}`
}

function portText(item: { host: string; port: number; proto: string }): string {
  return `${item.host}:${item.port}/${item.proto}`
}
</script>

<template>
  <section class="result" aria-label="恢复结果">
    <UiAlert v-if="refused" type="warning" title="恢复没有写入任何数据">
      预检拒绝了这次恢复（或恢复在写入前就失败），目标主机上没有任何改动。按冲突列表处理后重新导入。
    </UiAlert>
    <UiAlert
      v-else-if="!failed"
      type="success"
      :title="result.started ? '恢复完成，项目已启动' : '恢复完成（未启动）'"
    >
      项目 <code class="mono">{{ result.project }}</code> 已落到
      <code class="mono">{{ result.project_dir }}</code>。
      <template v-if="!result.started">
        文件、镜像、卷和 bind 已就位；确认 compose 与数据后再手动启动。
      </template>
    </UiAlert>
    <UiAlert v-else type="error" title="恢复失败并已回滚">
      本次新建的项目目录与卷已删除，镜像保留（可直接复用）。
      <template v-if="result.rollback_errors?.length">
        以下清理没有完成，需要手工处理：
      </template>
      <template v-else> 没有发现未完成的清理项。 </template>
    </UiAlert>
    <ul v-if="result.rollback_errors?.length" class="list">
      <li v-for="item in result.rollback_errors" :key="item">{{ item }}</li>
    </ul>

    <div class="tags">
      <UiTag size="small" :color="result.started ? 'green' : 'gray'">
        {{ result.started ? '已启动' : '未启动' }}
      </UiTag>
      <UiTag v-if="result.rolled_back" size="small" color="red">已回滚</UiTag>
    </div>

    <div v-if="published.length" class="group">
      <p class="label">归档发布的端口（{{ published.length }}）</p>
      <ul class="list">
        <li v-for="item in published" :key="`${item.file}:${item.service}:${item.proto}:${item.port}`">
          <code class="mono">{{ portText(item) }}</code>
          <span class="action">{{ item.service || '（未命名服务）' }}</span>
          <span v-if="item.container" class="hint">→ 容器 {{ item.container }}</span>
          <span class="hint">{{ item.file }}</span>
        </li>
      </ul>
    </div>

    <div v-if="changes.length" class="group">
      <p class="label">端口改写（{{ changes.length }}）</p>
      <ul class="list">
        <li v-for="item in changes" :key="`${item.file}:${item.service}:${item.proto}:${item.old}`">
          <code class="mono">{{ item.service || '（未命名服务）' }}</code>
          <span class="action">{{ item.old }} → {{ item.new }}</span>
          <span class="hint">{{ item.file }} · {{ item.host }}/{{ item.proto }}</span>
          <span v-if="item.container" class="hint">容器端口 {{ item.container }} 不变</span>
        </li>
      </ul>
      <p class="hint">只改了恢复后的 compose 文件；归档本身没有改动。</p>
    </div>

    <div v-if="ownership.length" class="group">
      <p class="label">属主（{{ ownership.length }}）</p>
      <ul class="list">
        <li v-for="item in ownership" :key="`${item.kind}:${item.name}`">
          <code class="mono">{{ item.kind }} {{ item.name }}</code>
          <span class="action">{{ ownerSource(item.source) }} · {{ ownerText(item) }}</span>
          <span class="hint">{{ item.files ?? 0 }} 个条目本次改了属主</span>
        </li>
      </ul>
    </div>

    <div v-for="group in objects" :key="group.title" class="group">
      <p class="label">{{ group.title }}（{{ group.items.length }}）</p>
      <ul v-if="group.items.length" class="list">
        <li v-for="item in group.items" :key="`${group.title}:${item.name}`">
          <code class="mono">{{ item.name }}</code>
          <span class="action">{{ item.action }}</span>
          <span v-if="item.detail" class="hint">{{ item.detail }}</span>
        </li>
      </ul>
      <p v-else class="hint">没有{{ group.title }}需要恢复</p>
    </div>

    <div v-if="result.files?.length" class="group">
      <p class="label">compose 文件（{{ result.files.length }}）</p>
      <ul class="list">
        <li v-for="file in result.files" :key="file" class="mono">{{ file }}</li>
      </ul>
    </div>

    <div v-if="result.warnings?.length" class="group">
      <p class="label">警告</p>
      <ul class="list">
        <li v-for="item in result.warnings" :key="item">{{ item }}</li>
      </ul>
    </div>
    <div v-if="result.unsupported?.length" class="group">
      <p class="label">未恢复（需要手工准备）</p>
      <ul class="list">
        <li v-for="item in result.unsupported" :key="item">{{ item }}</li>
      </ul>
    </div>
  </section>
</template>

<style scoped>
.result {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.tags {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.group {
  min-width: 0;
}

.label {
  margin: 0;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  font-weight: 600;
}

.list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: var(--sp-4) 0 0;
  padding-left: var(--sp-16);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.list li {
  overflow-wrap: anywhere;
}

.action {
  margin-left: var(--sp-8);
  color: rgb(var(--primary-6));
}

.mono {
  font-family: var(--font-mono);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
