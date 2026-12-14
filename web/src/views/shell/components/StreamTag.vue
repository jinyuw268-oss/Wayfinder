<!-- 实时流的连接状态标签(实时 / 连接中 / 重连中 / 不可用),颜色加文字;具体原因放 title,卡片里另有文字说明。 -->
<script setup lang="ts" generic="T">
import { computed } from 'vue'
import type { Stream } from '@/composables/useStream'
import type { Tone } from '@/styles/semantic'
import { describeError } from '@/views/shared'

const props = defineProps<{ stream: Stream<T> }>()

const view = computed<{ tone: Tone; label: string; title?: string }>(() => {
  const err = props.stream.error.value
  if (err) return { tone: 'warn', label: err.code === 'network' ? '重连中' : '不可用', title: describeError(err) }
  if (props.stream.connected.value) return { tone: 'ok', label: '实时' }
  return { tone: 'neutral', label: '连接中' }
})
</script>

<template>
  <span class="wf-tag" :class="`wf-tag--${view.tone}`" :title="view.title">{{ view.label }}</span>
</template>
