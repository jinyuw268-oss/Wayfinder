<!-- 应用根组件(契约文件:改动需同步 contracts.lock):按路由 meta.layout 选择整页或带侧栏的外壳。 -->
<script setup lang="ts">
import { computed, watch } from 'vue'
import { RouterView, useRoute } from 'vue-router'
import AppShell from '@/components/AppShell.vue'
import ToastHost from '@/components/ToastHost.vue'
import { loadAppearance } from '@/composables/useAppearance'
import { useSession } from '@/composables/useSession'

const route = useRoute()
const bare = computed(() => route.meta.layout === 'bare')
const { state } = useSession()

watch(
  () => state.value?.authenticated,
  (authed) => {
    if (authed) void loadAppearance()
  },
  { immediate: true },
)
</script>

<template>
  <RouterView v-if="bare" />
  <AppShell v-else />
  <ToastHost />
</template>
