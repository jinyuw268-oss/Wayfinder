import { computed, onScopeDispose, ref, watch, type Ref } from 'vue'
import { endpoints, strictCheckStart, strictCheckRead, strictCheckCancel } from '@/api/generated/endpoints'
import { ApiError, onSessionExpired, validStrictReview } from '@/api/http'
import { roundWindowActive } from './roundHandoff'
import { devicePattern, exactUtc, parseProtectedView, type ProtectedRun, type ProtectedView } from './protectedView'

type Phase = 'idle' | 'starting' | 'pending' | 'reading' | 'completed' | 'cancelling' | 'stopped' | 'error'
type ProtectedOptions = { signal: AbortSignal; redirect: 'error'; expectedStatuses: readonly number[]; review?: string }
type Transport = (method: string, path: string, options: ProtectedOptions) => Promise<unknown>
const successStatuses = { POST: [200, 202], GET: [200], DELETE: [204] } as const

export function isProtectedLocalPage(page: Window): boolean {
  const { protocol, hostname, port } = page.location
  return (
    page.top === page.self &&
    (protocol === 'http:' || protocol === 'https:') &&
    /^(?:127\.(?:[0-9]{1,3}\.){2}[0-9]{1,3}|\[::1\])$/.test(hostname) &&
    port !== '' &&
    Number(port) > 0 &&
    Number(port) <= 65_535
  )
}

// The server names why a lease ended behind this session's review or round.
export function leaseReason(err: unknown): string | undefined {
  return err instanceof ApiError && err.status === 409 && err.code === 'conflict' ? err.message : undefined
}

function explain(err: unknown, method: string): string {
  if (!(err instanceof ApiError)) return '检测响应无法核实，未采用任何证据。'
  const reason = leaseReason(err)
  if (reason !== undefined) return reason
  const uncertain = method === 'GET' ? '' : ' 服务端状态未知。'
  switch (err.status) {
    case 401:
      return '会话已失效，请重新登录。'
    case 403:
      return '当前页面没有受保护本地检测权限。'
    case 404:
      return method === 'POST'
        ? '检测范围已失效或不可用，未发起检测。请重新核对范围。'
        : '本轮已失效或不可用，结果已清除。请重新核对范围。'
    case 429:
      return '检测请求过多，未自动重试。'
  }
  switch (err.code) {
    case 'timeout':
      return '请求超时，未自动重试。' + uncertain
    case 'network':
      return '无法连接本地面板，未自动重试。' + uncertain
    case 'aborted':
      return '已在本地停止请求。' + uncertain
    default:
      return '检测响应无法核实，未采用任何证据。' + uncertain
  }
}

