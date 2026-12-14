// 目标分流条目的小工具:匹配条件的字段名称与条数、规范写法(判断是否改过)与新条目 id。
// 规则集种类的名称用 styles/semantic.ts 的 ruleSetKind。
import type { RouteMatch, RoutingEntry } from '@/api'

/** 匹配条件里按条数显示的字段(规则集单独显示名字)。 */
export const countedFields = [
  { key: 'domains', label: '域名' },
  { key: 'domainSuffixes', label: '域名后缀' },
  { key: 'domainKeywords', label: '关键字' },
  { key: 'domainRegexes', label: '正则' },
  { key: 'ipCidrs', label: 'IP 段' },
  { key: 'ports', label: '端口' },
] as const

export type CountedField = (typeof countedFields)[number]['key']

const MATCH_KEYS = [
  'ruleSets',
  'domains',
  'domainSuffixes',
  'domainKeywords',
  'domainRegexes',
  'ipCidrs',
  'ports',
] as const satisfies readonly (keyof RouteMatch)[]

/** 匹配条件的总条数(规则集按个数计);0 表示没有任何条件。 */
export function conditionCount(m: RouteMatch): number {
  return MATCH_KEYS.reduce((n, k) => n + (m[k]?.length ?? 0), 0)
}

/** 按固定字段顺序、去掉空列表的匹配条件。 */
export function normalizeMatch(m: RouteMatch): RouteMatch {
  const out: RouteMatch = {}
  for (const k of MATCH_KEYS) {
    const v = m[k]
    if (v?.length) out[k] = [...v]
  }
  return out
}

/** 条目的规范写法:比较草稿里的条目与已保存的是否一样,不受字段顺序与空列表影响。 */
export function entryKey(e: RoutingEntry): string {
  return JSON.stringify([e.id, e.name, e.builtin, e.enabled, e.exit.kind, e.exit.id ?? '', normalizeMatch(e.match)])
}

/** 新自定义条目的 id(前端生成,保存后以接口返回为准);用 getRandomValues,不要求安全上下文。 */
export function newEntryId(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(6))
  return `entry-${Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')}`
}
