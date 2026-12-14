<!--
  概览里带曲线的卡片(流量 / 内存)的外框:标题与实时流状态;读不到时显示原因,读取中显示「正在读取」;
  有读数时显示当前值(默认插槽)、非实时读数的读到时刻与最近 2 分钟的曲线;实时流出问题时显示原因。
-->
<script setup lang="ts" generic="T extends { at: string }">
import { computed, useId } from 'vue'
import LoadingState from '@/components/LoadingState.vue'
import type { Stream } from '@/composables/useStream'
import { formatTime } from '@/views/shared'
import StreamNotice from '@/views/shell/components/StreamNotice.vue'
import StreamTag from '@/views/shell/components/StreamTag.vue'
import { CHART_WINDOW_SEC, sameReason, type Reading } from '@/views/shell/runtime'
import { hasPoints, type TrendData } from '@/views/shell/trend'
import type { ChartLine } from '../chart'
import ReasonNote from './ReasonNote.vue'
import TrendChart from './TrendChart.vue'

const props = defineProps<{
  title: string
  stream: Stream<T>
  reading: Reading<T>
  trend: TrendData
  lines: readonly ChartLine[]
  /** 曲线右边缘的时刻(秒)。 */
  endSec: number
  /** 纵轴刻度的文字。 */
  format: (v: number) => string
  /** 纵轴上限至少到多少。 */
  floor: number
  /** 曲线的文字说明(当前值)。 */
  chartLabel: string
  windowLabel?: string
  xMarks?: boolean
  height?: number
}>()

defineSlots<{ default: (p: { sample: T }) => unknown }>()

const titleId = useId()
const windowMin = CHART_WINDOW_SEC / 60
const showChart = computed(() => hasPoints(props.trend, props.endSec - CHART_WINDOW_SEC))
/** 读不到的原因就是实时流的错误时,只在原因里说一次。 */
const showNotice = computed(() => {
  const err = props.stream.error.value
  return !!err && (props.reading.sample !== undefined || !sameReason(props.reading.reason, err))
})
</script>

<template>
  <section class="wf-card trend-card" :aria-labelledby="titleId">
    <header class="wf-card__header">
      <h2 :id="titleId" class="wf-card__title">{{ title }}</h2>
      <StreamTag :stream="stream" />
      <span class="wf-spacer" />
      <span v-if="windowLabel !== ''" class="trend-card__window">{{ windowLabel ?? `最近 ${windowMin} 分钟` }}</span>
    </header>
    <div class="trend-card__body">
      <StreamNotice v-if="showNotice" :stream="stream" />
      <template v-if="reading.sample">
        <slot :sample="reading.sample" />
        <p v-if="!reading.live" class="trend-card__note">显示的是 {{ formatTime(reading.sample.at) }} 读到的数值</p>
        <TrendChart
          v-if="showChart"
          :trend="trend"
          :lines="lines"
          :window-sec="CHART_WINDOW_SEC"
          :end-sec="endSec"
          :format="format"
          :floor="floor"
          :label="chartLabel"
          :x-marks="xMarks"
          :height="height"
        />
        <p v-else class="trend-card__note">等实时数据画出曲线。</p>
      </template>
      <ReasonNote v-else-if="reading.reason" :reason="reading.reason" />
      <LoadingState v-else />
    </div>
  </section>
</template>

<style scoped>
.trend-card {
  min-width: 0;
}

.trend-card__window {
  font-size: var(--wf-text-xs);
  color: var(--wf-text-3);
}

.trend-card__body {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.trend-card__note {
  font-size: var(--wf-text-xs);
  color: var(--wf-text-3);
}
</style>
