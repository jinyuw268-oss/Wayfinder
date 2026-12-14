<!--
  读取失败的错误块:ErrorState(原因、错误码、倒计时、立即重试),下方补上后端 message 之外的信息
  (需先停用的服务、要等的秒数、内核状态码与原文,即 describeErrorDetail),没有就不显示;
  默认插槽放页面自己的附注,显示在补充行下面,同一块底色。附注按条件显示时把 v-if 写在 <template #default> 上,不显示时不留空白。
  ResourceState 的两种错误都是它;读取失败时页面上其他内容仍要照常显示、不能套 ResourceState 的地方直接用它。
  原因和提示条里的一样（errorReason）：带字段的报错不显示开头的路径。
  用法:<ReadErrorBlock :error="res.error.value" :retry-in-ms="res.retryInMs.value" @retry="res.reload()"><p>附注</p></ReadErrorBlock>
-->
<script setup lang="ts">
import { computed } from 'vue'
import { ApiError } from '@/api'
import ErrorState from '@/components/ErrorState.vue'
import { describeErrorDetail } from './action'
import { errorReason } from './fieldErrors'

const props = withDefaults(
  defineProps<{
    error: ApiError
    /** 距下一次自动重试的毫秒数(useResource 的 retryInMs)。 */
    retryInMs?: number
    /** 紧凑样式(有旧数据时放在内容上方)。 */
    compact?: boolean
  }>(),
  { retryInMs: undefined, compact: false },
)
defineEmits<{ retry: [] }>()
defineSlots<{
  /** 页面自己的附注,显示在补充行下面。 */
  default?: () => unknown
}>()

/** ErrorState 没有显示、describeError 会补上的信息(需先停用的服务、要等的秒数、内核状态码与原文)。 */
const details = computed(() => describeErrorDetail(props.error))

/** ErrorState 原样显示 message：换成给人看的原因，错误码、状态与 detail 不变。 */
const shown = computed(() => {
  const e = props.error
  const reason = errorReason(e)
  return reason === e.message ? e : new ApiError(e.status, e.code, reason, e.detail)
})
</script>

<template>
  <div
    class="read-error"
    :class="{ 'read-error--compact': compact, 'read-error--extended': details.length > 0 || !!$slots.default }"
  >
    <ErrorState :error="shown" :retry-in-ms="retryInMs" :compact="compact" @retry="$emit('retry')" />
    <div v-if="details.length || $slots.default" class="read-error__details">
      <p v-for="(d, i) in details" :key="i">{{ d }}</p>
      <slot />
    </div>
  </div>
</template>

<style scoped>
/* 有补充信息或附注时,接在 ErrorState 的红底下方连成一块;左边与 ErrorState 的正文对齐(内边距 + 图标 + 间距)。 */
.read-error--extended {
  border-radius: var(--wf-radius-md);
  background: var(--wf-danger-soft);
}

.read-error__details {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  margin-top: calc(-1 * var(--wf-space-2));
  padding: 0 var(--wf-space-4) var(--wf-space-4) calc(var(--wf-space-4) + var(--wf-space-5) + var(--wf-space-3));
  font-size: var(--wf-text-sm);
  word-break: break-word;
}

.read-error--compact .read-error__details {
  margin-top: calc(-1 * var(--wf-space-1));
  padding: 0 var(--wf-space-3) var(--wf-space-2) calc(var(--wf-space-3) + var(--wf-space-4) + var(--wf-space-3));
}
</style>
