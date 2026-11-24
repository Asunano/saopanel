<script setup lang="ts">
import { ref } from 'vue'
import { UiAlert, UiButton, UiTag, UiTextarea } from '../../../components/ui'
import {
  DatabaseError,
  queryDatabase,
  type DatabaseResult,
} from '../../../api/database'
import ResultTable from './ResultTable.vue'

const props = defineProps<{ sourceId: string; enabled: boolean }>()

const sql = ref('SELECT 1 AS ok')
const result = ref<DatabaseResult | null>(null)
const loading = ref(false)
const error = ref('')

async function run() {
  if (!props.enabled) return
  loading.value = true
  error.value = ''
  try {
    result.value = await queryDatabase(props.sourceId, sql.value)
  } catch (e) {
    error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
    result.value = null
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="query">
    <UiAlert v-if="!enabled" type="warning">
      查询已关闭。先在上方开启 query_enabled，才允许 preview/query。
    </UiAlert>
    <UiAlert type="info">
      只读查询：SQLite 使用 <code>mode=ro</code> 和 <code>query_only</code>；
      MySQL/Postgres 使用只读事务和 statement timeout。只允许 SELECT/WITH；
      有审计，不需要审批。
    </UiAlert>
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>

    <UiTextarea
      v-model="sql"
      :disabled="!enabled"
      :auto-size="{ minRows: 6, maxRows: 16 }"
      placeholder="SELECT ..."
    />
    <div class="row">
      <UiButton type="primary" :disabled="!enabled || !sql.trim()" :loading="loading" @click="run">
        执行只读查询
      </UiButton>
      <UiTag size="small">200 行 / 256 KiB / 5 秒</UiTag>
      <UiTag size="small">SQL 最大 8 KiB</UiTag>
    </div>

    <ResultTable v-if="result" :result="result" />
  </div>
</template>

<style scoped>
.query {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
}
</style>
