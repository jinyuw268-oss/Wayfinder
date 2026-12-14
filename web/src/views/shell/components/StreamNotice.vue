<!-- 实时流出问题时的说明(放在对应卡片里):断线时显示断开原因与重连,数据源报错时显示后端给出的原因。 -->
<script setup lang="ts" generic="T">
import { computed } from 'vue'
import { Unplug } from '@lucide/vue'
import type { Stream } from '@/composables/useStream'
import { describeError } from '@/views/shared'

const props = defineProps<{ stream: Stream<T> }>()

const text = computed(() => {
  const err = props.stream.error.value
  if (!err) return ''
  return err.code === 'network' ? describeError(err) : `实时数据暂不可用，恢复后自动继续。原因：${describeError(err)}`
})
</script>

<template>
  <p v-if="text" class="wf-banner wf-banner--warn stream-notice" role="status">
    <Unplug :size="16" class="stream-notice__icon" aria-hidden="true" />
    <span>{{ text }}</span>
  </p>
</template>

<style scoped>
.stream-notice {
  word-break: break-word;
}

.stream-notice__icon {
  flex: none;
  margin-top: calc(var(--wf-space-1) / 2);
  color: var(--wf-warn);
}
</style>
