// 节点组表单:接口对象与可编辑副本的换算、保存前校验、动态成员在浏览器里的预览筛选,以及测速参数的概要文案。
import type {
  FailoverLane,
  Group,
  GroupMembers,
  GroupType,
  LaneMode,
  MemberMode,
  MemberRef,
  ProbeParams,
  ProxyNode,
} from '@/api'
import { refKind } from '@/styles/semantic'
import { toBrowserRegex, validateHttpUrl, validateRegex, validateStatusList } from '@/views/shared'

export interface MembersForm {
  mode: MemberMode
  refs: MemberRef[]
  subscriptionIds: string[]
  include: string
  exclude: string
  /** 空串表示不设上限。 */
  maxRate: string
  excludeUnmarked: boolean
}

export interface LaneForm {
  /** 只在表单里区分页签(列表的 key),不提交。 */
  key: number
  name: string
  mode: LaneMode
  members: MembersForm
}

/**
 * 测速参数的编辑副本。地址与状态码是输入框原文,空串表示沿用全局测速设置;
 * 数值来自 IntField:留空为 undefined(沿用全局测速设置),写的不是整数时为 NaN。
 */
export interface ProbeForm {
  url: string
  acceptStatus: string
  timeoutMs: number | undefined
  intervalSec: number | undefined
  toleranceMs: number | undefined
}

export interface GroupForm {
  name: string
  type: GroupType
  members: MembersForm
  lanes: LaneForm[]
  probe: ProbeForm
  hidden: boolean
  /** 只改颜色;编号沿用已保存的。新增不传。 */
  color?: number
  markNumber?: number
}

export interface MembersErrors {
  refs?: string
  include?: string
  exclude?: string
  maxRate?: string
}

export type ProbeErrors = Partial<Record<keyof ProbeForm, string>>

export interface GroupErrors {
  name?: string
  members: MembersErrors
  /** 故障转移页签数量不够。 */
  lanes?: string
  laneMembers: MembersErrors[]
  probe: ProbeErrors
}

const copyRef = (r: MemberRef): MemberRef =>
  r.kind === 'direct' || r.kind === 'reject' ? { kind: r.kind } : { kind: r.kind, id: r.id }

export function membersToForm(m?: GroupMembers): MembersForm {
  return {
    mode: m?.mode ?? 'static',
    refs: (m?.refs ?? []).map(copyRef),
    subscriptionIds: [...(m?.subscriptionIds ?? [])],
    include: m?.include ?? '',
    exclude: m?.exclude ?? '',
    maxRate: m?.maxRate === undefined ? '' : String(m.maxRate),
    excludeUnmarked: m?.excludeUnmarked === true,
  }
}

export function cloneMembers(f: MembersForm): MembersForm {
  return { ...f, refs: f.refs.map(copyRef), subscriptionIds: [...f.subscriptionIds] }
}

/** 成员表单里是否已经有内容(列出了成员,或用了动态取法)。 */
export function hasMembers(f: MembersForm): boolean {
  return f.refs.length > 0 || f.mode === 'dynamic'
}

/** 空着表示不设上限。填了就必须大于 0 且不超过 100。 */
export function maxRateError(raw: string): string | undefined {
  const text = raw.trim()
  if (text === '') return undefined
  const cap = Number(text)
  if (!Number.isFinite(cap) || cap <= 0 || cap > 100) return '填大于 0 且不超过 100 的数。'
  return undefined
}

export function membersFromForm(f: MembersForm): GroupMembers {
  const out: GroupMembers = { mode: f.mode, refs: f.refs.map(copyRef) }
  if (f.mode === 'dynamic') {
    const include = f.include.trim()
    const exclude = f.exclude.trim()
    if (f.subscriptionIds.length) out.subscriptionIds = [...f.subscriptionIds]
    if (include) out.include = include
    if (exclude) out.exclude = exclude
  }
  const capText = f.maxRate.trim()
  if (capText !== '' && maxRateError(capText) === undefined) out.maxRate = Number(capText)
  if (f.excludeUnmarked) out.excludeUnmarked = true
  return out
}

export function newLane(key: number, mode: LaneMode = 'auto', members?: MembersForm): LaneForm {
  return { key, name: '', mode, members: members ?? membersToForm() }
}

/** 下一个页签的 key。 */
export function nextLaneKey(lanes: readonly LaneForm[]): number {
  return lanes.reduce((max, l) => Math.max(max, l.key), -1) + 1
}

/** 接口里 0 或缺省表示沿用全局设置,对应表单里留空。 */
const numValue = (n?: number) => n || undefined

