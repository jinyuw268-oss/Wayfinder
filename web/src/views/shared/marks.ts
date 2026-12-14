// 线路标记的展示形状。固定标记看 kind；组或链用颜色和编号。单个节点没有编号。
import type { Chain, Group, LineMark, MemberRef, SiteExitKind, SiteMark } from '@/api'

export interface MarkView {
  kind: 'line' | 'direct' | 'reject' | 'node'
  color?: number
  number?: number
}

export function markFromLine(mark: LineMark | undefined, kind: MemberRef['kind']): MarkView {
  if (kind === 'direct') return { kind: 'direct' }
  if (kind === 'reject') return { kind: 'reject' }
  if (kind === 'node' || !mark) return { kind: 'node' }
  return { kind: 'line', color: mark.color, number: mark.number }
}

/** 常用网站结果上的标记。kind 优先；没有 kind 时用颜色和编号。 */
export function markFromSite(mark: SiteMark | undefined, exitKind: SiteExitKind): MarkView {
  if (mark?.kind === 'direct' || exitKind === 'direct') return { kind: 'direct' }
  if (mark?.kind === 'reject' || exitKind === 'reject') return { kind: 'reject' }
  if (exitKind === 'node') return { kind: 'node' }
  if (typeof mark?.color === 'number') return { kind: 'line', color: mark.color, number: mark.number ?? 0 }
  return { kind: 'node' }
}

export function markForRef(ref: MemberRef, groups: readonly Group[], chains: readonly Chain[]): MarkView {
  if (ref.kind === 'group') return markFromLine(groups.find((g) => g.id === ref.id)?.mark, 'group')
  if (ref.kind === 'chain') return markFromLine(chains.find((c) => c.id === ref.id)?.mark, 'chain')
  return markFromLine(undefined, ref.kind)
}
