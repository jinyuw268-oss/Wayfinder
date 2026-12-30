// 读取数据的统一方式(契约文件:改动需同步 contracts.lock)。
// 失败时保留错误原因并自动重试(1 秒起指数退避,封顶 30 秒);已有的真实数据保留并标记 stale,
// 绝不填充演示或占位数据。401 交给会话处理(跳登录),不重试。
import { onScopeDispose, ref, shallowRef, watch, type Ref, type ShallowRef } from 'vue'
import { ApiError } from '@/api/http'
import { pageVisible } from './pageVisible'

/** 读取失败后的等待时间，首次失败传 0。 */
export function retryDelayMs(attempt: number) {
  return Math.min(30_000, 1000 * 2 ** Math.min(attempt, 5))
}

export interface ResourceOptions {
  /** 立即加载,缺省 true。 */
  immediate?: boolean
  /** 成功后每隔多少毫秒刷新一次;缺省不轮询。 */
  pollMs?: number
  /** 失败后是否自动重试,缺省 true。 */
  retry?: boolean
  /** 页面不可见时停掉定时读取；回到前台立刻再读一次。 */
  pauseWhenHidden?: boolean
}

export interface Resource<T> {
  data: ShallowRef<T | undefined>
  error: ShallowRef<ApiError | undefined>
  loading: Ref<boolean>
  /** 当前显示的是上一次成功的数据,最近一次刷新失败。 */
  stale: Ref<boolean>
  /** 距下一次自动重试的毫秒数(仅在失败等待重试时有值)。 */
  retryInMs: Ref<number | undefined>
  reload: () => Promise<void>
}

export function toApiError(err: unknown): ApiError {
  if (err instanceof ApiError) return err
  return new ApiError(0, 'invalid_response', err instanceof Error ? err.message : String(err))
}

export function useResource<T>(fetcher: (signal: AbortSignal) => Promise<T>, opts: ResourceOptions = {}): Resource<T> {
  const data = shallowRef<T>()
  const error = shallowRef<ApiError>()
  const loading = ref(false)
  const stale = ref(false)
  const retryInMs = ref<number>()
  let attempt = 0
  let timer: ReturnType<typeof setTimeout> | undefined
  let countdown: ReturnType<typeof setInterval> | undefined
  let controller: AbortController | undefined
  let disposed = false

  const clearTimers = () => {
    if (timer) clearTimeout(timer)
    if (countdown) clearInterval(countdown)
    timer = undefined
    countdown = undefined
    retryInMs.value = undefined
  }

  const schedule = (ms: number) => {
    clearTimers()
    if (disposed) return
    const due = Date.now() + ms
    timer = setTimeout(() => void reload(), ms)
    countdown = setInterval(() => {
      retryInMs.value = Math.max(0, due - Date.now())
    }, 250)
  }

  async function reload(): Promise<void> {
    clearTimers()
    controller?.abort()
    const ctl = new AbortController()
    controller = ctl
    loading.value = true
    try {
      const v = await fetcher(ctl.signal)
      if (ctl !== controller) return
      data.value = v
      error.value = undefined
      stale.value = false
      attempt = 0
      if (opts.pollMs && (!opts.pauseWhenHidden || pageVisible.value)) {
        timer = setTimeout(() => void reload(), opts.pollMs)
      }
    } catch (err) {
      if (ctl !== controller) return
      const e = toApiError(err)
      if (e.code === 'aborted') return
      error.value = e
      stale.value = data.value !== undefined
      if (opts.retry !== false && e.status !== 401) {
        const ms = retryDelayMs(attempt)
        attempt++
        schedule(ms)
        retryInMs.value = ms
      }
    } finally {
      if (ctl === controller) loading.value = false
    }
  }

  onScopeDispose(() => {
    disposed = true
    clearTimers()
    controller?.abort()
  })

  if (opts.pauseWhenHidden) {
    watch(pageVisible, (v) => {
      if (disposed) return
      if (!v) {
        clearTimers()
        controller?.abort()
        return
      }
      void reload()
    })
  }

  if (opts.immediate !== false && (!opts.pauseWhenHidden || pageVisible.value)) void reload()
  return { data, error, loading, stale, retryInMs, reload }
}
