export const dimensions = [
  { id: 'terminal', label: '本机代理与虚拟网卡', owner: '终端', missing: '在目标电脑运行只读检测。' },
  { id: 'dns', label: 'DNS 与 Fake-IP', owner: '网络', missing: '复测终端 DNS 和网关 DoH。' },
  {
    id: 'egress',
    label: 'TCP/UDP 出口与 IPv6',
    owner: '网络',
    missing: '分别复测 TCP、UDP 和 IPv6。TCP 结果不能替代 UDP。',
  },
  {
    id: 'protection',
    label: '断线防泄漏与主备状态',
    owner: '网络',
    missing: '仅在隔离环境进行故障演练。日常检测不切换出口。',
  },
  {
    id: 'system',
    label: '遥测拦截与 Windows 系统状态',
    owner: '终端 / 网络',
    missing: '核对终端状态。对照网关配置和实测记录。',
  },
  { id: 'external', label: '第三方验收结果', owner: '只作记录', missing: '没有外部记录，不影响网络实测结果。' },
] as const

type DimensionId = (typeof dimensions)[number]['id']
export type Source = 'gateway_measured' | 'terminal_measured' | 'configuration' | 'external_import' | 'manual_record'
export type State = 'passed' | 'failed' | 'unverified' | 'not_applicable' | 'unknown' | 'not_tested' | 'observed'
export type Scalar = boolean | number | string

export interface Observation {
  id: string
  source: Source
  status: State
  observedAt: string
  reason: string
  observed?: Scalar
  expected?: Scalar
}

export interface CheckReport {
  format: 'wayfinder-strict-check'
  version: 1
  runId: string
  targetId: string
  startedAt: string
  completedAt: string
  environment: 'synthetic' | 'field'
  observations: Observation[]
}

export const statusText: Record<State, string> = {
  passed: '通过',
  failed: '异常',
  unverified: '未核实',
  not_applicable: '不适用',
  unknown: '未知',
  not_tested: '未实测',
  observed: '仅作记录',
}
export const sourceText: Record<Source, string> = {
  gateway_measured: '网关实测',
  terminal_measured: '终端实测',
  configuration: '配置读取',
  external_import: '外部导入',
  manual_record: '人工记录',
}

function category(id: string): DimensionId | undefined {
  if (/^terminal\.(proxy\.|network\.(?:gateway_matches|dns_matches)$)/.test(id)) return 'terminal'
  if (/^(terminal|gateway)\.dns\./.test(id)) return 'dns'
  if (/^(terminal|gateway)\.egress\.|^terminal\.network\.ipv6_/.test(id)) return 'egress'
  if (id.startsWith('gateway.protection.')) return 'protection'
  if (/^gateway\.telemetry\.|^terminal\.system\./.test(id)) return 'system'
  if (id.startsWith('external.')) return 'external'
}

export type DisplayObservation = Omit<Observation, 'status'> & { status: State; recordOrigin?: 'server' | 'page' }
export interface DisplayDimension {
  id: DimensionId
  label: string
  owner: string
  missing: string
  status: State
  entries: DisplayObservation[]
}
export interface Projection {
  rows: DisplayDimension[]
  disagreements: ('https' | 'udp')[]
  alignment:
    | 'unverified'
    | 'different_target_or_run'
    | 'different_window'
    | 'different_environment'
    | 'invalid_time'
    | 'expired'
    | 'no_terminal'
    | 'no_gateway'
    | 'no_evidence'
}

const CLOCK_TOLERANCE_MS = 5_000
const REPORT_LIFETIME_MS = 900_000
const GATEWAY_LIFETIME_MS = 30_000

export function evidenceUtc(value: unknown): number {
  if (typeof value !== 'string' || !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z$/.test(value)) return NaN
  const ms = Date.parse(value)
  return Number.isFinite(ms) && new Date(ms).toISOString().slice(0, 19) === value.slice(0, 19) ? ms : NaN
}

export function gatewayDisplayMs(sampledAt: string, now = Date.now()): number {
  const age = now - evidenceUtc(sampledAt)
  if (!Number.isFinite(age) || age < -CLOCK_TOLERANCE_MS || age >= GATEWAY_LIFETIME_MS) return 0
  return GATEWAY_LIFETIME_MS - Math.max(age, 0)
}

