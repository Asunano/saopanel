<script setup lang="ts">
// The preflight conflicts of a refused restore. The backend answers these as a
// list and refuses to write while any of them exists; this list explains what
// the operator can do, and which part the page itself can fix.
//
// A port conflict is editable: the agent reports the mapping, and the restore
// request carries `port_overrides` that move only the host side of the restored
// compose file (the archive is never touched). The row's old token comes from
// the reported compose spelling, so a mapping the report cannot describe is
// shown read-only instead of being guessed. Everything else (bind, image, arch)
// is host-side work: the page says so and keeps the restore blocked.
import { computed, ref } from 'vue'
import type {
  DockerBackupConflict,
  DockerBackupPortMapping,
} from '../../../api/docker'
import { UiButton, UiInput } from '../../../components/ui'
import {
  busyPorts,
  planPortOverrides,
  portConflictRows,
  randomPortToken,
} from '../backupOptions'

const props = withDefaults(
  defineProps<{
    conflicts: DockerBackupConflict[]
    /** The bundle's own ports, so a rewrite cannot duplicate one of them. */
    published?: DockerBackupPortMapping[]
    busy?: boolean
  }>(),
  { published: () => [], busy: false },
)
const drafts = defineModel<Record<string, string>>('drafts', { required: true })

const rows = computed(() => portConflictRows(props.conflicts))
const busyAddresses = computed(() => busyPorts(props.conflicts))
const plan = computed(() =>
  planPortOverrides({
    rows: rows.value,
    drafts: drafts.value,
    published: props.published,
    busy: busyAddresses.value,
  }),
)
const pickFailed = ref(false)

const KIND_LABEL: Record<string, string> = {
  project: '项目冲突',
  volume: '卷冲突',
  bind: 'bind 目录冲突',
  image: '镜像冲突',
  port: '宿主端口冲突',
  arch: '架构不匹配',
}

const KIND_HINT: Record<string, string> = {
  project: '目标项目目录或项目映射已存在。用「导入为项目」换一个名字，后端会创建新目录。',
  volume: '卷默认拒绝覆盖。选择「跳过已存在的卷」保留原数据，或先在目标主机删除该卷。',
  bind: 'bind 目标已存在，后端不覆盖它。请先移走目标主机上的同名目录再恢复。',
  image: '同名 tag 指向了不同镜像。删除冲突 tag，或先在源项目把镜像引用改成别的名字再导出。',
  port: '被占用的宿主端口可以直接改写：面板生成 port_overrides，只改恢复后的 compose 文件。',
  arch: '源架构与目标主机不一致，恢复不做跨架构转换。请在相同架构的主机导入。',
}

const groups = computed(() => {
  const order = ['project', 'volume', 'bind', 'image', 'port', 'arch']
  const map = new Map<string, DockerBackupConflict[]>()
  for (const conflict of props.conflicts) {
    const list = map.get(conflict.kind) ?? []
    list.push(conflict)
    map.set(conflict.kind, list)
  }
  return [...map.entries()]
    .sort((a, b) => {
      const ai = order.indexOf(a[0])
      const bi = order.indexOf(b[0])
      return (ai < 0 ? order.length : ai) - (bi < 0 ? order.length : bi)
    })
    .map(([kind, list]) => ({ kind, list }))
})

function kindLabel(kind: string): string {
  return KIND_LABEL[kind] ?? `未知冲突（${kind}）`
}

function kindHint(kind: string): string {
  return KIND_HINT[kind] ?? '后端没有说明这个冲突的处理方式，请按 detail 的描述手工处理。'
}

function keyOf(conflict: DockerBackupConflict, index: number): string {
  return `${conflict.kind}:${conflict.name}:${index}`
}

// Port group: a conflict without structured mappings cannot be rewritten here.
function withoutMappings(group: DockerBackupConflict[]): DockerBackupConflict[] {
  return group.filter((conflict) => !conflict.ports?.length)
}

function update(rowKey: string, value: string) {
  drafts.value = { ...drafts.value, [rowKey]: value }
}

function pick(rowKey: string) {
  const row = rows.value.find((item) => item.key === rowKey)
  if (!row) return
  const token = randomPortToken(row, {
    rows: rows.value,
    drafts: drafts.value,
    published: props.published,
    busy: busyAddresses.value,
  })
  pickFailed.value = !token
  if (token) update(row.key, token)
}

function rowTitle(rowKey: string): string {
  const row = rows.value.find((item) => item.key === rowKey)
  if (!row) return ''
  return `${row.host}:${row.occupied.join('/')}/${row.proto}`
}
</script>

<template>
  <section class="conflicts" aria-label="恢复冲突">
    <div v-for="group in groups" :key="group.kind" class="group">
      <p class="label">{{ kindLabel(group.kind) }}（{{ group.list.length }}）</p>
      <p class="hint">{{ kindHint(group.kind) }}</p>
      <ul v-if="group.kind !== 'port' || withoutMappings(group.list).length" class="list">
        <li
          v-for="(conflict, index) in group.kind === 'port' ? withoutMappings(group.list) : group.list"
          :key="keyOf(conflict, index)"
        >
          <code class="mono">{{ conflict.name }}</code>
          <span>{{ conflict.detail }}</span>
          <span v-if="group.kind === 'port'">（报告没有给出可改写的映射：请在目标主机释放该端口）</span>
        </li>
      </ul>

      <div v-if="group.kind === 'port' && rows.length" class="port-rows">
        <div v-for="row in rows" :key="row.key" class="port-row">
          <p class="port-head">
            <code class="mono">{{ row.host }}:{{ row.occupied.join('/') }}/{{ row.proto }}</code>
            <span>服务 {{ row.service || '（未命名）' }} · {{ row.file }} · 原映射 {{ row.raw || row.old }}</span>
          </p>
          <div class="port-edit">
            <UiInput
              :model-value="drafts[row.key] ?? ''"
              :placeholder="row.old || '无可改写的旧端口'"
              :disabled="busy || !row.old"
              :aria-label="`${rowTitle(row.key)} 的新宿主端口`"
              @update:model-value="(value: string) => update(row.key, value)"
            />
            <UiButton size="small" :disabled="busy || !row.old" @click="pick(row.key)">
              随机可用端口
            </UiButton>
          </div>
          <p v-if="plan.errors[row.key]" class="error">{{ plan.errors[row.key] }}</p>
          <p v-else class="hint">
            留空则无法恢复；填写后只改这一个映射的宿主端口（容器端口不变）。范围映射必须保持同样长度。
          </p>
        </div>
        <p v-if="pickFailed" class="error">
          没有在已知端口之外找到可用的随机值，请手工填写。
        </p>
        <p class="hint">
          「随机可用端口」只避开面板已知的占用（备份包已发布端口、上面这些冲突），
          面板无法向节点查询实时空闲；最终以节点预检为准。预检拒绝会结束这次导入会话，
          需要重新上传归档，所以请在提交前确认端口。
        </p>
      </div>
    </div>
  </section>
</template>

<style scoped>
.conflicts {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.group {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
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
  margin: 0;
  padding-left: var(--sp-16);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.list li {
  overflow-wrap: anywhere;
}

.port-rows {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-4);
}

.port-row {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
}

.port-head {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4) var(--sp-8);
  margin: 0;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.port-edit {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.port-edit > :first-child {
  flex: 1 1 var(--size-160);
}

.mono {
  margin-right: var(--sp-8);
  font-family: var(--font-mono);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.error {
  margin: 0;
  color: rgb(var(--danger-6));
  font-size: var(--fs-hint);
}
</style>