/** 接口对象 → 表单;不给对象时是新增用的空表单。 */
export function groupToForm(g?: Group): GroupForm {
  return {
    name: g?.name ?? '',
    type: g?.type ?? 'urltest',
    members: membersToForm(g?.members),
    lanes: (g?.lanes ?? []).map((l, i) => ({
      key: i,
      name: l.name ?? '',
      mode: l.mode,
      members: membersToForm(l.members),
    })),
    probe: {
      url: g?.probe.url ?? '',
      acceptStatus: g?.probe.acceptStatus ?? '',
      timeoutMs: numValue(g?.probe.timeoutMs),
      intervalSec: numValue(g?.probe.intervalSec),
      toleranceMs: numValue(g?.probe.toleranceMs),
    },
    hidden: g?.hidden ?? false,
    color: g?.mark?.color,
    markNumber: g?.mark?.number,
  }
}

/** 提交的状态码写法:去掉空白。 */
const statusText = (s: string) => s.replace(/\s+/g, '')

/**
 * 组测速参数的取值范围,与后端一致:超时同全局测速设置(上限来自内核单节点测速接口),
 * 检查间隔与切换容差按节点组的保存校验。
 */
export const GROUP_PROBE_RANGES = {
  timeoutMs: { min: 500, max: 30000 },
  intervalSec: { min: 10, max: 86400 },
  toleranceMs: { min: 1, max: 10000 },
} as const

type RangeKey = keyof typeof GROUP_PROBE_RANGES

/** 在范围内的整数原样返回,其余(留空、写错、超出范围)为 undefined。 */
function inRange(n: number | undefined, key: RangeKey): number | undefined {
  const { min, max } = GROUP_PROBE_RANGES[key]
  return n !== undefined && Number.isSafeInteger(n) && n >= min && n <= max ? n : undefined
}

/**
 * 只提交范围内的整数,其余(留空、写错)都不提交,即沿用全局设置。
 * 显示出来的数值字段保存前已校验;手动选择组隐藏的检查间隔与切换容差不校验,写错的值在这里丢掉。
 */
function probeFromForm(p: ProbeForm): ProbeParams {
  const out: ProbeParams = {}
  const url = p.url.trim()
  const status = statusText(p.acceptStatus)
  if (url) out.url = url
  if (status) out.acceptStatus = status
  const timeout = inRange(p.timeoutMs, 'timeoutMs')
  const interval = inRange(p.intervalSec, 'intervalSec')
  const tolerance = inRange(p.toleranceMs, 'toleranceMs')
  if (timeout) out.timeoutMs = timeout
  if (interval) out.intervalSec = interval
  if (tolerance) out.toleranceMs = tolerance
  return out
}

function laneFromForm(l: LaneForm): FailoverLane {
  const lane: FailoverLane = { mode: l.mode, members: membersFromForm(l.members) }
  const name = l.name.trim()
  if (name) lane.name = name
  return lane
}

/** 表单 → 提交的接口对象。新增时 id 为空串,由后端分配。 */
export function formToGroup(f: GroupForm, id: string): Group {
  const group: Group = {
    id,
    name: f.name.trim(),
    type: f.type,
    members: f.type === 'failover' ? { mode: 'static', refs: [] } : membersFromForm(f.members),
    probe: probeFromForm(f.probe),
    hidden: f.hidden,
  }
  if (f.type === 'failover') group.lanes = f.lanes.map(laneFromForm)
  if (f.color !== undefined && f.markNumber !== undefined) group.mark = { color: f.color, number: f.markNumber }
  return group
}

/** 范围内的整数;留空(undefined)通过,沿用全局设置。IntField 在写的不是整数时给 NaN。 */
function validateRange(n: number | undefined, key: RangeKey): string | undefined {
  if (n === undefined || inRange(n, key) !== undefined) return undefined
  const { min, max } = GROUP_PROBE_RANGES[key]
  return `填 ${min}–${max} 的整数，或留空。`
}

/**
 * 手动选择组不按测速自动切换,检查间隔与切换容差不显示,也不校验:
 * 有效的数值照常提交,写得不对的保存时不提交(沿用全局设置)。
 */
export const usesSwitchParams = (type: GroupType) => type !== 'selector'

function validateProbe(p: ProbeForm, type: GroupType): ProbeErrors {
  const switching = usesSwitchParams(type)
  return {
    url: p.url.trim() ? validateHttpUrl(p.url) : undefined,
    // 校验的是要提交的写法(去掉空白之后)。
    acceptStatus: validateStatusList(statusText(p.acceptStatus)),
    timeoutMs: validateRange(p.timeoutMs, 'timeoutMs'),
    intervalSec: switching ? validateRange(p.intervalSec, 'intervalSec') : undefined,
    toleranceMs: switching ? validateRange(p.toleranceMs, 'toleranceMs') : undefined,
  }
}

function validateMembers(f: MembersForm, strict: boolean): MembersErrors {
  const e: MembersErrors = {}
  if (strict && f.mode === 'static' && f.refs.length === 0) e.refs = '至少列出一个成员'
  if (f.mode === 'dynamic') {
    e.include = validateRegex(f.include)
    e.exclude = validateRegex(f.exclude)
  }
  e.maxRate = maxRateError(f.maxRate)
  return e
}

