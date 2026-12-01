<script setup lang="ts">
// The route stays tiny so the dashboard can grow without taking the router
// shell with it. All fetching, tabs and states live under views/dashboard.
import DashboardView from './dashboard/DashboardView.vue'
</script>

<template>
  <DashboardView />
</template>
