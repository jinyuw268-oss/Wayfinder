// 规则推算的「来源终端」输入:一个输入框填 IP 或 MAC,换成 RuleLookupRequest.source(留空表示不按终端策略推算)。
import type { RuleLookupSource } from '@/api'
import { validateIp, validateMac } from '@/views/shared'

export type ParsedSource = { ok: true; source?: RuleLookupSource } | { ok: false; error: string }

/** 来源终端的写法:单个 IPv4 / IPv6 地址(不是网段)或 MAC 地址;留空为不指定。 */
export function parseLookupSource(value: string): ParsedSource {
  const s = value.trim()
  if (s === '') return { ok: true }
  if (!validateMac(s)) return { ok: true, source: { mac: s } }
  if (!s.includes('/') && !validateIp(s)) return { ok: true, source: { ip: s } }
  return { ok: false, error: '填一个 IP 或 MAC。例如 192.0.2.20。' }
}

/** 来源终端讲成一句话,如「来源终端 192.0.2.20」;没有指定时为空串。 */
export function describeLookupSource(source: RuleLookupSource | undefined): string {
  const v = source?.ip ?? source?.mac
  return v ? `来源终端 ${v}` : ''
}

/** 两个来源是否相同(都没指定也算相同)。 */
export function sameLookupSource(a: RuleLookupSource | undefined, b: RuleLookupSource | undefined): boolean {
  return (a?.ip ?? '') === (b?.ip ?? '') && (a?.mac ?? '') === (b?.mac ?? '')
}
