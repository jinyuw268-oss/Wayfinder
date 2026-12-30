import type { CheckReport } from './viewModel'

// This is a comparison of inputs, never authentication of the terminal,
// evidence of failover, or a global "pass". No address leaves this function.
export function transportSummary(report: CheckReport | undefined, now: number): string | undefined {
  if (!report) return
  if (report.environment === 'synthetic') return '合成样例；不计入现场出口验收。'
  const read = (id: string, source: string): string | undefined => {
    const match = report.observations.filter((row) => row.id === id)
    const [row] = match
    if (match.length !== 1 || !row) return
    const seen = Date.parse(row.observedAt)
    const started = Date.parse(report.startedAt)
    const ended = Date.parse(report.completedAt)
    if (
      row.source !== source ||
      !['observed', 'passed', 'failed'].includes(row.status) ||
      typeof row.observed !== 'string' ||
      !Number.isFinite(seen) ||
      !Number.isFinite(started) ||
      !Number.isFinite(ended) ||
      seen < started ||
      seen > ended ||
      ended > now ||
      now - seen >= 120_000
    )
      return
    return row.observed
  }
  const expected = read('gateway.egress.expected_ipv4', 'configuration')
  const describe = (transport: string) => {
    const address = read('gateway.egress.' + transport + '_ipv4', 'gateway_measured')
    if (!address) return '无本轮有效观测'
    if (!expected) return '已观测；无预先许可的期望值'
    return address === expected ? '与期望一致' : '与期望不符'
  }
  return '网关 TCP：' + describe('https') + '；UDP：' + describe('udp') + '。地址已遮盖；不能据此确认终端走向。'
}
