<script setup lang="ts">
import UsersCard from './UsersCard.vue'
import APIKeysCard from './APIKeysCard.vue'
</script>

<template>
  <div class="stack">
    <UsersCard />
    <APIKeysCard />
  </div>
</template>

<style scoped>
.stack {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
}
</style>
