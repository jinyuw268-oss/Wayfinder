// 登录 / 设密页专用:首次读取鉴权状态,读不到时给出原因并定时自动重试(这两页没有外壳的错误横幅,自己处理)。
import { onMounted, onScopeDispose, ref, watch } from 'vue'
import { ensureSession, refreshSession, useSession } from '@/composables/useSession'

const RETRY_MS = 10_000

export function useSessionGate() {
  const { state, error } = useSession()
  const retryInMs = ref<number>()
  let timer: ReturnType<typeof setInterval> | undefined

  const stop = () => {
    if (timer) clearInterval(timer)
    timer = undefined
    retryInMs.value = undefined
  }

  const retryNow = () => {
    stop()
    void refreshSession()
  }

  // 每当读取失败(含重试又失败)就重新开始倒计时;读到后停表。
  watch(
    error,
    (e) => {
      stop()
      if (!e) return
      const due = Date.now() + RETRY_MS
      retryInMs.value = RETRY_MS
      timer = setInterval(() => {
        const left = Math.max(0, due - Date.now())
        retryInMs.value = left
        if (left <= 0) retryNow()
      }, 250)
    },
    { immediate: true },
  )

  onMounted(() => void ensureSession())
  onScopeDispose(stop)

  return { state, error, retryInMs, retryNow }
}
