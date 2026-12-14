<!-- 指南里的一段文字:反引号括起的部分按代码显示(见 content.ts 的 segments)。 -->
<script setup lang="ts">
import { computed } from 'vue'
import { segments } from '../content'

const props = defineProps<{ text: string }>()
const parts = computed(() => segments(props.text))
</script>

<template>
  <template v-for="(p, i) in parts" :key="i">
    <code v-if="p.code" class="guide-text__code">{{ p.text }}</code>
    <template v-else>{{ p.text }}</template>
  </template>
</template>

<style scoped>
.guide-text__code {
  padding: 0 var(--wf-space-1);
  border-radius: var(--wf-radius-sm);
  background: var(--wf-surface-2);
  overflow-wrap: anywhere;
}
</style>
