import { onBeforeUnmount, ref, watch, type Ref } from 'vue'
import { strictCheckScope } from '@/api/generated/endpoints'
import { validStrictReview } from '@/api/http'
import type { StrictCheckScope } from '@/api/generated/types'
import { leaseReason, type useProtectedChecks } from './useProtectedChecks'

/** 复核只对当前设备和配置生效。设备、节点、授权或界面状态变化后立即作废。 */
export function useStrictReview(
  props: Readonly<{ deviceId: string; expectedNode?: string; context?: string }>,
  eligible: Readonly<Ref<boolean>>,
  checks: ReturnType<typeof useProtectedChecks>,
) {
  const { phase, canReviewAgain, start, reset, dismiss } = checks
  const scope = ref<StrictCheckScope>()
  const readingScope = ref(false)
  const scopeError = ref('')
  let inquiry: AbortController | undefined
  let reviewStarted = 0
  let reviewTimer: ReturnType<typeof setTimeout> | undefined
  // A lease reason or a dropped reviewed scope stays shown until the next action.
  let keepScopeNote = false
  function forgetScope() {
    clearTimeout(reviewTimer)
    reviewStarted = 0
    inquiry?.abort()
    inquiry = undefined
    readingScope.value = false
    keepScopeNote = false
    scopeError.value = ''
    scope.value = undefined
  }
  function expireReview() {
    forgetScope()
    scopeError.value = '检测范围已过期，请重新核对。'
  }
  function beginCheck() {
    const checked = scope.value
    if (!checked || phase.value !== 'idle' || !eligible.value) return
    const elapsed = Date.now() - reviewStarted
    if (elapsed < 0 || elapsed >= checked.windowSeconds * 1000) return expireReview()
    // Consume the review on the first attempt, including an aborted or timed-out POST.
    forgetScope()
    void start(checked.review, checked.compareOnly)
  }
  watch(
    [() => props.deviceId, () => props.expectedNode, () => props.context, eligible, phase],
    ([id], [previousID]) => {
      if (id === previousID && keepScopeNote && !scope.value) return
      const dropped = id === previousID && scope.value !== undefined && phase.value === 'idle'
      forgetScope()
      if (dropped) {
        scopeError.value = '设备状态已变化，已核对的检测范围已作废。'
        keepScopeNote = true
      }
    },
    { flush: 'sync' },
  )
  onBeforeUnmount(forgetScope)
  async function reviewScope() {
    if (eligible.value && canReviewAgain.value) reset()
    if (!eligible.value || phase.value !== 'idle' || readingScope.value) return
    forgetScope()
    dismiss()
    const controller = new AbortController()
    inquiry = controller
    readingScope.value = true
    reviewStarted = Date.now()
    try {
      const data = await strictCheckScope(props.deviceId, controller.signal)
      if (controller.signal.aborted) return
      if (
        data.device !== props.deviceId ||
        (props.expectedNode !== undefined && data.node !== props.expectedNode) ||
        typeof data.node !== 'string' ||
        !/^[A-Za-z0-9._:-]{1,200}$/.test(data.node) ||
        typeof data.service !== 'string' ||
        !/^[A-Za-z0-9_-]{1,96}$/.test(data.service) ||
        typeof data.compareOnly !== 'boolean' ||
        data.windowSeconds !== 120 ||
        !validStrictReview(data.review)
      )
        throw new Error()
      const elapsed = Date.now() - reviewStarted
      if (elapsed < 0 || elapsed >= data.windowSeconds * 1000) return expireReview()
      reviewTimer = setTimeout(expireReview, data.windowSeconds * 1000 - elapsed)
      scope.value = data
    } catch (err) {
      if (controller.signal.aborted) return
      const reason = leaseReason(err)
      scopeError.value = reason ?? '无法核对设备、节点与获准服务。未发起检测。'
      keepScopeNote = reason !== undefined
    } finally {
      if (controller === inquiry) readingScope.value = false
    }
  }

  return { scope, readingScope, scopeError, reviewScope, beginCheck }
}
