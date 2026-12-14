// 连接页的数据整理:把连接快照换算成列表行(来源、目标、规则、出口链、速率),以及搜索、排序与相邻两帧的速率。
import type { Connection, ConnectionsSnapshot } from '@/api'
import { refKind } from '@/styles/semantic'

export interface ConnRow {
  id: string
  network: string
  /** 来源「IP:端口」。 */
  source: string
  inbound?: string
  /** 目标:有域名时为域名,否则为「IP:端口」。 */
  target: string
  /** 有域名时补充的「IP:端口」。 */
  targetAddr?: string
  rule?: string
  rulePayload?: string
  /** 出口链,从外层组到最终节点。 */
  path: string[]
  /** 最终出口。 */
  exit: string
  up: number
  down: number
  upRate?: number
  downRate?: number
  /** 开始时间(毫秒);读不出时为 NaN。 */
  startMs: number
  /** 搜索用的小写文本。 */
  text: string
}

/** 相邻两帧算出的速率(字节 / 秒);算不出时为空。 */
export interface FrameRates {
  byId: Map<string, { up?: number; down?: number }>
  totalUp?: number
  totalDown?: number
}

export const noRates: FrameRates = { byId: new Map() }

/** 「IP:端口」,IPv6 加方括号;没有 IP 时只写端口。 */
export function address(ip: string | undefined, port: number): string {
  if (!ip) return `端口 ${port}`
  return ip.includes(':') ? `[${ip}]:${port}` : `${ip}:${port}`
}

const builtinOutbounds: Record<string, string> = {
  direct: refKind.direct,
  block: refKind.reject,
  reject: refKind.reject,
}

/** 内核内置出站(direct / block)显示中文名,其余原样。 */
export function outboundLabel(tag: string): string {
  return builtinOutbounds[tag] ?? tag
}

function rate(cur: number, prev: number | undefined, dtSec: number): number | undefined {
  if (prev === undefined || !(dtSec > 0)) return undefined
  const d = cur - prev
  return d >= 0 ? Math.round(d / dtSec) : undefined
}

/** 相邻两帧的速率(字节 / 秒,取整);dtSec 为两帧相隔的秒数。字节数变小(连接被重建)时算不出。 */
export function frameRates(prev: ConnectionsSnapshot, cur: ConnectionsSnapshot, dtSec: number): FrameRates {
  const before = new Map(prev.connections.map((c) => [c.id, c]))
  const byId = new Map<string, { up?: number; down?: number }>()
  for (const c of cur.connections) {
    const p = before.get(c.id)
    if (!p) continue
    byId.set(c.id, {
      up: rate(c.uploadBytes, p.uploadBytes, dtSec),
      down: rate(c.downloadBytes, p.downloadBytes, dtSec),
    })
  }
  return {
    byId,
    totalUp: rate(cur.uploadTotalBytes, prev.uploadTotalBytes, dtSec),
    totalDown: rate(cur.downloadTotalBytes, prev.downloadTotalBytes, dtSec),
  }
}

export function toRow(c: Connection, rates: FrameRates): ConnRow {
  const source = address(c.sourceIp, c.sourcePort)
  const dest = address(c.destinationIp, c.destinationPort)
  const chain = c.chain?.length ? c.chain : c.exit ? [c.exit] : []
  const path = [...chain].reverse().map(outboundLabel)
  const r = rates.byId.get(c.id)
  const text = [source, c.inbound, c.host, dest, c.network, c.rule, c.rulePayload, ...chain, ...path]
    .filter(Boolean)
    .join(' ')
    .toLowerCase()
  return {
    id: c.id,
    network: c.network,
    source,
    inbound: c.inbound,
    target: c.host || dest,
    targetAddr: c.host ? dest : undefined,
    rule: c.rule,
    rulePayload: c.rulePayload,
    path,
    exit: path[path.length - 1] ?? '—',
    up: c.uploadBytes,
    down: c.downloadBytes,
    upRate: r?.up,
    downRate: r?.down,
    startMs: Date.parse(c.start),
    text,
  }
}

/** 按空格分隔的关键字都出现才算匹配(来源、目标、规则、出口链)。 */
export function filterRows(rows: ConnRow[], query: string): ConnRow[] {
  const terms = query.trim().toLowerCase().split(/\s+/).filter(Boolean)
  if (!terms.length) return rows
  return rows.filter((r) => terms.every((t) => r.text.includes(t)))
}

export type SortKey =
  'start' | 'source' | 'target' | 'network' | 'rule' | 'exit' | 'up' | 'down' | 'upRate' | 'downRate'
export type SortDir = 'asc' | 'desc'

export const sortOptions: readonly { key: SortKey; label: string }[] = [
  { key: 'start', label: '开始时间' },
  { key: 'source', label: '来源' },
  { key: 'target', label: '目标' },
  { key: 'network', label: '网络' },
  { key: 'rule', label: '规则' },
  { key: 'exit', label: '出口链' },
  { key: 'up', label: '上传量' },
  { key: 'down', label: '下载量' },
  { key: 'upRate', label: '上传速率' },
  { key: 'downRate', label: '下载速率' },
]

const numericKeys: ReadonlySet<SortKey> = new Set<SortKey>(['start', 'up', 'down', 'upRate', 'downRate'])

/** 换到新的排序列时的方向:数值与时间从大到小,文字按字母顺序。 */
export function defaultDir(key: SortKey): SortDir {
  return numericKeys.has(key) ? 'desc' : 'asc'
}

const collator = new Intl.Collator('zh-CN', { numeric: true, sensitivity: 'base' })

function numberOf(r: ConnRow, key: SortKey): number {
  switch (key) {
    case 'start':
      return Number.isFinite(r.startMs) ? r.startMs : 0
    case 'up':
      return r.up
    case 'down':
      return r.down
    case 'upRate':
      return r.upRate ?? -1
    case 'downRate':
      return r.downRate ?? -1
    default:
      return 0
  }
}

function textOf(r: ConnRow, key: SortKey): string {
  switch (key) {
    case 'source':
      return r.source
    case 'target':
      return r.target
    case 'network':
      return r.network
    case 'rule':
      return `${r.rule ?? ''} ${r.rulePayload ?? ''}`
    case 'exit':
      return r.path.join(' ')
    default:
      return ''
  }
}

/** 排序;相同时按 id,保证每帧刷新时行的先后不乱跳。 */
export function sortRows(rows: ConnRow[], key: SortKey, dir: SortDir): ConnRow[] {
  const sign = dir === 'asc' ? 1 : -1
  const cmp = numericKeys.has(key)
    ? (a: ConnRow, b: ConnRow) => numberOf(a, key) - numberOf(b, key)
    : (a: ConnRow, b: ConnRow) => collator.compare(textOf(a, key), textOf(b, key))
  return [...rows].sort((a, b) => sign * cmp(a, b) || collator.compare(a.id, b.id))
}
