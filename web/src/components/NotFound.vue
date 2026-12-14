<!-- 页面不存在(契约文件:改动需同步 contracts.lock)。 -->
<script setup lang="ts">
import { RouterLink } from 'vue-router'
import EmptyState from './EmptyState.vue'
</script>

<template>
  <EmptyState title="页面不存在" description="地址可能输错了，或该页面已经移走。">
    <RouterLink class="wf-btn" :to="{ name: 'overview' }">回到概览</RouterLink>
  </EmptyState>
</template>
