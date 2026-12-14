// 实时流的统一用法(契约文件:改动需同步 contracts.lock):组件卸载时自动断开;断线自动重连,错误原因保留在 error 里。
// error 只说明当前这条连接:重连成功时清掉上一条连接留下的错误(断线原因或数据源的错误),
// 数据源仍有问题时后端会在新连接上立即再发一次错误帧;收到数据帧时也清空。
import { onScopeDispose, ref, shallowRef, watch, type Ref, type ShallowRef } from 'vue'
import type { ApiError, StreamHandle, StreamHandlers } from '@/api/http'
import { pageVisible } from './pageVisible'

export interface Stream<T> {
  /** 最近一条数据(断线期间保留断线前的最后一条)。 */
  latest: ShallowRef<T | undefined>
  /** 当前连接上最近一次错误(断线原因或数据源的错误帧);重连成功或收到新数据后清空。 */
  error: ShallowRef<ApiError | undefined>
  /** 连接已建立(含重连成功);断线后为 false,直到重连成功。 */
  connected: Ref<boolean>
  close: () => void
}

export interface StreamOptions {
  /** 页面不可见时关掉；回到前台重新接上。 */
  holdWhenHidden?: boolean
}

/**
 * @param open 生成的流函数,如 (h) => api.trafficStream(h)
 * @param onData 每条数据的回调(如追加到图表),可省略
 */
export function useStream<T>(
  open: (h: StreamHandlers<T>) => StreamHandle,
  onData?: (v: T) => void,
  opts?: StreamOptions,
): Stream<T> {
  const latest = shallowRef<T>()
  const error = shallowRef<ApiError>()
  const connected = ref(false)
  let handle: StreamHandle | undefined
  let stopped = false

  function start() {
    if (handle || stopped) return
    if (opts?.holdWhenHidden && !pageVisible.value) return
    handle = open({
      onOpen: () => {
        connected.value = true
        error.value = undefined
      },
      onData: (v) => {
        latest.value = v
        error.value = undefined
        onData?.(v)
      },
      onError: (e) => {
        error.value = e
        if (e.code === 'network') connected.value = false
      },
    })
  }

  function stop() {
    handle?.close()
    handle = undefined
    connected.value = false
  }

  if (opts?.holdWhenHidden) {
    watch(pageVisible, (v) => {
      if (stopped) return
      if (v) start()
      else stop()
    })
  }
  start()
  const close = () => {
    stopped = true
    stop()
  }
  onScopeDispose(close)
  return { latest, error, connected, close }
}
