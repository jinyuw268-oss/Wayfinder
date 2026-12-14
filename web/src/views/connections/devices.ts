// 连接按来源 IP 合成一台设备。不同 IP 不并成一台。主机名来自局域网终端。
import type { Chain, Connection, Group, LanClient } from '@/api'
import { markForRef, type MarkView } from '@/views/shared/marks'

export interface DeviceBucket {
  ip: string
  name: string
  total: number
  proxy: number
  direct: number
  exitName: string
  mark: MarkView
  latest: string
  connections: Connection[]
}

function mainName(c: Connection): string {
  const chain = c.chain ?? []
  if (chain.length > 0) return chain[chain.length - 1] ?? c.exit ?? '—'
  return c.exit || '—'
}

function markOf(name: string, groups: readonly Group[], chains: readonly Chain[]): MarkView {
  if (name === 'direct' || name === '直连') return { kind: 'direct' }
  if (name === 'block' || name === 'reject' || name === '拒绝') return { kind: 'reject' }
  const group = groups.find((g) => g.name === name)
  if (group) return markForRef({ kind: 'group', id: group.id }, groups, chains)
  const chain = chains.find((c) => c.name === name)
  if (chain) return markForRef({ kind: 'chain', id: chain.id }, groups, chains)
  return { kind: 'node' }
}

export function groupDevices(
  connections: readonly Connection[],
  clients: readonly Pick<LanClient, 'ip' | 'hostname'>[],
  groups: readonly Group[] = [],
  chains: readonly Chain[] = [],
): DeviceBucket[] {
  const host = new Map(clients.filter((c) => c.hostname).map((c) => [c.ip, c.hostname as string]))
  const byIp = new Map<string, Connection[]>()
  for (const c of connections) {
    const list = byIp.get(c.sourceIp) ?? []
    list.push(c)
    byIp.set(c.sourceIp, list)
  }
  return [...byIp.entries()].map(([ip, list]) => {
    const tally = new Map<string, number>()
    let direct = 0
    let latest = ''
    for (const c of list) {
      const name = mainName(c)
      tally.set(name, (tally.get(name) ?? 0) + 1)
      if (name === 'direct' || name === '直连') direct += 1
      if (c.start > latest) latest = c.start
    }
    let exitName = '—'
    let best = 0
    for (const [name, n] of tally) {
      if (n > best) {
        best = n
        exitName = name
      }
    }
    return {
      ip,
      name: host.get(ip) || ip,
      total: list.length,
      proxy: list.length - direct,
      direct,
      exitName: exitName === 'direct' ? '直连' : exitName === 'block' ? '拒绝' : exitName,
      mark: markOf(exitName, groups, chains),
      latest,
      connections: list,
    }
  })
}
