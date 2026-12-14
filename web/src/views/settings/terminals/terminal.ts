// 终端分流的小工具:动作标签色调、识别条件字段与规范写法。
// 动作的名称、色调与说明,以及终端信息来源的名称,用 styles/semantic.ts 的 terminalMode 与 lanClientSource。
import type { TerminalMatch, TerminalMode } from '@/api'
import { terminalMode } from '@/styles/semantic'

/** 动作标签的 wf-tag 色调类;中性色用 wf-tag 本身。 */
export function modeTagClass(mode: TerminalMode): string {
  const tone = terminalMode[mode].tone
  return tone === 'neutral' ? '' : `wf-tag--${tone}`
}

/** 识别条件的三组字段。 */
export const matchFields = [
  { key: 'ips', label: 'IP / 网段' },
  { key: 'macs', label: 'MAC' },
  { key: 'names', label: '主机名' },
] as const

/** 去掉空列表、按固定字段顺序的识别条件。 */
export function normalizeTerminalMatch(m: TerminalMatch): TerminalMatch {
  const out: TerminalMatch = {}
  for (const f of matchFields) {
    const v = m[f.key]
    if (v?.length) out[f.key] = [...v]
  }
  return out
}

/** 「为它新建策略」时预填的内容。 */
export interface PolicyPrefill {
  name?: string
  ips?: string[]
  macs?: string[]
  /** 对话框顶部的说明,如按哪个终端预填。 */
  note?: string
}
