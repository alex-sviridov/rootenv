<script setup>
import { onMounted, watch } from 'vue'
import { RouterView } from 'vue-router'
import AppHeader from '@/components/ui/AppHeader.vue'
import { useUserStore } from '@/stores/user'
import { useAttemptsStore } from '@/stores/attempts'

const userStore = useUserStore()
const attemptsStore = useAttemptsStore()

watch(() => userStore.isAuthenticated, (isAuthenticated) => {
  if (isAuthenticated) attemptsStore.loadActiveAttempt()
  // A full page load closes the terminals and forgets everything about the user.
  else window.location.assign('/login')
})

onMounted(() => userStore.init())
</script>

<template>
  <div class="flex flex-col h-screen bg-slate-950">
    <AppHeader />
    <main class="flex-1 overflow-y-auto">
      <RouterView v-slot="{ Component, route }">
        <component :is="Component" :key="route.path" />
      </RouterView>
    </main>
  </div>
</template>
