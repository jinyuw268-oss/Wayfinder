// 概览页与侧栏底部共用的运行数据:overview 定时快照(约 5 秒一次)与 trafficStream 实时流(附最近约 2 分钟的速率曲线)。
// 整个应用各只开一份,按使用者计数;最后一个使用者离开 2 秒后才关闭,切换页面时不反复重连。
// useOverviewSource / useTrafficSource 只在组件 setup 里调用,组件卸载时自动退订。
import { effectScope, onScopeDispose, ref, watch, type EffectScope, type Ref, type ShallowRef } from 'vue'
import { api, type ApiError, type ErrorInfo, type KernelStatus, type OverviewSnapshot, type TrafficSample } from '@/api'
import { useResource, type Resource } from '@/composables/useResource'
import { useSession } from '@/composables/useSession'
import { useStream, type Stream } from '@/composables/useStream'
import { createRecorder, type TrendData } from './trend'

/** 概览快照的刷新间隔。 */
export const OVERVIEW_POLL_MS = 5000
/** 曲线图显示最近多少秒。 */
export const CHART_WINDOW_SEC = 120
const CLOSE_DELAY_MS = 2000

/** 一项数据读不到的原因:请求或实时流的错误,或快照里随数据带回的 ErrorInfo。 */
export type Reason = ApiError | ErrorInfo

function sharedSource<T>(factory: () => T): () => T {
  let current: { scope: EffectScope; value: T } | undefined
  let users = 0
  let closeTimer: ReturnType<typeof setTimeout> | undefined
  const stop = () => {
    if (closeTimer !== undefined) clearTimeout(closeTimer)
    closeTimer = undefined
    current?.scope.stop()
    current = undefined
  }
  return () => {
    const { expired } = useSession()
    users++
    if (closeTimer) {
      clearTimeout(closeTimer)
      closeTimer = undefined
    }
    if (!current) {
      const scope = effectScope(true)
      const value = scope.run(() => {
        // 离开页面后、两秒宽限期内收到失效通知，也不能复用上一会话的缓存。
        watch(expired, (ended) => {
          if (ended && users === 0) stop()
        })
        return factory()
      }) as T
      current = { scope, value }
    }
    onScopeDispose(() => {
      if (--users > 0) return
      // 页面切换可复用两秒，登录失效时立即丢弃快照和已断开的订阅。
      if (expired.value) stop()
      else closeTimer = setTimeout(stop, CLOSE_DELAY_MS)
    })
    return current.value
  }
}

export interface OverviewSource {
  resource: Resource<OverviewSnapshot>
  /** 最近一次读到快照的本地时刻(毫秒);两次读取之间据此推算运行时长。 */
  receivedAt: Readonly<Ref<number | undefined>>
}

export const useOverviewSource = sharedSource<OverviewSource>(() => {
  const resource = useResource((signal) => api.overview(signal), {
    pollMs: OVERVIEW_POLL_MS,
    pauseWhenHidden: true,
  })
  const receivedAt = ref<number>()
  watch(resource.data, () => {
    receivedAt.value = Date.now()
  })
  return { resource, receivedAt }
})

export interface TrafficSource {
  stream: Stream<TrafficSample>
  /** 最近 CHART_WINDOW_SEC 秒的上传 / 下载速率,按收到的时刻记录。 */
  trend: Readonly<ShallowRef<TrendData>>
}

export const useTrafficSource = sharedSource<TrafficSource>(() => {
  const recorder = createRecorder(2, CHART_WINDOW_SEC)
  const stream = useStream<TrafficSample>(
    (h) => api.trafficStream(h),
    (s) => recorder.record([s.upBps, s.downBps], Date.parse(s.at) / 1000),
    { holdWhenHidden: true },
  )
  watch(stream.error, (e) => {
    if (e) recorder.markBreak()
  })
  return { stream, trend: recorder.trend }
})

