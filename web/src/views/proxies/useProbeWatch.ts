// 测速受理后的跟进:每 2 秒重新读取代理页数据与测速排队,直到手动发起的队列清空、超过 2 分钟,或本次测速的对象都收到 probe.done。
import { onScopeDispose, reactive, ref, type Ref } from 'vue'
import type { ProbeQueueStatus } from '@/api'
import type { Resource } from '@/composables/useResource'

/** 轮询间隔。 */
export const POLL_MS = 2000
/** 最长跟进时间。 */
export const LIMIT_MS = 120_000

/** 跟进结束的原因:done 队列清空或对象都已完成;timeout 超过最长时间。 */
export type WatchEnd = 'done' | 'timeout'

export interface ProbeWatch {
  /** 正在跟进(定时刷新中)。 */
  active: Readonly<Ref<boolean>>
  /** 本轮跟进包含「全部测速」。 */
  all: Readonly<Ref<boolean>>
  /** 某个对象(组或节点 id)的测速是否还在等结果。 */
  isPending: (id: string) => boolean
  /** 测速已受理:记下受理的对象并开始(或延长)跟进。 */
  start: (ids: readonly string[], all?: boolean) => void
  /** 收到 probe.done:划掉完成的对象,全部完成时结束跟进。 */
  done: (ids: readonly string[]) => void
}

export interface ProbeWatchOptions {
  /** 重新读取代理页数据。 */
  reload: () => Promise<unknown>
  /** 测速排队(不自动读取,由这里驱动)。 */
  queue: Resource<ProbeQueueStatus>
  onEnd?: (why: WatchEnd) => void
}

export function useProbeWatch(opts: ProbeWatchOptions): ProbeWatch {
  const pending = reactive(new Set<string>())
  const active = ref(false)
  const all = ref(false)
  let timer: ReturnType<typeof setInterval> | undefined
  let deadline = 0
  let ticking = false

  function stop(why?: WatchEnd) {
    if (timer) clearInterval(timer)
    timer = undefined
    const wasActive = active.value
    active.value = false
    all.value = false
    pending.clear()
    if (wasActive && why) opts.onEnd?.(why)
  }

  async function tick() {
    if (ticking) return
    if (Date.now() >= deadline) {
      stop('timeout')
      return
    }
    ticking = true
    try {
      await Promise.all([opts.reload(), opts.queue.reload()])
    } finally {
      ticking = false
    }
    if (!active.value) return
    // 界面发起的测速一律按 interactive 排队;后台定时测速与复查不影响本页的跟进。
    const q = opts.queue.data.value
    if (q && !opts.queue.error.value && q.interactive.running + q.interactive.queued === 0) stop('done')
  }

  function start(ids: readonly string[], isAll = false) {
    for (const id of ids) pending.add(id)
    if (isAll) all.value = true
    deadline = Date.now() + LIMIT_MS
    active.value = true
    // 受理后立即读一次,显示排队情况与「测速中」状态;是否结束只在之后的定时读取里判断。
    void opts.queue.reload()
    void opts.reload()
    timer ??= setInterval(() => void tick(), POLL_MS)
  }

  function done(ids: readonly string[]) {
    if (!active.value) return
    for (const id of ids) pending.delete(id)
    if (pending.size === 0) stop('done')
  }

  onScopeDispose(() => stop())

  return { active, all, isPending: (id) => pending.has(id), start, done }
}
