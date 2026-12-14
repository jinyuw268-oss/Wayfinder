// 引用目录:读 nodesList / groupsList / chainsList,把 MemberRef / ExitRef(按 id 引用)换算成名字与候选项。
// 同时在用的组件共用一份数据(不重复请求),设置变更或订阅刷新后自动重新读取。
// 用法(在 setup 里):const catalog = useRefCatalog();catalog.nameOf(entry.exit);catalog.options({ kinds: ['group', 'node'] })
import { computed, effectScope, onScopeDispose, type ComputedRef, type EffectScope } from 'vue'
import { api, type ApiError, type Chain, type Group, type MemberRef, type ProxyNode, type RefKind } from '@/api'
import { useResource, type Resource } from '@/composables/useResource'
import { groupType, refKind } from '@/styles/semantic'
import { useEvents } from '../events'

/** 按 id 引用的种类。 */
export type ListKind = 'node' | 'group' | 'chain'

export interface ResolvedRef {
  /** 引用的种类;未选择时为空。 */
  kind?: RefKind
  /** 种类名称:节点 / 节点组 / 链式代理 / 直连 / 拒绝。 */
  kindLabel: string
  /** 显示的名字;找不到时是说明文字,不编造名字。 */
  name: string
  /** ok 找到;empty 未选择;loading 列表还在读取;error 列表读取失败;missing 对象已不存在。 */
  state: 'ok' | 'empty' | 'loading' | 'error' | 'missing'
  /** 不是 ok 时的补充说明(适合放 title)。 */
  note?: string
}

export interface RefOption {
  ref: MemberRef
  /** refKey(ref),用作 v-for 的 key。 */
  key: string
  name: string
  /** 补充信息:节点协议、组类型、链的跳数等。 */
  detail?: string
}

export interface RefOptionGroup {
  kind: RefKind
  label: string
  options: RefOption[]
}

export interface RefListError {
  kind: ListKind
  label: string
  error: ApiError
  retryInMs?: number
}

export interface RefOptionsFilter {
  /** 允许的种类,缺省全部;顺序不影响分组顺序(直连、拒绝、节点组、链式代理、节点)。 */
  kinds?: readonly RefKind[]
  /** 不列出的 id(如编辑中的组自己)。 */
  excludeIds?: readonly string[]
}

export interface RefCatalog {
  nodes: Resource<ProxyNode[]>
  groups: Resource<Group[]>
  chains: Resource<Chain[]>
  /** 有列表还没读到过数据。 */
  loading: ComputedRef<boolean>
  /** 读取失败的列表与原因(有旧数据时也列出)。 */
  errors: ComputedRef<RefListError[]>
  resolve: (ref: MemberRef | undefined) => ResolvedRef
  nameOf: (ref: MemberRef | undefined) => string
  options: (filter?: RefOptionsFilter) => RefOptionGroup[]
  /** 重新读取三个列表(新增、改名、删除对象后调用)。 */
  reload: () => Promise<void>
}

/** 引用的唯一键:「种类:id」。 */
export function refKey(ref: MemberRef | undefined): string {
  return ref ? `${ref.kind}:${ref.id ?? ''}` : ''
}

/** 两个引用是否指向同一对象。 */
export function sameRef(a: MemberRef | undefined, b: MemberRef | undefined): boolean {
  return refKey(a) === refKey(b)
}

const GROUP_ORDER: readonly RefKind[] = ['direct', 'reject', 'group', 'chain', 'node']
const listLabel: Record<ListKind, string> = { node: '节点列表', group: '节点组列表', chain: '链式代理列表' }

