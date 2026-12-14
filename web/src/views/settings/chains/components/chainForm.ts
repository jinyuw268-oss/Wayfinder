// 链式代理表单:接口对象与可编辑副本的换算、保存前校验。
import type { Chain, MemberRef, RefKind } from '@/api'
import { refKind } from '@/styles/semantic'

/**
 * 停用的后果:停用的链在内核里换成拒绝出站,经它出去的流量被断开,不会改走直连或别的出口;
 * 编辑框的开关说明与列表里停用前的确认都用这一句。
 */
export const DISABLE_EFFECT = '停用后经它的流量被拒绝。'
export const DISABLE_DETAIL =
  '停用后不会改走直连。引用这条链的分流会断开。终端策略和节点组会断开。共享网络和代理 DNS 会断开。重新启用或改掉引用后恢复。设置会保留。'

/** 跳点能引用的种类;直连与拒绝不能当作一跳。 */
export const HOP_KINDS: readonly RefKind[] = ['node', 'group', 'chain']
export const MIN_HOPS = 2

export interface HopForm {
  /** 只在表单里区分各跳(列表的 key),不提交。 */
  key: number
  ref?: MemberRef
}

export interface ChainForm {
  name: string
  enabled: boolean
  hops: HopForm[]
  color?: number
  markNumber?: number
}

export interface ChainErrors {
  name?: string
  /** 跳数不够。 */
  hops?: string
  /** 每一跳的错误,与 hops 同序。 */
  hopRefs: (string | undefined)[]
}

/** 接口对象 → 表单;不给对象时是新增用的表单(两个待选的跳点)。 */
export function chainToForm(c?: Chain): ChainForm {
  const hops: HopForm[] = (c?.hops ?? []).map((r, key) => ({ key, ref: { kind: r.kind, id: r.id } }))
  while (hops.length < MIN_HOPS) hops.push({ key: hops.length })
  return { name: c?.name ?? '', enabled: c?.enabled ?? true, hops, color: c?.mark?.color, markNumber: c?.mark?.number }
}

/** 下一跳的 key。 */
export function nextHopKey(hops: readonly HopForm[]): number {
  return hops.reduce((max, h) => Math.max(max, h.key), -1) + 1
}

/** 表单 → 提交的接口对象。新增时 id 为空串,由后端分配。 */
export function formToChain(f: ChainForm, id: string): Chain {
  const chain: Chain = {
    id,
    name: f.name.trim(),
    enabled: f.enabled,
    hops: f.hops.flatMap((h) => (h.ref ? [{ kind: h.ref.kind, id: h.ref.id }] : [])),
  }
  if (f.color !== undefined && f.markNumber !== undefined) chain.mark = { color: f.color, number: f.markNumber }
  return chain
}

/** 名称被谁占用:占用者的种类名称与它的名称;没被占用时为 undefined。 */
export type NameOwner = (name: string) => { kind: string; name: string } | undefined

const foldName = (s: string) => s.trim().toLowerCase()

/**
 * 链式代理名称的占用情况,与后端保存链式代理时的核对一致:和节点、节点组、其他链式代理比较都不区分大小写、
 * 忽略首尾空白。selfId 为正在编辑的链,不和自己比。
 */
export function chainNameOwner(
  nodes: readonly { name: string }[],
  groups: readonly { name: string }[],
  chains: readonly { id: string; name: string }[],
  selfId?: string,
): NameOwner {
  const folded = new Map<string, { kind: string; name: string }>()
  for (const n of nodes) folded.set(foldName(n.name), { kind: refKind.node, name: n.name })
  for (const g of groups) folded.set(foldName(g.name), { kind: refKind.group, name: g.name })
  for (const c of chains) if (c.id !== selfId) folded.set(foldName(c.name), { kind: refKind.chain, name: c.name })
  return (name) => folded.get(foldName(name))
}

/**
 * 保存前校验。strict 为 false 时只报重名,不报「没填」一类的错误(用户还没点保存时);
 * taken 给出名称被谁占用(见 chainNameOwner)。
 */
export function validateChainForm(f: ChainForm, strict: boolean, taken: NameOwner): ChainErrors {
  const errors: ChainErrors = { hopRefs: f.hops.map((h) => (strict && !h.ref ? '请选择这一跳。' : undefined)) }
  const name = f.name.trim()
  const owner = name ? taken(name) : undefined
  if (!name) {
    if (strict) errors.name = '请填写名称。'
  } else if (owner) {
    const caseNote = owner.name !== name ? '大小写不计。' : ''
    errors.name = caseNote
      ? `与${owner.kind}「${owner.name}」重名。${caseNote}`
      : `与${owner.kind}「${owner.name}」重名。`
  }
  if (strict && f.hops.length < MIN_HOPS) errors.hops = '链式代理至少需要两跳。'
  return errors
}

export function countChainErrors(e: ChainErrors): number {
  return (e.name ? 1 : 0) + (e.hops ? 1 : 0) + e.hopRefs.filter(Boolean).length
}
