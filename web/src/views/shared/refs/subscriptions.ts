// 订阅名目录:读 subscriptionsList,把按 id 引用的订阅(节点所属订阅、分享里选的订阅等)换算成订阅名。
// 同时在用的组件共用一份数据(不重复请求),订阅刷新、设置变更或事件流重连后自动重新读取。
// 用法(在 setup 里):const subs = useSubscriptionCatalog();subs.nameOf(node.subscriptionId)
import { computed, effectScope, onScopeDispose, type ComputedRef, type EffectScope } from 'vue'
import { api, type ApiError, type SubscriptionView } from '@/api'
import { useResource, type Resource } from '@/composables/useResource'
import { useEvents } from '../events'

export interface ResolvedSubscription {
  /** 显示的名字;读取中、读取失败或找不到时是说明文字,不编造名字。 */
  name: string
  /** ok 找到;empty 没有 id;loading 订阅列表还在读取;error 列表读取失败;missing 列表里没有这个订阅。 */
  state: 'ok' | 'empty' | 'loading' | 'error' | 'missing'
  /** 不是 ok 时的补充说明(适合放 title)。 */
  note?: string
}

export interface SubscriptionCatalog {
  subscriptions: Resource<SubscriptionView[]>
  /** 订阅列表还没读到过数据。 */
  loading: ComputedRef<boolean>
  /** 最近一次读取失败的原因(有旧数据时也给出)。 */
  error: ComputedRef<ApiError | undefined>
  resolve: (id: string | undefined) => ResolvedSubscription
  nameOf: (id: string | undefined) => string
  /** 重新读取订阅列表(新增、改名、删除订阅后调用)。 */
  reload: () => Promise<void>
}

function createCatalog(): SubscriptionCatalog {
  const subscriptions = useResource((s) => api.subscriptionsList(s))
  const reload = () => subscriptions.reload()
  useEvents(['subscription.refreshed', 'settings.changed'], () => void reload(), { onReconnect: () => void reload() })

  const byId = computed(() => new Map((subscriptions.data.value ?? []).map((s) => [s.id, s])))
  const loading = computed(() => subscriptions.data.value === undefined && !subscriptions.error.value)
  const error = computed(() => subscriptions.error.value)

  function resolve(id: string | undefined): ResolvedSubscription {
    if (!id) return { name: '未指定订阅', state: 'empty' }
    const found = byId.value.get(id)
    if (found) return { name: found.name, state: 'ok' }
    const err = subscriptions.error.value
    if (subscriptions.data.value === undefined) {
      return err
        ? { name: '订阅名读取失败', state: 'error', note: `订阅列表读取失败：${err.message}` }
        : { name: '正在读取…', state: 'loading' }
    }
    // 列表有旧数据但最近一次刷新失败时,找不到的也可能是刚新建、还没读到的订阅。
    return {
      name: '已删除的订阅',
      state: 'missing',
      note: err
        ? `找不到 id 为 ${id} 的订阅；订阅列表刷新失败，无法确认是否已删除`
        : `找不到 id 为 ${id} 的订阅，可能已被删除`,
    }
  }

  return { subscriptions, loading, error, resolve, nameOf: (id) => resolve(id).name, reload }
}

/** 没有组件使用后再保留这么久,切换页面时直接复用。 */
const KEEP_MS = 5000

let shared:
  { scope: EffectScope; catalog: SubscriptionCatalog; users: number; timer?: ReturnType<typeof setTimeout> } | undefined

/** 取共用的订阅名目录;在组件 setup 里调用,卸载时自动退订。 */
export function useSubscriptionCatalog(): SubscriptionCatalog {
  if (!shared) {
    const scope = effectScope(true)
    const catalog = scope.run(createCatalog) as SubscriptionCatalog
    shared = { scope, catalog, users: 0 }
  } else if (shared.timer) {
    clearTimeout(shared.timer)
    shared.timer = undefined
    if (shared.users === 0) void shared.catalog.reload()
  }
  const entry = shared
  entry.users++
  onScopeDispose(() => {
    entry.users--
    if (entry.users > 0) return
    entry.timer = setTimeout(() => {
      if (shared === entry && entry.users === 0) {
        entry.scope.stop()
        shared = undefined
      }
    }, KEEP_MS)
  })
  return entry.catalog
}
