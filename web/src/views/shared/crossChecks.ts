// 几项设置之间的约束,与后端保存时的核对一致,给目标分流、DNS 与内核设置页做事先提示:
//   - 透明代理开着时,入口白名单要求开启 FakeIP 与 DNS 劫持(按域名走代理的网站要拿到 FakeIP 地址才会进内核,
//     否则在入口被放行;劫持关闭时局域网设备的 DNS 查询不进内核,也拿不到 FakeIP 地址);
//   - 透明代理 TUN 网卡地址所在的段不能与 FakeIP 地址段重叠(两边都写了就核对,不论 FakeIP 开没开)。
import type { EntryMode, FakeIP, TProxyMode } from '@/api'

/** 透明代理开着、入口模式是白名单、FakeIP 没开:这种组合后端不接受(目标分流、DNS 与透明代理保存时都核对)。 */
export function whitelistWithoutFakeIp(entryMode: EntryMode, tproxyMode: TProxyMode, fakeipEnabled: boolean): boolean {
  return entryMode === 'whitelist' && tproxyMode !== 'off' && !fakeipEnabled
}

/** 透明代理开着、入口模式是白名单、DNS 劫持没开:这种组合后端也不接受(目标分流、DNS 与透明代理保存时都核对)。 */
export function whitelistWithoutHijack(entryMode: EntryMode, tproxyMode: TProxyMode, hijack: boolean): boolean {
  return entryMode === 'whitelist' && tproxyMode !== 'off' && !hijack
}

interface Prefix {
  v6: boolean
  addr: bigint
  bits: number
}

function parseV4(s: string): bigint | undefined {
  const parts = s.split('.')
  if (parts.length !== 4) return undefined
  let v = 0n
  for (const p of parts) {
    if (!/^\d{1,3}$/.test(p) || Number(p) > 255) return undefined
    v = (v << 8n) | BigInt(Number(p))
  }
  return v
}

/** 一段冒号分隔的 IPv6 分组;最后一组可以是嵌入的 IPv4 地址。 */
function groupsOf(parts: string[]): number[] | undefined {
  const out: number[] = []
  for (const [i, p] of parts.entries()) {
    if (p.includes('.')) {
      const v4 = i === parts.length - 1 ? parseV4(p) : undefined
      if (v4 === undefined) return undefined
      out.push(Number(v4 >> 16n), Number(v4 & 0xffffn))
    } else if (/^[0-9a-fA-F]{1,4}$/.test(p)) {
      out.push(parseInt(p, 16))
    } else {
      return undefined
    }
  }
  return out
}

function parseV6(s: string): bigint | undefined {
  const gap = s.indexOf('::')
  if (gap >= 0 && s.indexOf('::', gap + 1) >= 0) return undefined
  const head = groupsOf(gap < 0 ? s.split(':') : s.slice(0, gap) ? s.slice(0, gap).split(':') : [])
  const tail = groupsOf(gap < 0 ? [] : s.slice(gap + 2) ? s.slice(gap + 2).split(':') : [])
  if (!head || !tail) return undefined
  const missing = 8 - head.length - tail.length
  if (gap < 0 ? missing !== 0 : missing < 1) return undefined
  let v = 0n
  for (const g of [...head, ...Array<number>(gap < 0 ? 0 : missing).fill(0), ...tail]) v = (v << 16n) | BigInt(g)
  return v
}

function parsePrefix(s: string | undefined): Prefix | undefined {
  const t = s?.trim() ?? ''
  const slash = t.indexOf('/')
  if (slash < 0 || !/^\d{1,3}$/.test(t.slice(slash + 1))) return undefined
  const ip = t.slice(0, slash)
  const bits = Number(t.slice(slash + 1))
  const v6 = ip.includes(':')
  const addr = v6 ? parseV6(ip) : parseV4(ip)
  if (addr === undefined || bits > (v6 ? 128 : 32)) return undefined
  return { v6, addr, bits }
}

/** 两个地址段是否重叠(地址部分可以不是网络号);写法不对或地址族不同时为 false。 */
export function prefixesOverlap(a: string | undefined, b: string | undefined): boolean {
  const p = parsePrefix(a)
  const q = parsePrefix(b)
  if (!p || !q || p.v6 !== q.v6) return false
  const shift = BigInt((p.v6 ? 128 : 32) - Math.min(p.bits, q.bits))
  return p.addr >> shift === q.addr >> shift
}

export interface TunFakeIpOverlap {
  family: 4 | 6
  /** TUN 网卡地址,如 172.31.254.1/30。 */
  tun: string
  /** FakeIP 地址段,如 198.18.0.0/15。 */
  range: string
}

/** TUN 网卡地址与 FakeIP 地址段的重叠,IPv4 与 IPv6 各查一次;两边都写了才核对。 */
export function tunFakeIpOverlaps(
  tun: { inet4Address: string; inet6Address?: string },
  fakeip: Pick<FakeIP, 'inet4Range' | 'inet6Range'>,
): TunFakeIpOverlap[] {
  const pairs: TunFakeIpOverlap[] = [
    { family: 4, tun: tun.inet4Address.trim(), range: fakeip.inet4Range?.trim() ?? '' },
    { family: 6, tun: tun.inet6Address?.trim() ?? '', range: fakeip.inet6Range?.trim() ?? '' },
  ]
  return pairs.filter((p) => p.tun !== '' && p.range !== '' && prefixesOverlap(p.tun, p.range))
}
