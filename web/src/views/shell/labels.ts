// 侧栏与概览共用的取法与文字:内存主读数的取法、读不到时的简短原因。内存口径的名称用 styles/semantic.ts 的 memSource。
import type { MemSample, MemSource } from '@/api'
import { errorCode } from '@/styles/semantic'
import type { Reason } from './runtime'

/** 内存的主读数:有 RSS 用 RSS,拿不到时用 inuse。 */
export function memoryFigure(m: MemSample): { bytes: number; source: MemSource } {
  return m.source === 'rss' && m.rssBytes !== undefined
    ? { bytes: m.rssBytes, source: 'rss' }
    : { bytes: m.inuseBytes, source: 'inuse' }
}

/** 侧栏里的简短原因:后端原因够短就直接用,否则用错误码的概括(如「内核没有响应」)。 */
export function shortReason(r: Reason, maxChars = 8): string {
  const msg = r.message.trim().replace(/[\u3002.!\uFF01;\uFF1B,\uFF0C]+$/, '')
  if (msg && [...msg].length <= maxChars) return msg
  return errorCode[r.code] ?? '读取失败'
}
