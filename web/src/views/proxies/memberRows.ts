// 代理页成员行：收起时当前节点加延迟最低的 5 个；展开后按延迟、倍率或名称排序。
import type { Group, GroupMemberView, NodeRate } from '@/api'

export type MemberSort = 'delay' | 'rate' | 'name'

function sameMember(a: GroupMemberView, b: GroupMemberView): boolean {
  return a.ref.kind === b.ref.kind && a.ref.id === b.ref.id && a.name === b.name
}

function hasDelay(m: GroupMemberView): boolean {
  return (m.probe.status === 'ok' || m.probe.status === 'slow') && typeof m.probe.delayMs === 'number'
}

/** 收起时的行。当前节点已在最低 5 个里则 5 行，否则当前行加上这 5 行。 */
export function previewMembers(members: readonly GroupMemberView[], current?: GroupMemberView): GroupMemberView[] {
  const ranked = members
    .filter(hasDelay)
    .slice()
    .sort((a, b) => (a.probe.delayMs ?? 0) - (b.probe.delayMs ?? 0))
  const top = ranked.slice(0, 5)
  if (!current) return top
  if (top.some((m) => sameMember(m, current))) return top
  return [current, ...top]
}

function rateValue(rate: NodeRate | undefined): number {
  return rate?.status === 'marked' && typeof rate.value === 'number' ? rate.value : Number.POSITIVE_INFINITY
}

export function sortMembers(members: readonly GroupMemberView[], key: MemberSort): GroupMemberView[] {
  return members.slice().sort((a, b) => {
    if (key === 'name') return a.name.localeCompare(b.name, 'zh')
    if (key === 'rate') {
      const delta = rateValue(a.rate) - rateValue(b.rate)
      return delta !== 0 ? delta : a.name.localeCompare(b.name, 'zh')
    }
    const ad = hasDelay(a) ? (a.probe.delayMs ?? 0) : Number.POSITIVE_INFINITY
    const bd = hasDelay(b) ? (b.probe.delayMs ?? 0) : Number.POSITIVE_INFINITY
    return ad !== bd ? ad - bd : a.name.localeCompare(b.name, 'zh')
  })
}

export function exclusionLine(
  count: number | undefined,
  maxRate?: number,
  excludeUnmarked?: boolean,
  failover = false,
): string | undefined {
  const n = count ?? 0
  if (n <= 0) return undefined
  if (failover) return `各页签共排除 ${n} 个`
  const reasons: string[] = []
  if (maxRate !== undefined) reasons.push(`倍率高于 ${maxRate}`)
  if (excludeUnmarked) reasons.push('未标明')
  if (reasons.length === 0) return `已排除 ${n} 个`
  return `已排除 ${n} 个：${reasons.join('、')}`
}

/** 把上限写成 1 之后，节点成员会不会一个不剩。组、链、直连、拒绝和未标明的节点留下。 */
export function capWouldEmpty(members: readonly GroupMemberView[]): boolean {
  return !members.some((m) => {
    if (m.ref.kind !== 'node') return true
    return !(m.rate?.status === 'marked' && typeof m.rate.value === 'number' && m.rate.value > 1)
  })
}

/** 只给这一组写上倍率上限 1，其余字段保持原样。 */
export function capAtOne(config: Group, activeLane = 0): Group {
  const next: Group = {
    ...config,
    members: { ...config.members },
    lanes: config.lanes?.map((lane) => ({ ...lane, members: { ...lane.members } })),
  }
  if (next.type === 'failover') {
    const lane = next.lanes?.[activeLane]
    if (lane) lane.members = { ...lane.members, maxRate: 1 }
  } else {
    next.members = { ...next.members, maxRate: 1 }
  }
  return next
}

export function showCapHint(auto: boolean, maxRate: number | undefined, members: readonly GroupMemberView[]): boolean {
  if (!auto || maxRate !== undefined) return false
  return members.some((m) => m.rate?.status === 'marked' && typeof m.rate.value === 'number' && m.rate.value > 1)
}
