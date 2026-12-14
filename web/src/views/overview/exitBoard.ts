// 概览出口表：启用的分流用到的组、链、单个节点、直连、拒绝各一行。兜底标在对应行上。
import type {
  Chain,
  Connection,
  ConnectivityCheck,
  Group,
  MemberRef,
  NodeProbe,
  ProxiesView,
  RoutingSettings,
} from '@/api'
import { delayDisplay, nodeProtocol, rateDisplay, type DelayOutcome, type RateDisplay } from '@/styles/semantic'
import { markFromLine, type MarkView } from '@/views/shared/marks'

export type LoadState = 'loading' | 'ok' | 'error'
export type CountCell = number | '…' | '—'

export interface ExitRow {
  key: string
  kind: 'group' | 'chain' | 'node' | 'direct' | 'reject'
  name: string
  typeLabel: string
  mark: MarkView
  node: string
  rate: RateDisplay
  delayText: string
  routes: CountCell
  connections: CountCell
  fallback: boolean
}

export interface ExitBoardInput {
  routing?: RoutingSettings
  routingState: LoadState
  groups?: Group[]
  groupsState: LoadState
  chains?: Chain[]
  chainsState: LoadState
  proxies?: ProxiesView
  proxiesState: LoadState
  connections?: Connection[]
  connectionsState: LoadState
  direct?: ConnectivityCheck
}

const dash = rateDisplay(undefined)

function refKey(ref: MemberRef): string {
  return ref.kind === 'direct' || ref.kind === 'reject' ? ref.kind : `${ref.kind}:${ref.id ?? ''}`
}

function pushUnique(order: MemberRef[], seen: Set<string>, ref: MemberRef) {
  const key = refKey(ref)
  if (seen.has(key)) return
  seen.add(key)
  order.push(ref)
}

function connectionCell(input: ExitBoardInput, match: (c: Connection) => boolean): CountCell {
  if (input.connectionsState === 'loading') return '…'
  if (input.connectionsState !== 'ok' || !input.connections) return '—'
  if (input.connections.length === 0) return 0
  const usable = input.connections.filter((c) => (c.chain?.length ?? 0) > 0)
  if (usable.length === 0) return '—'
  return usable.filter(match).length
}

function includesName(c: Connection, name: string | undefined): boolean {
  return !!name && (c.chain ?? []).includes(name)
}

/** 延迟格：测速成功写毫秒数，失败、未测写原因；没有测速结果写「—」。 */
function delayOf(probe: NodeProbe | undefined): string {
  if (!probe) return '—'
  const outcome: DelayOutcome =
    probe.status === 'ok' || probe.status === 'slow'
      ? 'ok'
      : probe.status === 'failed' || probe.status === 'unexpected'
        ? 'failed'
        : 'none'
  return delayDisplay({ outcome, delayMs: probe.delayMs }).text
}

export function buildExitRows(input: ExitBoardInput): { empty: boolean; rows: ExitRow[] } {
  if (input.routingState !== 'ok' || !input.routing) return { empty: false, rows: [] }
  const enabled = input.routing.entries.filter((e) => e.enabled)
  if (enabled.length === 0) return { empty: true, rows: [] }

  const order: MemberRef[] = []
  const seen = new Set<string>()
  for (const entry of enabled) pushUnique(order, seen, entry.exit)
  pushUnique(order, seen, input.routing.fallback)

  const counts = new Map<string, number>()
  for (const entry of enabled) {
    const key = refKey(entry.exit)
    counts.set(key, (counts.get(key) ?? 0) + 1)
  }

  const groupById = new Map((input.groups ?? []).map((g) => [g.id, g]))
  const chainById = new Map((input.chains ?? []).map((c) => [c.id, c]))
  const viewById = new Map((input.proxies?.groups ?? []).map((g) => [g.id, g]))
  const nodeById = new Map((input.proxies?.nodes ?? []).map((n) => [n.id, n]))

  const rows = order.map((ref): ExitRow => {
    const key = refKey(ref)
    const fallback = refKey(ref) === refKey(input.routing!.fallback)
    const routes = counts.get(key) ?? 0
    if (ref.kind === 'direct') {
      const check = input.direct
      const delayText = !check
        ? '…'
        : check.ok
          ? String(check.delayMs ?? '—')
          : check.failure === 'timeout'
            ? '超时'
            : '失败'
      return {
        key,
        kind: 'direct',
        name: '直连',
        typeLabel: '—',
        mark: { kind: 'direct' },
        node: '直连',
        rate: dash,
        delayText,
        routes,
        connections: connectionCell(input, (c) => (c.chain ?? []).includes('direct')),
        fallback,
      }
    }
    if (ref.kind === 'reject') {
      return {
        key,
        kind: 'reject',
        name: '拒绝',
        typeLabel: '—',
        mark: { kind: 'reject' },
        node: '—',
        rate: dash,
        delayText: '—',
        routes,
        connections: connectionCell(input, (c) => (c.chain ?? []).some((n) => n === 'block' || n === 'reject')),
        fallback,
      }
    }
    if (ref.kind === 'chain') {
      const chain = chainById.get(ref.id ?? '')
      const missing = input.chainsState === 'error' && !chain
      return {
        key,
        kind: 'chain',
        name: chain?.name ?? (missing ? '…' : '链'),
        typeLabel: '链式',
        mark: markFromLine(chain?.mark, 'chain'),
        node: '—',
        rate: dash,
        delayText: '—',
        routes,
        connections: connectionCell(input, (c) => includesName(c, chain?.name)),
        fallback,
      }
    }
    if (ref.kind === 'node') {
      // 单个节点当出口没有线路标记，用中性圆点；各格取代理页数据里的这个节点。
      const node = nodeById.get(ref.id ?? '')
      const missing = input.proxiesState === 'error' && !node
      return {
        key,
        kind: 'node',
        name: node?.name ?? (missing ? '…' : '节点'),
        typeLabel: node ? (nodeProtocol[node.type] ?? node.type) : '—',
        mark: markFromLine(undefined, 'node'),
        node: node?.name ?? '—',
        rate: node ? rateDisplay(node.rate) : dash,
        delayText: delayOf(node?.probe),
        routes,
        connections: connectionCell(input, (c) => includesName(c, node?.name)),
        fallback,
      }
    }
    const group = groupById.get(ref.id ?? '')
    const view = viewById.get(ref.id ?? '')
    const missing = input.groupsState === 'error' && !group && !view
    const typeLabel = group?.type === 'selector' ? '手动' : group?.type === 'failover' ? '转移' : group ? '自动' : '—'
    const now = view?.now
    const member =
      view?.members.find((m) => m.selected) ?? (now ? view?.members.find((m) => m.name === now) : undefined)
    const node = now === 'direct' ? '直连' : now === 'block' ? '拒绝' : now || '—'
    return {
      key,
      kind: 'group',
      name: group?.name ?? view?.name ?? (missing ? '…' : '组'),
      typeLabel,
      mark: markFromLine(group?.mark, 'group'),
      node,
      rate: member?.ref.kind === 'node' ? rateDisplay(member.rate) : dash,
      delayText: delayOf(member?.probe),
      routes,
      connections: connectionCell(input, (c) => includesName(c, group?.name ?? view?.name)),
      fallback,
    }
  })
  return { empty: false, rows }
}
