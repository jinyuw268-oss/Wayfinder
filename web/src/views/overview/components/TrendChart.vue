<!--
  最近一段时间的曲线(uPlot)。颜色与字体运行时从 --wf-* 变量读取,亮 / 暗配色或字体切换时重建;宽度随容器变化。
  读屏软件读到的是 label(当前值的文字说明),卡片里另有可见的当前值。
-->
<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import uPlot from 'uplot'
import type { TrendData } from '@/views/shell/trend'
import { chartOptions, type ChartLine } from '../chart'

const props = withDefaults(
  defineProps<{
    trend: TrendData
    lines: readonly ChartLine[]
    /** 横轴显示最近多少秒。 */
    windowSec: number
    /** 右边缘的时刻(秒)。 */
    endSec: number
    format: (v: number) => string
    /** 给读屏软件的文字说明。 */
    label: string
    floor?: number
    height?: number
    xMarks?: boolean
  }>(),
  { floor: 1, height: 140, xMarks: false },
)

const host = ref<HTMLDivElement>()
const scheme = window.matchMedia('(prefers-color-scheme: dark)')
let plot: uPlot | undefined
let resize: ResizeObserver | undefined
let theme: MutationObserver | undefined

const data = (): uPlot.AlignedData => [props.trend.t, ...props.trend.values]
/** 右边缘取当前时刻与最新一个点中较晚的,刚收到的点不会落在图外。 */
const edge = () => Math.max(props.endSec, props.trend.t.at(-1) ?? props.endSec)

function build() {
  const el = host.value
  if (!el) return
  plot?.destroy()
  const spec = {
    lines: props.lines,
    windowSec: props.windowSec,
    endSec: edge,
    format: props.format,
    floor: props.floor,
    height: props.height,
    xMarks: props.xMarks,
  }
  plot = new uPlot(chartOptions(el, Math.max(1, Math.floor(el.clientWidth)), spec), data(), el)
}

onMounted(() => {
  build()
  const el = host.value
  if (el) {
    resize = new ResizeObserver(() => {
      const width = Math.floor(el.clientWidth)
      if (plot && width > 0 && width !== plot.width) plot.setSize({ width, height: props.height })
    })
    resize.observe(el)
  }
  theme = new MutationObserver(build)
  theme.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme', 'data-font'] })
  scheme.addEventListener('change', build)
})

onBeforeUnmount(() => {
  resize?.disconnect()
  theme?.disconnect()
  scheme.removeEventListener('change', build)
  plot?.destroy()
  plot = undefined
})

watch(
  () => [props.trend, props.endSec],
  () => plot?.setData(data()),
)
</script>

<template>
  <div ref="host" class="trend-chart" role="img" :aria-label="label" />
</template>

<style scoped>
.trend-chart {
  min-width: 0;
  overflow: hidden;
}

.trend-chart :deep(.u-wrap) {
  position: relative;
  user-select: none;
}

.trend-chart :deep(.u-under),
.trend-chart :deep(.u-over),
.trend-chart :deep(.u-axis) {
  position: absolute;
}

.trend-chart :deep(.u-under) {
  overflow: hidden;
}

.trend-chart :deep(canvas) {
  display: block;
  position: relative;
  width: 100%;
  height: 100%;
}
</style>
