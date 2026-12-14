// 只写了 IPv4、没有网卡地址时提示「只匹配 IPv4」。能对上唯一网卡地址才给替换按钮。
import type { LanClient } from '@/api'

function filled(lines: readonly string[]): string[] {
  return lines.map((s) => s.trim()).filter((s) => s !== '')
}

function isIpv4(value: string): boolean {
  const host = value.split('/')[0] ?? value
  if (!/^\d{1,3}(\.\d{1,3}){3}$/.test(host)) return false
  return host.split('.').every((n) => Number(n) <= 255)
}

export function ipv4OnlyHint(ips: readonly string[], macs: readonly string[]): boolean {
  if (filled(macs).length > 0) return false
  const list = filled(ips)
  return list.length > 0 && list.every(isIpv4)
}

/** 识别条件里唯一的一条 IPv4 主机地址，能对上唯一网卡地址时返回它。 */
export function replaceableMac(
  ips: readonly string[],
  macs: readonly string[],
  clients: readonly Pick<LanClient, 'ip' | 'mac'>[],
): string | undefined {
  if (!ipv4OnlyHint(ips, macs)) return undefined
  const exact = filled(ips).filter((ip) => !ip.includes('/'))
  if (exact.length !== 1) return undefined
  const ip = exact[0]
  const found = new Set(clients.filter((c) => c.ip === ip && c.mac).map((c) => c.mac as string))
  if (found.size !== 1) return undefined
  return [...found][0]
}
