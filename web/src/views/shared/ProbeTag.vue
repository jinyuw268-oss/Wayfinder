<!--
  测速结果标签:状态文案与色调取 styles/semantic.ts 的 nodeStatus;良好 / 偏高带延迟毫秒,状态码不符带状态码,失败原因放在 title。
  用法:<ProbeTag :probe="node.probe" />
-->
<script setup lang="ts">
import { computed } from 'vue'
import type { NodeProbe } from '@/api'
import { nodeStatus } from '@/styles/semantic'
import { formatDateTime, formatDelay } from './format'

const props = defineProps<{ probe: NodeProbe }>()

const semantic = computed(() => nodeStatus[props.probe.status])
const text = computed(() => {
  const p = props.probe
  const base = semantic.value.label
  if ((p.status === 'ok' || p.status === 'slow') && p.delayMs !== undefined)
    return `${base} · ${formatDelay(p.delayMs)}`
  if (p.status === 'unexpected' && p.statusCode !== undefined) return `${base} · HTTP ${p.statusCode}`
  return base
})
const title = computed(() => {
  const p = props.probe
  const parts: string[] = []
  if (p.reason) parts.push(p.reason)
  if (p.testedAt) parts.push(`测速时间 ${formatDateTime(p.testedAt)}`)
  return parts.join('\n') || undefined
})
</script>

<template>
  <span class="wf-tag" :class="`wf-tag--${semantic.tone}`" :title="title">{{ text }}</span>
</template>
