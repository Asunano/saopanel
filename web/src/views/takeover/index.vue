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
      description="探测宿主 Nginx/PHP-FPM/MariaDB/PostgreSQL/Redis 并以受控方式接管 Nginx；所有写操作需预演 + 主机名确认"
    />
    <HostTakeover :admin="isAdmin" />
  </PageShell>
</template>
