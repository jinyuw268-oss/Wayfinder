// 订阅分享的换算与文案:按当前访问地址拼完整链接、识别是否经本机地址打开面板、输出格式的名称、分享内容摘要、过期时间与输入框之间的换算。
import {
  shareFormatValues,
  type ShareFormat,
  type ShareLinkInput,
  type ShareLinkView,
  type ShareSelection,
} from '@/api'
import { fromInputDateTime, isLoopbackHost, toInputDateTime } from '@/views/shared'

export { shareFormatValues }

/** 输出格式的名称与说明(取用方在链接上用 ?format= 选择)。 */
export const shareFormatMeta: Record<ShareFormat, { label: string; hint: string }> = {
  uri: { label: 'Base64 链接', hint: '这是 Base64 节点列表。多数客户端都能导入。' },
  clash: { label: 'YAML 配置', hint: 'YAML 格式的代理配置' },
  singbox: { label: 'JSON 出站', hint: '本内核使用的 JSON 出站列表' },
}

/** 按当前访问地址拼出完整的分享链接;不给 format 时不带 ?format=(由后端按缺省格式输出)。 */
export function shareUrl(path: string, format?: ShareFormat): string {
  const url = new URL(path, location.origin)
  if (format) url.searchParams.set('format', format)
  return url.toString()
}

/**
 * 经本机回环地址(localhost、127.0.0.1、::1)打开面板时返回这个主机名,否则为 undefined。
 * 分享链接按当前访问地址拼出,这时链接里的地址其他设备用不了。
 */
export function loopbackPageHost(host: string = location.hostname): string | undefined {
  return isLoopbackHost(host) ? host : undefined
}

/** 按现有分享生成修改请求,只覆盖 patch 里的字段。 */
export function inputOf(v: ShareLinkView, patch: Partial<ShareLinkInput> = {}): ShareLinkInput {
  return { name: v.name, enabled: v.enabled, selection: v.selection, expireAt: v.expireAt, ...patch }
}

/** 分享内容的一句话摘要:全部节点 / 订阅名 + 另选几个节点。 */
export function selectionSummary(s: ShareSelection, subName: (id: string) => string | undefined): string {
  if (s.all) return '全部节点'
  const parts: string[] = []
  const subs = s.subscriptionIds ?? []
  if (subs.length) parts.push(`订阅 ${subs.map((id) => subName(id) ?? '已删除的订阅').join('、')}`)
  const nodes = s.nodeIds?.length ?? 0
  if (nodes) parts.push(`另选 ${nodes} 个节点`)
  return parts.join(' + ') || '没有选择内容'
}

/** ISO 时间 → datetime-local 输入框的值(显示时区,即界面上其余时间用的时区,精确到分钟);空或无效为空串。 */
export function toLocalInput(iso: string | undefined): string {
  return toInputDateTime(iso)
}

/** datetime-local 输入框的值(按显示时区理解)→ ISO 时间;空或无效为 undefined。 */
export function fromLocalInput(v: string): string | undefined {
  return v ? fromInputDateTime(v)?.toISOString() : undefined
}
