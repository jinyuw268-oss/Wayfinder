// 事件流:整个应用共用一条 eventsStream 连接(按订阅者计数),按 EventType 把 PanelEvent 分给订阅的页面。
// 用法(在 setup 里):useEvents(['subscription.refreshed', 'settings.changed'], () => void subs.reload(), { onReconnect: () => void subs.reload() })
import { onScopeDispose, ref, shallowRef, watch, type Ref, type ShallowRef } from 'vue'
import {
  api,
  onSessionExpired,
  type ApiError,
  type ApplyResult,
  type EventType,
  type PanelEvent,
  type StreamHandle,
} from '@/api'
import { useSession } from '@/composables/useSession'
import { showToast } from '@/composables/useToast'
import { describeApply } from './action'

export interface EventsStatus {
  /** 事件流已连上。 */
  connected: Readonly<Ref<boolean>>
  /** 最近一次断线或数据源错误;连上或收到事件后清空。 */
  error: Readonly<ShallowRef<ApiError | undefined>>
}

export interface EventsOptions {
  /** 断线重连成功后调用(断线期间可能漏掉事件,通常在这里重新读取一次)。首次连上不调用。 */
  onReconnect?: () => void
}

interface Subscriber {
  types: ReadonlySet<EventType>
  handler: (ev: PanelEvent) => void
  onReconnect?: () => void
}

/** 最后一个订阅者离开后等这么久再断开,切换页面时不反复重连。 */
const CLOSE_DELAY_MS = 2000

const connected = ref(false)
const error = shallowRef<ApiError>()
const subscribers = new Set<Subscriber>()
let handle: StreamHandle | undefined
let closeTimer: ReturnType<typeof setTimeout> | undefined
/** 连接是因会话失效断开的:重新登录后再连上时,按断线重连处理(通知订阅者补读断开期间的变化)。 */
let resumeAfterExpiry = false

function deliver(fn: () => void) {
  try {
    fn()
  } catch (err) {
    reportError(err)
  }
}

function open() {
  if (handle) return
  let opened = resumeAfterExpiry
  resumeAfterExpiry = false
  handle = api.eventsStream({
    onOpen: () => {
      connected.value = true
      error.value = undefined
      if (opened) {
        for (const s of [...subscribers]) if (s.onReconnect) deliver(s.onReconnect)
      }
      opened = true
    },
    onData: (ev) => {
      error.value = undefined
      for (const s of [...subscribers]) if (s.types.has(ev.type)) deliver(() => s.handler(ev))
    },
    onError: (e) => {
      error.value = e
      if (e.code === 'network') connected.value = false
    },
  })
}

function close() {
  if (closeTimer) clearTimeout(closeTimer)
  closeTimer = undefined
  handle?.close()
  handle = undefined
  connected.value = false
  error.value = undefined
  resumeAfterExpiry = false
}

// 会话失效时事件流会停止重连;重新登录(或确认会话仍有效)后,如还有订阅者就重新连上。
onSessionExpired(() => {
  if (!handle) return
  handle.close()
  handle = undefined
  connected.value = false
  resumeAfterExpiry = true
})

const session = useSession()
watch(
  () => session.state.value?.authenticated,
  (authed) => {
    if (authed && subscribers.size > 0) open()
  },
)

/**
 * 订阅事件。types 为一个或多个 EventType;handler 收到的 ev.data 按类型是
 * KernelStatus / ApplyResult / RefreshResult / ProbeAccepted / GroupView / SettingsChange / TransparentProxyStatus。
 * 组件卸载时自动退订;返回事件流的连接状态。
 */
export function useEvents(
  types: EventType | readonly EventType[],
  handler: (ev: PanelEvent) => void,
  opts: EventsOptions = {},
): EventsStatus {
  const list: readonly EventType[] = typeof types === 'string' ? [types] : types
  const sub: Subscriber = { types: new Set(list), handler, onReconnect: opts.onReconnect }
  subscribers.add(sub)
  if (closeTimer) {
    clearTimeout(closeTimer)
    closeTimer = undefined
  }
  open()
  onScopeDispose(() => {
    subscribers.delete(sub)
    if (subscribers.size === 0 && !closeTimer) closeTimer = setTimeout(close, CLOSE_DELAY_MS)
  })
  return { connected, error }
}

function isApplyResult(v: unknown): v is ApplyResult {
  return typeof v === 'object' && v !== null && 'ok' in v && 'mode' in v && typeof v.ok === 'boolean'
}

/** 已经弹过提示的 apply.done 事件(同一事件分给每个订阅者的是同一个对象),多处调用 useApplyToasts 时只提示一次。 */
const toastedApply = new WeakSet<PanelEvent>()

/** 设置子页各调用一次:收到 apply.done 时用 toast 讲清下发方式、成败、耗时与错误(describeApply)。 */
export function useApplyToasts(): EventsStatus {
  return useEvents('apply.done', (ev) => {
    if (!isApplyResult(ev.data) || toastedApply.has(ev)) return
    toastedApply.add(ev)
    const o = describeApply(ev.data)
    showToast(o.text, o.tone, o.tone === 'danger' ? 8000 : 4000)
  })
}
