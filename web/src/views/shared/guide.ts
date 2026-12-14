// 接入指南(/guide)里坑点条目的锚点。设置项旁的提示按它链到指南的对应条目;指南页的坑点条目与这里一一对应。

export const guideTopics = [
  'ipv6',
  'encrypted-dns',
  'device-vpn',
  'ai-region',
  'chain-first-hop',
  'manual-nodes',
  'traffic-rate',
  'terminal-hostname',
  'first-match',
  'whitelist-entry',
  'time-zone',
  'rule-set-missing',
  'dns-rewrite',
] as const

export type GuideTopic = (typeof guideTopics)[number]

/** 指南里某个坑点条目的地址(路径与路由表里的指南页一致)。提示在新标签页打开它,不经 router 导航。 */
export function guideHref(topic: GuideTopic): string {
  return `/guide#${topic}`
}
