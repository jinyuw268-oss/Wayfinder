// 最近一段时间的采样(时间为秒),给曲线图用:超出窗口的点丢掉;实时流出错或停顿过久时插入空点,让曲线断开。
import { shallowRef, type ShallowRef } from 'vue'

export interface TrendData {
  /** 采样时刻(秒),递增。 */
  t: number[]
  /** 每条曲线一列,与 t 等长;null 表示这一刻没有值。 */
  values: (number | null)[][]
}

/** 两次采样相隔超过这么多秒时让曲线断开。 */
const MAX_GAP_SEC = 30
/** 两次采样相隔不到这么多秒时只保留新的一个(如单次读取与实时流的第一条几乎同时到达)。 */
const MIN_STEP_SEC = 0.5

export function emptyTrend(lines: number): TrendData {
  return { t: [], values: Array.from({ length: lines }, () => []) }
}

/** 追加一次采样,返回新的 TrendData(原对象不变,便于 shallowRef 触发更新)。breakBefore 为 true 时与上一个点断开。 */
export function appendSample(
  d: TrendData,
  atSec: number,
  sample: readonly (number | null)[],
  windowSec: number,
  breakBefore = false,
): TrendData {
  const t = d.t.slice()
  const values = d.values.map((line) => line.slice())
  const last = t[t.length - 1]
  if (last !== undefined && !breakBefore && atSec - last < MIN_STEP_SEC) {
    for (const [i, line] of values.entries()) line[line.length - 1] = sample[i] ?? null
    return { t, values }
  }
  const at = last !== undefined && atSec <= last ? last + MIN_STEP_SEC : atSec
  if (last !== undefined && (breakBefore || at - last > MAX_GAP_SEC)) {
    t.push((last + at) / 2)
    for (const line of values) line.push(null)
  }
  t.push(at)
  values.forEach((line, i) => line.push(sample[i] ?? null))
  // 保留窗口左边界之前的一个点,曲线从左边缘进入而不是凭空开始。
  let cut = 0
  while (cut < t.length - 1 && (t[cut + 1] ?? at) < at - windowSec) cut++
  return cut > 0 ? { t: t.slice(cut), values: values.map((line) => line.slice(cut)) } : { t, values }
}

/** fromSec 之后是否有任何非空值。 */
export function hasPoints(d: TrendData, fromSec: number): boolean {
  for (let i = d.t.length - 1; i >= 0 && (d.t[i] ?? 0) >= fromSec; i--) {
    if (d.values.some((line) => line[i] != null)) return true
  }
  return false
}

export interface TrendRecorder {
  trend: Readonly<ShallowRef<TrendData>>
  /** 按收到的时刻记录一次采样。 */
  record: (sample: readonly (number | null)[], atSec?: number) => void
  /** 下一次采样与之前的点断开(实时流出错或断线时调用)。 */
  markBreak: () => void
}

export function createRecorder(lines: number, windowSec: number): TrendRecorder {
  const trend = shallowRef(emptyTrend(lines))
  let breakNext = false
  return {
    trend,
    record(sample, atSec) {
      const at = atSec !== undefined && Number.isFinite(atSec) ? atSec : Date.now() / 1000
      trend.value = appendSample(trend.value, at, sample, windowSec, breakNext)
      breakNext = false
    },
    markBreak() {
      breakNext = true
    },
  }
}
