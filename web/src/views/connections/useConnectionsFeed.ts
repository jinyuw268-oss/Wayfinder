// 连接数据:首屏先读一次连接表快照,随后以实时流(约每秒一帧)为主;可暂停 / 继续刷新,并用相邻两帧算出速率。
import {
  computed,
  effectScope,
  onScopeDispose,
  ref,
  shallowRef,
  watch,
  type ComputedRef,
  type EffectScope,
  type Ref,
  type ShallowRef,
} from 'vue'
import { api, type ApiError, type ConnectionsSnapshot } from '@/api'
import { pageVisible } from '@/composables/pageVisible'
import { useResource, type Resource } from '@/composables/useResource'
import { useStream, type Stream } from '@/composables/useStream'
import { frameRates, noRates, type FrameRates } from './model'

/** 实时流的快照间隔。 */
export const INTERVAL_MS = 1000
/** 相邻两帧相隔超过它(暂停或断线之后)就不算速率。 */
const MAX_GAP_MS = INTERVAL_MS * 3

export interface ConnectionsFeed {
  /** 当前显示的快照。 */
  snapshot: Readonly<ShallowRef<ConnectionsSnapshot | undefined>>
  /** 这次连上实时流(打开、继续刷新或断线重连)之后已收到新帧;收到之前显示的是首屏读取或更早的数据。 */
  live: Readonly<Ref<boolean>>
  rates: Readonly<ShallowRef<FrameRates>>
  /** 首屏读取(实时流送来第一帧后停止)。 */
  first: Resource<ConnectionsSnapshot>
  /** 实时流的断线(code 为 network,正在重连)或数据源错误(连接还在,等数据源恢复);重连成功或收到新数据后清空。 */
  streamError: ComputedRef<ApiError | undefined>
  paused: Readonly<Ref<boolean>>
  pause: () => void
  resume: () => void
  /** 从当前快照里去掉已关闭的连接;不传 ids 表示全部。 */
  drop: (ids?: readonly string[]) => void
}

export function useConnectionsFeed(): ConnectionsFeed {
  const snapshot = shallowRef<ConnectionsSnapshot>()
  const live = ref(false)
  const rates = shallowRef<FrameRates>(noRates)
  const paused = ref(false)
  let prev: { frame: ConnectionsSnapshot; stamp: number } | undefined

  let firstScope: EffectScope | undefined = effectScope()
  const first = firstScope.run(() =>
    useResource((signal) => api.connectionsList(signal)),
  ) as Resource<ConnectionsSnapshot>
  watch(first.data, (d) => {
    if (d && !live.value) snapshot.value = d
  })

  let streamScope: EffectScope | undefined
  const stream = shallowRef<Stream<ConnectionsSnapshot>>()

  function onFrame(frame: ConnectionsSnapshot) {
    const parsed = Date.parse(frame.at)
    const stamp = Number.isFinite(parsed) ? parsed : Date.now()
    const gap = prev ? stamp - prev.stamp : 0
    rates.value = prev && gap > 0 && gap <= MAX_GAP_MS ? frameRates(prev.frame, frame, gap / 1000) : noRates
    prev = { frame, stamp }
    snapshot.value = frame
    live.value = true
    if (firstScope) {
      firstScope.stop()
      firstScope = undefined
    }
  }

  function open() {
    if (streamScope) return
    live.value = false
    const scope = effectScope(true)
    streamScope = scope
    stream.value = scope.run(() =>
      useStream<ConnectionsSnapshot>(
        // 每次连上(含断线重连)都从「还没收到新帧」算起。
        (h) =>
          api.connectionsStream(
            {
              ...h,
              onOpen: () => {
                live.value = false
                h.onOpen?.()
              },
            },
            { intervalMs: INTERVAL_MS },
          ),
        onFrame,
      ),
    )
  }

  function close() {
    streamScope?.stop()
    streamScope = undefined
    stream.value = undefined
    prev = undefined
  }

  if (pageVisible.value) open()
  watch(pageVisible, (v) => {
    if (!v) close()
    else if (!paused.value) open()
  })
  onScopeDispose(() => {
    close()
    firstScope?.stop()
  })

  return {
    snapshot,
    live,
    rates,
    first,
    streamError: computed(() => stream.value?.error.value),
    paused,
    pause() {
      if (paused.value) return
      paused.value = true
      close()
    },
    resume() {
      if (!paused.value) return
      paused.value = false
      if (pageVisible.value) open()
    },
    drop(ids) {
      const s = snapshot.value
      if (!s) return
      const gone = ids ? new Set(ids) : undefined
      snapshot.value = { ...s, connections: gone ? s.connections.filter((c) => !gone.has(c.id)) : [] }
    },
  }
}