export function useProtectedChecks(
  device: Readonly<Ref<string>>,
  eligible: Readonly<Ref<boolean>>,
  transport?: Transport,
  // The configuration and active line behind the panel; a change retires it.
  context?: Readonly<Ref<string | undefined>>,
) {
  const phase = ref<Phase>('idle')
  const message = ref('')
  const canReviewAgain = ref(false)
  const view = ref<ProtectedView>()
  let attempt = 0
  let boundRun: ProtectedRun | undefined
  let boundDevice: string | undefined
  let boundState: 'pending' | 'completed' | undefined
  let comparisonOnly = false
  const canCancel = computed(
    () =>
      phase.value === 'starting' ||
      phase.value === 'pending' ||
      (phase.value === 'reading' && boundState === 'pending'),
  )
  let pending: AbortController | undefined
  let timer: ReturnType<typeof setTimeout> | undefined
  let sessionExpired = false
  // A note about an ended round stays until the next action on this device, so
  // a device that turns blocked right afterwards does not erase it.
  let keepNote = false
  let reasonRequest: AbortController | undefined
  const eligibleNow = () => !sessionExpired && eligible.value && devicePattern.test(device.value)

  function dismiss() {
    reasonRequest?.abort()
    reasonRequest = undefined
    if (keepNote) message.value = ''
    keepNote = false
  }

  function stop(next: Phase, note = '') {
    ++attempt
    canReviewAgain.value = false
    dismiss()
    pending?.abort()
    pending = undefined
    clearTimeout(timer)
    timer = undefined
    boundRun = undefined
    boundDevice = undefined
    boundState = undefined
    comparisonOnly = false
    view.value = undefined
    phase.value = next
    message.value = note
  }

  // Only the reason is wanted: a successful read is not shown again.
  async function askReason(selected: string, runId: string) {
    const controller = new AbortController()
    reasonRequest = controller
    try {
      await (transport
        ? transport('GET', endpoints.strictCheckRead.path.replace('{id}', selected).replace('{run}', runId), {
            signal: controller.signal,
            redirect: 'error',
            expectedStatuses: successStatuses.GET,
          })
        : strictCheckRead(selected, runId, controller.signal))
    } catch (err) {
      const reason = leaseReason(err)
      if (!controller.signal.aborted && reason !== undefined) message.value = reason
    }
  }

  // Selection, authorization changes and close/unmount never start or cancel a
  // check. Losing a held round on the same device leaves a note.
  watch(
    [device, eligible, () => context?.value],
    ([id, allowed, shown], [previousID, wasAllowed, previousShown]) => {
      if (allowed && !wasAllowed) sessionExpired = false
      if (keepNote && id === previousID) return
      const held = id === previousID && boundDevice === id ? boundRun?.runId : undefined
      const lost = held !== undefined && (!allowed || shown !== previousShown)
      const inProgress =
        phase.value === 'starting' ||
        phase.value === 'pending' ||
        phase.value === 'reading' ||
        phase.value === 'cancelling'
      stop(
        'idle',
        inProgress ? '当前结果已清除；未自动发起或取消其他轮次。' : lost ? '设备状态已变化，本轮结果已清除。' : '',
      )
      if (lost) {
        keepNote = true
        void askReason(id, held)
      }
    },
    { flush: 'sync' },
  )
  const offExpire = onSessionExpired(() => {
    sessionExpired = true
    const cancelling = phase.value === 'cancelling'
    stop('error', cancelling ? '取消未确认。会话已失效，请重新登录。' : '会话已失效，请重新登录。')
  })
  onScopeDispose(() => {
    offExpire()
    stop('idle')
  })

  function armDeadline(run: ProtectedRun) {
    clearTimeout(timer)
    const deadline = exactUtc(run.deadline)
    if (deadline === undefined) return
    const remaining = Number((deadline - BigInt(Date.now()) * 1_000_000n + 999_999n) / 1_000_000n)
    const instance = attempt
    timer = setTimeout(
      () => {
        if (instance === attempt)
          stop(
            'stopped',
            phase.value === 'cancelling' ? '本轮已到期。取消未确认，服务端状态未知。' : '本轮证据已过期，已清除。',
          )
      },
      Math.max(0, remaining),
    )
  }

  function accept(result: ProtectedView, id: string) {
    if (result.state === 'cancelled') {
      stop('stopped', '服务端返回已取消；未保留旧结果。')
      return
    }
    if (!roundWindowActive(result.run)) {
      stop('stopped', '本轮证据已过期，已清除。')
      return
    }
    if (comparisonOnly && result.networkVerdict === 'passed') {
      stop('error', '本轮仅比对。服务端结论与检测范围冲突。未采用本轮证据。')
      return
    }
    boundDevice = id
    boundRun = result.run
    boundState = result.state
    view.value = result
    phase.value = result.state
    message.value = result.state === 'pending' ? '尚无完整结果。读取进度不会重新测量。' : ''
    armDeadline(result.run)
  }

  async function perform(method: 'POST' | 'GET' | 'DELETE', allowCompleted = false, review = '', compareOnly = false) {
    if (!eligibleNow()) return
    const selected = device.value
    const known = boundRun
    if (method === 'POST') {
      if (phase.value !== 'idle' || boundRun || !validStrictReview(review)) return
      comparisonOnly = compareOnly
    } else {
      if (!known || boundDevice !== selected) return
      if (method === 'GET') {
        if (phase.value !== 'pending' && !(allowCompleted && phase.value === 'completed')) return
      } else if (!canCancel.value) return
      if (!roundWindowActive(known)) {
        stop('stopped', '本轮已到期，未发送请求。')
        return
      }
    }
    const epoch = ++attempt
    dismiss()
    pending?.abort()
    const controller = new AbortController()
    pending = controller
    if (known) armDeadline(known)
    phase.value = method === 'POST' ? 'starting' : method === 'GET' ? 'reading' : 'cancelling'
    // Pending progress stays visible during a read. Never present a previous
    // completed verdict while its replacement is still in flight.
    if (method !== 'GET' || boundState === 'completed') view.value = undefined
    message.value = ''
    const sentAt = Date.now()
    try {
      const route =
        method === 'POST'
          ? endpoints.strictCheckStart
          : method === 'GET'
            ? endpoints.strictCheckRead
            : endpoints.strictCheckCancel
      const runId = known?.runId ?? ''
      const response = await (transport
        ? transport(method, route.path.replace('{id}', selected).replace('{run}', runId), {
            signal: controller.signal,
            redirect: 'error',
            expectedStatuses: successStatuses[method],
            ...(method === 'POST' ? { review } : {}),
          })
        : method === 'POST'
          ? strictCheckStart(selected, review, controller.signal)
          : method === 'GET'
            ? strictCheckRead(selected, runId, controller.signal)
            : strictCheckCancel(selected, runId, controller.signal))
      if (epoch !== attempt || controller.signal.aborted || device.value !== selected || !eligibleNow()) return
      if (known && !roundWindowActive(known)) {
        stop(
          'stopped',
          method === 'DELETE' ? '本轮已到期。取消未确认，服务端状态未知。' : '本轮已到期，未采用补读结果。',
        )
        return
      }
      if (method === 'DELETE') {
        if (response !== undefined) throw new Error('missing cancellation acknowledgement')
        stop('stopped', '服务端已取消本轮检测。')
      } else {
        const result = parseProtectedView(
          response,
          Date.now(),
          method === 'POST' ? undefined : known,
          method === 'POST' ? sentAt : undefined,
        )
        accept(result, selected)
      }
    } catch (err) {
      if (epoch === attempt && !controller.signal.aborted && device.value === selected && eligibleNow()) {
        stop('error', (method === 'DELETE' ? '取消未确认。' : '') + explain(err, method))
        keepNote = leaseReason(err) !== undefined
        canReviewAgain.value = keepNote || (err instanceof ApiError && err.status === 404)
      }
    } finally {
      if (pending === controller) pending = undefined
    }
  }

  function cancel() {
    if (phase.value === 'starting') {
      stop('stopped', '已在本地停止；没有轮次编号，服务端状态未知。')
      return
    }
    return perform('DELETE')
  }
  function reset() {
    if (phase.value === 'completed' || phase.value === 'stopped' || phase.value === 'error') stop('idle')
  }
  return {
    phase,
    message,
    view,
    canCancel,
    canReviewAgain,
    start: (review: string, compareOnly = false) => perform('POST', false, review, compareOnly),
    refresh: () => perform('GET'),
    refreshSameRound: () => perform('GET', true),
    cancel,
    reset,
    dismiss,
  }
}
