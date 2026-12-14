// 删除仍被引用的链式代理时,后端 409 的 detail.references 列出全部引用方(所在设置、id、名称、字段、称呼);
// 这里把每一处讲成用户能找到的位置,并给出要去改的设置页。后端给了称呼(label)就直接用;没给时按所在设置与字段说,
// 名称没有时退到 id。detail 的形状不对时不编内容,只显示后端的 message。
import type { ApiError } from '@/api'

export interface Referrer {
  /** 引用方所在的设置部分:routing / terminals / groups / chains / sharedServers / dns。 */
  section: string
  id?: string
  name?: string
  /** 引用所在的字段,如 "entries[2].exit"、"fallback"、"proxyServers[0].exit"。 */
  field: string
  /** 后端给的称呼,如「分流条目「国外网站」」「目标分流的兜底出口」「代理 DNS(第 1 个)」。 */
  label?: string
}

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null
const optString = (v: unknown) => (typeof v === 'string' && v !== '' ? v : undefined)

/** 删除失败的说明:后端的 message 与逐处的引用方。 */
export interface DeleteError {
  message: string
  referrers: Referrer[]
}

/** 409 conflict 的 detail.references;没有或形状不对时为空数组。 */
export function referrersOf(err: ApiError | undefined): Referrer[] {
  const refs = isObject(err?.detail) ? err.detail.references : undefined
  if (!Array.isArray(refs)) return []
  return refs.flatMap((r) =>
    isObject(r) && typeof r.section === 'string' && typeof r.field === 'string'
      ? [
          {
            section: r.section,
            field: r.field,
            id: optString(r.id),
            name: optString(r.name),
            label: optString(r.label),
          },
        ]
      : [],
  )
}

const dnsLists: Record<string, string> = {
  proxyServers: '代理 DNS',
  directServers: '直连 DNS',
  nodeServers: '节点专用 DNS',
}

/** 字段里的序号(从 0 起)换成第几个。 */
const ordinal = (s: string | undefined) => Number(s ?? 0) + 1

/**
 * 一处引用讲成一句话:后端给了称呼就用称呼;没给时自己拼,如「目标分流条目「国外网站」的出口」
 * 「节点组「自动选择」第 2 个页签的成员」,没有名称时写 id。
 */
export function describeReferrer(r: Referrer): string {
  if (r.label) return r.label
  const who = r.name ? `「${r.name}」` : r.id ? `（id ${r.id}）` : ''
  switch (r.section) {
    case 'routing':
      return r.field === 'fallback' ? '目标分流的兜底出口' : `目标分流条目${who}的出口`
    case 'terminals':
      return `终端策略${who}的出口`
    case 'groups': {
      const lane = /^lanes\[(\d+)\]/.exec(r.field)
      return lane ? `节点组${who}第 ${ordinal(lane[1])} 个页签的成员` : `节点组${who}的成员`
    }
    case 'chains': {
      const hop = /^hops\[(\d+)\]/.exec(r.field)
      return hop ? `链式代理${who}的第 ${ordinal(hop[1])} 跳` : `链式代理${who}`
    }
    case 'sharedServers':
      return `共享网络服务${who}的出口`
    case 'dns': {
      const m = /^(\w+)\[(\d+)\]/.exec(r.field)
      const list = m ? dnsLists[m[1] ?? ''] : undefined
      return list ? `第 ${ordinal(m?.[2])} 个${list} 服务器的出口` : `DNS 设置里的出口（${r.field}）`
    }
    default:
      return `${r.section}${who}（${r.field}）`
  }
}

const sectionRoute: Record<string, string> = {
  routing: 'settings-routing',
  terminals: 'settings-terminals',
  groups: 'settings-outbounds',
  sharedServers: 'settings-shared-network',
  dns: 'settings-dns',
}

/** 要去改这处引用的设置页(路由名);引用方是本页的其他链式代理时为空。 */
export const referrerRoute = (r: Referrer): string | undefined => sectionRoute[r.section]
