import { evidenceUtc, type CheckReport, type DisplayObservation, type Observation, type Source } from './viewModel'

export interface RoundDetailFact {
  label: string
  text: string
  tone: 'neutral' | 'missing' | 'warning'
}

const fieldStatus = new Set(['observed', 'passed', 'failed'])

function readCurrent(
  report: CheckReport | undefined,
  id: string,
  source: Source,
  now: number,
): Observation | undefined {
  if (!report || report.environment !== 'field' || !Number.isFinite(now)) return
  const rows = report.observations.filter((row) => row.id === id)
  const [row] = rows
  const start = evidenceUtc(report.startedAt)
  const end = evidenceUtc(report.completedAt)
  const seen = evidenceUtc(row?.observedAt)
  if (
    rows.length !== 1 ||
    !row ||
    row.source !== source ||
    ![start, end, seen].every(Number.isFinite) ||
    end < start ||
    end > now ||
    seen < start ||
    seen > end ||
    now - seen >= 120_000
  )
    return
  return row
}

function fieldAddress(row: Observation | undefined): string | undefined {
  if (
    !row ||
    !fieldStatus.has(row.status) ||
    typeof row.observed !== 'string' ||
    !/^(?:0|[1-9]\d{0,2})(?:\.(?:0|[1-9]\d{0,2})){3}$/.test(row.observed)
  )
    return
  // Already parsed reports are the input. This keeps direct model consumers defensive too.
  const parts = row.observed.split('.').map(Number)
  const [a = 0, b = 0, c = 0] = parts
  if (
    parts.some((n) => n > 255) ||
    [0, 10, 127].includes(a) ||
    a >= 224 ||
    (a === 100 && b >= 64 && b <= 127) ||
    (a === 169 && b === 254) ||
    (a === 172 && b >= 16 && b <= 31) ||
    (a === 192 && (b === 168 || (b === 0 && (c === 0 || c === 2)))) ||
    (a === 198 && (b === 18 || b === 19 || (b === 51 && c === 100))) ||
    (a === 203 && b === 0 && c === 113)
  )
    return
  return row.observed
}

// Call only after matching the reports to the active run. Return text, never
// addresses or derived identifiers. These comparisons do not set a verdict.
export function protectedExitFacts(
  gateway: CheckReport | undefined,
  terminal: CheckReport | undefined,
  now: number,
  synthetic: boolean,
): RoundDetailFact[] {
  const expected = fieldAddress(readCurrent(gateway, 'gateway.egress.expected_ipv4', 'configuration', now))
  const describe = (label: string, role: 'gateway' | 'terminal', transport: 'https' | 'udp'): RoundDetailFact => {
    if (synthetic) return { label, text: '合成样例，不计现场验收', tone: 'missing' }
    const report = role === 'gateway' ? gateway : terminal
    if (role === 'terminal' && !report) return { label, text: '缺有效终端关联', tone: 'missing' }
    const row = readCurrent(
      report,
      role + '.egress.' + transport + '_ipv4',
      role === 'gateway' ? 'gateway_measured' : 'terminal_measured',
      now,
    )
    const address = fieldAddress(row)
    if (!address) {
      if (row?.reason === 'timeout') return { label, text: '超时，未核实', tone: 'missing' }
      if (row?.status === 'failed') return { label, text: '异常，缺少可比较证据', tone: 'warning' }
      return { label, text: '缺本轮观测', tone: 'missing' }
    }
    if (!expected)
      return row?.status === 'failed'
        ? { label, text: '已记录异常，缺同轮预期', tone: 'warning' }
        : { label, text: '缺同轮预期', tone: 'missing' }
    if (address !== expected) return { label, text: '与预期不符', tone: 'warning' }
    if (row?.status === 'failed') return { label, text: '观测状态冲突，未核实', tone: 'warning' }
    return { label, text: '与预期相符', tone: 'neutral' }
  }
  return [
    describe('网关 TCP', 'gateway', 'https'),
    describe('网关 UDP', 'gateway', 'udp'),
    describe('终端 TCP', 'terminal', 'https'),
    describe('终端 UDP', 'terminal', 'udp'),
  ]
}

// Called only by the protected presentation after a server-confirmed same-round
// association. Report presence, not the address or an independent pass.
export function protectedTerminalDNSAFact(report: CheckReport | undefined, now: number): RoundDetailFact | undefined {
  const row = readCurrent(report, 'terminal.dns.a_ipv4', 'terminal_measured', now)
  if (!fieldAddress(row) || row?.status !== 'observed') return
  return { label: '终端 A', text: '已记录，地址已遮盖', tone: 'neutral' }
}

export function ipv6RoundFacts(entries: readonly DisplayObservation[]): RoundDetailFact[] {
  return (['gateway', 'terminal'] as const).map((role) => {
    const prefix = role + (role === 'gateway' ? '.egress.' : '.network.')
    const source = role === 'gateway' ? 'gateway_measured' : 'terminal_measured'
    const label = (role === 'gateway' ? '网关' : '终端') + ' IPv6'
    const observation = (field: string) => entries.find((r) => r.id === prefix + 'ipv6_' + field && r.source === source)
    const reachable = observation('reachable'),
      noRoute = observation('no_route'),
      block = observation('block_observed')
    const has = (entry: DisplayObservation | undefined) =>
      !!entry && fieldStatus.has(entry.status) && entry.observed === true
    if (Number(has(reachable)) + Number(has(noRoute)) + Number(has(block)) > 1)
      return { label, text: '证据冲突', tone: 'warning' }
    if (has(reachable))
      return {
        label,
        text: has(observation('unexpected')) ? '可达，结果偏离预期' : '明确可达',
        tone: has(observation('unexpected')) ? 'warning' : 'neutral',
      }
    if (has(noRoute)) return { label, text: '记录为无路由', tone: 'neutral' }
    if (has(block)) return { label, text: '有明确阻断观察', tone: 'neutral' }
    if (reachable?.reason === 'timeout') return { label, text: '超时，不能当作阻断', tone: 'missing' }
    return { label, text: '未实测或证据不足', tone: 'missing' }
  })
}