function createCatalog(): RefCatalog {
  const nodes = useResource((s) => api.nodesList(s))
  const groups = useResource((s) => api.groupsList(s))
  const chains = useResource((s) => api.chainsList(s))
  const lists = { node: nodes, group: groups, chain: chains } as const

  const reload = async () => {
    await Promise.all([nodes.reload(), groups.reload(), chains.reload()])
  }
  useEvents(['settings.changed', 'subscription.refreshed'], () => void reload(), { onReconnect: () => void reload() })

  const nodeMap = computed(() => new Map((nodes.data.value ?? []).map((n) => [n.id, n])))
  const groupMap = computed(() => new Map((groups.data.value ?? []).map((g) => [g.id, g])))
  const chainMap = computed(() => new Map((chains.data.value ?? []).map((c) => [c.id, c])))

  const loading = computed(() => Object.values(lists).some((r) => r.data.value === undefined && !r.error.value))
  const errors = computed(() =>
    (Object.keys(lists) as ListKind[]).flatMap((kind) => {
      const r = lists[kind]
      const error = r.error.value
      return error ? [{ kind, label: listLabel[kind], error, retryInMs: r.retryInMs.value }] : []
    }),
  )

  function lookupName(kind: ListKind, id: string): string | undefined {
    if (kind === 'node') return nodeMap.value.get(id)?.name
    if (kind === 'group') return groupMap.value.get(id)?.name
    return chainMap.value.get(id)?.name
  }

  function resolve(ref: MemberRef | undefined): ResolvedRef {
    if (!ref) return { kindLabel: '', name: '未选择', state: 'empty' }
    const kindLabel = refKind[ref.kind] ?? ref.kind
    if (ref.kind === 'direct' || ref.kind === 'reject')
      return { kind: ref.kind, kindLabel, name: kindLabel, state: 'ok' }
    if (!ref.id) return { kind: ref.kind, kindLabel, name: `未指定${kindLabel}`, state: 'empty' }
    const res = lists[ref.kind]
    const name = lookupName(ref.kind, ref.id)
    if (name !== undefined) return { kind: ref.kind, kindLabel, name, state: 'ok' }
    if (res.data.value === undefined) {
      const err = res.error.value
      return err
        ? {
            kind: ref.kind,
            kindLabel,
            name: '名称读取失败',
            state: 'error',
            note: `${listLabel[ref.kind]}读取失败：${err.message}`,
          }
        : { kind: ref.kind, kindLabel, name: '正在读取…', state: 'loading' }
    }
    // 列表有旧数据但最近一次刷新失败时,找不到的也可能是刚新建、还没读到的对象。
    return {
      kind: ref.kind,
      kindLabel,
      name: `已删除的${kindLabel}`,
      state: 'missing',
      note: res.error.value
        ? `找不到 id 为 ${ref.id} 的${kindLabel}；${listLabel[ref.kind]}刷新失败，无法确认是否已删除`
        : `找不到 id 为 ${ref.id} 的${kindLabel}，可能已被删除；用到它的流量会被拒绝，不会改走直连`,
    }
  }

  function options(filter: RefOptionsFilter = {}): RefOptionGroup[] {
    const allowed = new Set(filter.kinds ?? GROUP_ORDER)
    const excluded = new Set(filter.excludeIds ?? [])
    const make = (ref: MemberRef, name: string, detail?: string): RefOption => ({ ref, key: refKey(ref), name, detail })
    const out: RefOptionGroup[] = []
    for (const kind of GROUP_ORDER) {
      if (!allowed.has(kind)) continue
      let opts: RefOption[]
      if (kind === 'direct' || kind === 'reject') opts = [make({ kind }, refKind[kind])]
      else if (kind === 'group') {
        opts = (groups.data.value ?? [])
          .filter((g) => !excluded.has(g.id))
          .map((g) => make({ kind, id: g.id }, g.name, groupType[g.type] ?? g.type))
      } else if (kind === 'chain') {
        opts = (chains.data.value ?? [])
          .filter((c) => !excluded.has(c.id))
          .map((c) => make({ kind, id: c.id }, c.name, `${c.hops.length} 跳${c.enabled ? '' : ' · 已停用'}`))
      } else {
        opts = (nodes.data.value ?? [])
          .filter((n) => !excluded.has(n.id))
          .map((n) => make({ kind, id: n.id }, n.name, n.type))
      }
      if (opts.length) out.push({ kind, label: refKind[kind], options: opts })
    }
    return out
  }

  return {
    nodes,
    groups,
    chains,
    loading,
    errors,
    resolve,
    nameOf: (ref) => resolve(ref).name,
    options,
    reload,
  }
}

/** 没有组件使用后再保留这么久,切换页面时直接复用。 */
const KEEP_MS = 5000

let shared:
  { scope: EffectScope; catalog: RefCatalog; users: number; timer?: ReturnType<typeof setTimeout> } | undefined

/** 取共用的引用目录;在组件 setup 里调用,卸载时自动退订。 */
export function useRefCatalog(): RefCatalog {
  if (!shared) {
    const scope = effectScope(true)
    const catalog = scope.run(createCatalog) as RefCatalog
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