function reportTime(report: CheckReport, now: number): 'fresh' | 'expired' | 'invalid_time' {
  const start = evidenceUtc(report.startedAt)
  const end = evidenceUtc(report.completedAt)
  if (
    !Number.isFinite(start) ||
    !Number.isFinite(end) ||
    !Number.isFinite(now) ||
    start > end ||
    end - start > 120_000 ||
    now - end < -CLOCK_TOLERANCE_MS
  )
    return 'invalid_time'
  return now - end >= REPORT_LIFETIME_MS ? 'expired' : 'fresh'
}

export function projectReport(
  gateway?: CheckReport,
  terminal?: CheckReport,
  now = Date.now(),
  manual: Observation[] = [],
): Projection {
  const gatewayTime = gateway && reportTime(gateway, now)
  const terminalTime = terminal && reportTime(terminal, now)
  let alignment: Projection['alignment']
  if (gateway && terminal && (gateway.targetId !== terminal.targetId || gateway.runId !== terminal.runId))
    alignment = 'different_target_or_run'
  else if (gateway && terminal && gateway.environment !== terminal.environment) alignment = 'different_environment'
  else if (gatewayTime === 'invalid_time' || terminalTime === 'invalid_time') alignment = 'invalid_time'
  else if (gatewayTime === 'expired' || terminalTime === 'expired') alignment = 'expired'
  else if (!gateway && !terminal) alignment = 'no_evidence'
  else if (!gateway) alignment = 'no_gateway'
  else if (!terminal) alignment = 'no_terminal'
  else if (
    evidenceUtc(terminal.startedAt) < evidenceUtc(gateway.startedAt) ||
    evidenceUtc(terminal.completedAt) > evidenceUtc(gateway.completedAt)
  )
    alignment = 'different_window'
  else alignment = 'unverified'
  const rows: DisplayDimension[] = dimensions.map((row) => ({ ...row, status: 'unknown', entries: [] }))
  for (const [report, origin, age] of [
    [gateway, 'gateway', gatewayTime],
    [terminal, 'local', terminalTime],
  ] as const) {
    if (!report) continue
    for (const entry of report.observations) {
      if (
        (origin === 'gateway' && entry.id.startsWith('terminal.')) ||
        (origin === 'local' && !entry.id.startsWith('terminal.'))
      )
        continue
      const key = category(entry.id)
      const row = rows.find((section) => section.id === key)
      if (!row) continue
      let { status, reason } = entry
      if (entry.source === 'external_import' || entry.source === 'manual_record' || row.id === 'external') {
        status = 'observed'
      } else if (age !== 'fresh' && (status === 'observed' || status === 'passed' || status === 'failed')) {
        status = 'unverified'
        reason = age === 'expired' ? 'expired' : 'uncorrelated'
      } else if (status === 'passed' || status === 'failed') {
        // This unmounted panel has no server-verified binding and cannot assert pass.
        // A field-gateway error may still be shown as an anomaly, never as a pass.
        if (!(
          status === 'failed' &&
          report.environment === 'field' &&
          origin === 'gateway' &&
          entry.source === 'gateway_measured'
        ))
          status = 'unverified'
      } else if (origin === 'local' && entry.source === 'terminal_measured' && status === 'observed') {
        status = 'unverified'
      }
      row.entries.push({ ...entry, status, reason })
    }
  }
  const external = rows.find((row) => row.id === 'external')
  if (external) external.entries.push(...manual.map((entry) => ({ ...entry, status: 'observed' as const })))
  for (const row of rows) {
    const entries = row.entries
    if (entries.some((entry) => entry.status === 'failed')) row.status = 'failed'
    else if (row.id === 'external' && entries.length) row.status = 'observed'
    else if (entries.some((entry) => entry.status === 'unverified')) row.status = 'unverified'
    else if (entries.some((entry) => entry.status === 'not_tested')) row.status = 'not_tested'
    else if (entries.length && entries.every((entry) => entry.status === 'not_applicable')) {
      row.status = 'not_applicable'
    } else if (entries.some((entry) => entry.status === 'observed')) row.status = 'observed'
  }
  const disagreements: Projection['disagreements'] = []
  // A comparison is not an identity binding or a pass. Don't compare different
  // devices, times, synthetic-vs-field reports or absence with a measurement.
  if (alignment === 'unverified' && gateway && terminal && gateway.environment === terminal.environment) {
    for (const transport of ['https', 'udp'] as const) {
      const gw = gateway.observations.find(
        (row) =>
          row.id === 'gateway.egress.' + transport + '_ipv4' &&
          row.source === 'gateway_measured' &&
          (row.status === 'observed' || row.status === 'passed' || row.status === 'failed'),
      )
      const term = terminal.observations.find(
        (row) =>
          row.id === 'terminal.egress.' + transport + '_ipv4' &&
          row.source === 'terminal_measured' &&
          (row.status === 'observed' || row.status === 'unverified'),
      )
      if (typeof gw?.observed === 'string' && typeof term?.observed === 'string' && gw.observed !== term.observed) {
        disagreements.push(transport)
      }
    }
  }
  return { rows, alignment, disagreements }
}