/** 名称被谁占用:占用者的种类名称与它的名称;没被占用时为 undefined。 */
export type NameOwner = (name: string) => { kind: string; name: string } | undefined

const foldName = (s: string) => s.trim().toLowerCase()

/**
 * 节点组名称的占用情况,与后端保存节点组时的核对一致:和节点、链式代理、其他节点组比较都不区分大小写、
 * 忽略首尾空白(与链式代理的预检 chainNameOwner 相同)。selfId 为正在编辑的组,不和自己比。
 * 几处同名时报节点组,其次链式代理,再次节点。
 */
export function groupNameOwner(
  nodes: readonly { name: string }[],
  groups: readonly { id: string; name: string }[],
  chains: readonly { name: string }[],
  selfId?: string,
): NameOwner {
  const folded = new Map<string, { kind: string; name: string }>()
  for (const n of nodes) folded.set(foldName(n.name), { kind: refKind.node, name: n.name })
  for (const c of chains) folded.set(foldName(c.name), { kind: refKind.chain, name: c.name })
  for (const g of groups) if (g.id !== selfId) folded.set(foldName(g.name), { kind: refKind.group, name: g.name })
  return (name) => folded.get(foldName(name))
}

/**
 * 保存前校验。strict 为 false 时只报写法错误(正则、地址、数字),不报「没填」一类的错误,
 * 用于用户还没点保存时的即时提示;taken 给出名称被谁占用(见 groupNameOwner)。
 */
export function validateGroupForm(f: GroupForm, strict: boolean, taken: NameOwner): GroupErrors {
  const errors: GroupErrors = { members: {}, laneMembers: [], probe: validateProbe(f.probe, f.type) }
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
  if (f.type === 'failover') {
    if (strict && f.lanes.length < 2) errors.lanes = '故障转移至少需要两个页签。'
    errors.laneMembers = f.lanes.map((l) => validateMembers(l.members, strict))
  } else {
    errors.members = validateMembers(f.members, strict)
  }
  return errors
}

export function countErrors(e: GroupErrors): number {
  const count = (o: object) => Object.values(o).filter(Boolean).length
  return (
    (e.name ? 1 : 0) +
    (e.lanes ? 1 : 0) +
    count(e.members) +
    e.laneMembers.reduce((sum, m) => sum + count(m), 0) +
    count(e.probe)
  )
}

export type MembersPreview =
  { state: 'ok'; /** 来源订阅里的节点数。 */ base: number; matched: ProxyNode[] } | { state: 'invalid' }

/** 按动态取法的来源订阅与包含 / 排除规则,在给定节点里筛出会自动收入的节点(保持节点列表的顺序)。 */
export function previewMembers(nodes: readonly ProxyNode[], f: MembersForm): MembersPreview {
  const include = f.include.trim()
  const exclude = f.exclude.trim()
  if (validateRegex(include) || validateRegex(exclude)) return { state: 'invalid' }
  const inc = include ? toBrowserRegex(include) : undefined
  const exc = exclude ? toBrowserRegex(exclude) : undefined
  if ((include && !inc) || (exclude && !exc)) return { state: 'invalid' }
  const subs = new Set(f.subscriptionIds)
  const pool = subs.size ? nodes.filter((n) => subs.has(n.subscriptionId)) : [...nodes]
  const matched = pool.filter((n) => (!inc || inc.test(n.name)) && (!exc || !exc.test(n.name)))
  return { state: 'ok', base: pool.length, matched }
}

function seconds(sec: number): string {
  if (sec % 3600 === 0) return `${sec / 3600} 小时`
  if (sec % 60 === 0) return `${sec / 60} 分钟`
  return `${sec} 秒`
}

function millis(ms: number): string {
  return ms >= 1000 && ms % 1000 === 0 ? `${ms / 1000} 秒` : `${ms} 毫秒`
}

/** 组的测速参数概要;没有自定义的项沿用全局测速设置。手动选择组用不到检查间隔与切换容差,不列出。 */
export function describeProbe(p: ProbeParams, type: GroupType): string {
  const switching = usesSwitchParams(type)
  const parts: string[] = []
  if (p.url) parts.push(`地址 ${p.url}`)
  if (p.acceptStatus) parts.push(`状态码 ${p.acceptStatus}`)
  if (p.timeoutMs) parts.push(`超时 ${millis(p.timeoutMs)}`)
  if (switching && p.intervalSec) parts.push(`检查间隔 ${seconds(p.intervalSec)}`)
  if (switching && p.toleranceMs) parts.push(`切换容差 ${millis(p.toleranceMs)}`)
  if (!parts.length) return '全部沿用全局测速设置。'
  return parts.length === (switching ? 5 : 3) ? parts.join(' · ') : `${parts.join(' · ')}；其余沿用全局设置`
}
