<!--
  线路标记:颜色和编号一起出现。直连、拒绝用固定标记。单个节点没有编号,只用中性圆点。
-->
<script setup lang="ts">
import { computed } from 'vue'
import { lineColorVar } from '@/styles/semantic'

const props = defineProps<{
  kind: 'line' | 'direct' | 'reject' | 'node'
  color?: number
  number?: number
}>()

const label = computed(() => {
  if (props.kind === 'direct') return '直'
  if (props.kind === 'reject') return '拒'
  if (props.kind === 'line') return String(props.number ?? '')
  return ''
})

const barColor = computed(() => {
  if (props.kind === 'direct') return 'var(--wf-line-direct)'
  if (props.kind === 'reject') return 'var(--wf-line-reject)'
  if (props.kind === 'line') return lineColorVar(props.color ?? 0)
  return ''
})
</script>

<template>
  <span class="mark" :class="`mark--${kind}`">
    <span v-if="kind !== 'node'" class="mark__bar" :style="{ background: barColor }" aria-hidden="true" />
    <span v-if="kind !== 'node'" class="mark__label">{{ label }}</span>
    <span v-else class="mark__dot" aria-hidden="true" />
  </span>
</template>

<style scoped>
.mark {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-1);
  min-width: 0;
}

.mark__bar {
  flex: none;
  width: 10px;
  align-self: stretch;
  min-height: 1em;
  border-radius: 2px;
}

.mark__label {
  display: inline-block;
  width: 1em;
  font-size: var(--wf-text-xs);
  font-weight: var(--wf-weight-bold);
  line-height: 1;
  text-align: center;
}

.mark__dot {
  flex: none;
  width: 8px;
  height: 8px;
  border-radius: var(--wf-radius-pill);
  background: var(--wf-line-node);
}
</style>
