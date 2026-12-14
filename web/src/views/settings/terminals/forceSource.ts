// 内核没有「强制进入」时，走代理或全部拒绝的终端策略可能在入口被直连放走。
import type { TerminalPolicy } from '@/api'

export function forceSourceActive(
  missing: boolean | undefined,
  policies: readonly Pick<TerminalPolicy, 'enabled' | 'mode'>[] | undefined,
): boolean {
  if (missing !== true) return false
  return (policies ?? []).some((p) => p.enabled && (p.mode === 'exit' || p.mode === 'reject'))
}