// A version can have a recognized release label and a build number, but
// cannot contain an address-shaped sequence or a free-form suffix.
export function validToolVersion(value: string): boolean {
  return (
    value.length <= 40 &&
    /^v?[0-9]+(?:\.[0-9]+){0,4}(?:[-+](?:(?:alpha|beta|pre|rc|preview|build|dev|stable)(?:[.-]?[0-9]+)?|[0-9]+))?$/i.test(
      value,
    ) &&
    !/(?:^|\D)(?:[0-9]{1,3}\.){3}[0-9]{1,3}(?![0-9])/.test(value)
  )
}

function validToolField(id: string, value: string): boolean {
  switch (id) {
    case 'external.tool':
      return ['hgrguard', 'other_verified_tool'].includes(value)
    case 'external.mode':
      return ['gateway', 'redir_host', 'other'].includes(value)
    case 'external.version':
      return validToolVersion(value)
    default:
      return false
  }
}

const toolNumber = /^external\.(score|max_score|warnings|anomalies)$/

// Only closed form choices and validated tool metadata may leave the page.
export function validManualValue(entry: Observation): boolean {
  const value = entry.observed
  if (entry.source !== 'manual_record' || entry.status !== 'observed' || entry.reason !== 'manual_entry') return false
  if (typeof value === 'number') {
    return (
      Number.isInteger(value) &&
      value >= (entry.id === 'external.max_score' ? 1 : 0) &&
      value <= 99_999 &&
      toolNumber.test(entry.id)
    )
  }
  if (typeof value !== 'string') return false
  if (validToolField(entry.id, value)) return true
  switch (entry.id) {
    case 'external.platform_feedback':
      return ['notice', 'restriction', 'none_reported'].includes(value)
    case 'external.platform_source':
      return ['应用内通知', '平台站内信', '客服答复'].includes(value)
    case 'external.platform_date':
      return /^\d{4}-\d{2}-\d{2}$/.test(value) && entry.observedAt === value + 'T00:00:00Z'
    default:
      return (
        /^external\.manual_(dns|https|udp|ipv6|timezone|language|location|clock)$/.test(entry.id) &&
        ['人工核对 · 一致', '人工核对 · 有差异', '人工核对 · 无法确认'].includes(value)
      )
  }
}

function redactedValues(entry: DisplayObservation) {
  const { id, source, observed, expected } = entry
  if (id.startsWith('external.')) {
    if (entry.status !== 'observed' || (source !== 'manual_record' && source !== 'external_import')) return {}
    if (entry.recordOrigin === 'page') return validManualValue(entry) ? { observed } : {}
    if (typeof observed === 'string' && validToolField(id, observed)) return { observed }
    if (
      typeof observed === 'number' &&
      toolNumber.test(id) &&
      Number.isInteger(observed) &&
      observed >= 0 &&
      observed <= 1_000_000
    )
      return { observed }
    return {}
  }
  return {
    ...(typeof observed === 'boolean' || typeof observed === 'number' ? { observed } : {}),
    ...(typeof expected === 'boolean' || typeof expected === 'number' ? { expected } : {}),
  }
}

// Deliberately omit unique identifiers, arbitrary input strings and raw reports.
export function exportRedacted(projection: Projection): string {
  return JSON.stringify(
    {
      format: 'wayfinder-strict-check-redacted',
      version: 1,
      alignment: projection.alignment,
      disagreements: projection.disagreements,
      dimensions: projection.rows.map((row) => ({
        dimension: row.id,
        status: row.status,
        observations: row.entries.map((entry) => ({
          id: entry.id,
          source: entry.source,
          status: entry.status,
          observedAt: entry.observedAt,
          ...(row.id === 'external' &&
          entry.source === 'manual_record' &&
          (entry.recordOrigin === 'server' || entry.recordOrigin === 'page')
            ? { recordOrigin: entry.recordOrigin }
            : {}),
          ...redactedValues(entry),
        })),
      })),
    },
    null,
    2,
  )
}
