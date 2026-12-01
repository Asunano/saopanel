<script setup lang="ts">
import { computed } from 'vue'
import { PageHeader, PageShell } from '../../components/ui'
import { session } from '../../state'
import HostTakeover from '../system/components/HostTakeover.vue'

const isAdmin = computed(() => session.user?.role === 'admin')
</script>

<template>
  <PageShell>
    <PageHeader
      title="接管"
      description="按“检测 → 预演 → 应用/回滚”接管宿主 Nginx；检测只读，应用需有效 plan token 与主机名确认，失败自动回滚"
    />
    <HostTakeover :admin="isAdmin" />
  </PageShell>
</template>