/** 最近一次读取成功的快照;刷新失败(只剩上次的数据)时为空。 */
export function freshSnapshot(o: OverviewSource): OverviewSnapshot | undefined {
  return o.resource.stale.value ? undefined : o.resource.data.value
}

/** 一项实时数据此刻能显示什么。sample 与 reason 都为空表示还在读取。 */
export interface Reading<T> {
  sample?: T
  /** sample 来自正常的实时流;否则是快照里的值或断线前的最后一条,要标出读到的时刻。 */
  live: boolean
  /** 实时流的断线或数据源错误(有 sample 时也可能有)。 */
  streamError?: ApiError
  /** 读不到任何数值的原因。 */
  reason?: Reason
}

export interface ReadingSources<T> {
  /** 快照或单次读取得到的值。 */
  fallbacks?: readonly (T | undefined)[]
  /** 快照说明这一项读不到的原因;有它时不退回任何数值。 */
  itemError?: Reason
  /** 其他读取的错误,前面都没有原因时用它。 */
  otherError?: Reason
  /** 实时流出错后,断线前的最后一条也可以作为备选(页面会标出读到的时刻;侧栏不用)。 */
  keepLast?: boolean
}

const timeOf = (v: { at: string }) => Date.parse(v.at) || 0

/**
 * 实时流正常时用实时流;否则退回 fallbacks(及 keepLast 时断线前的最后一条)里读到时刻最新的一份;
 * 都没有时给出原因:该项的错误 > 实时流的错误 > 其他读取错误。
 */
export function pickReading<T extends { at: string }>(stream: Stream<T>, src: ReadingSources<T> = {}): Reading<T> {
  const latest = stream.latest.value
  const streamError = stream.error.value
  if (latest !== undefined && !streamError) return { sample: latest, live: true }
  const pool = src.itemError ? [] : [...(src.fallbacks ?? []), src.keepLast ? latest : undefined]
  let newest: T | undefined
  for (const v of pool) if (v !== undefined && (newest === undefined || timeOf(v) > timeOf(newest))) newest = v
  if (newest !== undefined) return { sample: newest, live: false, streamError }
  return { live: false, streamError, reason: src.itemError ?? streamError ?? src.otherError }
}

/** 流量读数:实时流,退回最新快照里的流量。 */
export function trafficReading(o: OverviewSource, t: TrafficSource, keepLast = false): Reading<TrafficSample> {
  const snap = freshSnapshot(o)
  return pickReading(t.stream, { fallbacks: [snap?.traffic], itemError: snap?.errors?.traffic, keepLast })
}

/** 两个原因说的是同一件事(错误码与原因都相同)。 */
export function sameReason(a?: Reason, b?: Reason): boolean {
  return !!a && !!b && a.code === b.code && a.message === b.message
}

/** 推算运行时长用的时刻:快照正常时是当前时刻;刷新失败时停在最近一次读到快照的时刻,不往后推算。 */
export function snapshotClock(o: OverviewSource, now: number): number {
  return o.resource.stale.value ? (o.receivedAt.value ?? now) : now
}

/** 快照里的秒数加上快照读到之后、到 asOf 为止过去的时间;receivedAt 为空时不推算。 */
export function sinceSnapshot(sec: number, receivedAt: number | undefined, asOf: number): number {
  return receivedAt === undefined ? sec : sec + Math.max(0, (asOf - receivedAt) / 1000)
}

/** 内核运行时长(秒),算到 asOf 时刻;内核不在运行或读不到时为空。 */
export function kernelUptimeSec(k: KernelStatus, receivedAt: number | undefined, asOf: number): number | undefined {
  if (k.state !== 'running') return undefined
  if (k.uptimeSec !== undefined) return sinceSnapshot(k.uptimeSec, receivedAt, asOf)
  const started = k.startedAt ? Date.parse(k.startedAt) : Number.NaN
  return Number.isNaN(started) ? undefined : Math.max(0, (asOf - started) / 1000)
}
