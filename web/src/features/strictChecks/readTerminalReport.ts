import { evidenceUtc } from './viewModel'
import type { CheckReport, Observation, Scalar, Source, State } from './viewModel'

const limit = 128 * 1024
const states = new Set<State>(['unverified', 'unknown', 'not_tested', 'observed'])
const reasons = new Set([
  'value_read',
  'probe_observed',
  'not_run',
  'access_denied',
  'unsupported',
  'timeout',
  'uncorrelated',
  'mismatch',
  'expired',
  'policy_absent',
  'rule_counters',
  'manual_entry',
  'external_report',
  'check_confirmed',
  'blocking_observed',
])
const fields = new Set(['id', 'source', 'status', 'reason', 'observedAt', 'observed', 'expected'])
const rootKeys = new Set([
  'format',
  'version',
  'runId',
  'targetId',
  'startedAt',
  'completedAt',
  'environment',
  'observations',
])
const has = (row: object, key: string) => Object.hasOwn(row, key)
const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value)
const proxyIds = [
  'system_enabled',
  'pac_configured',
  'winhttp_configured',
  'clash_running',
  'mihomo_running',
  'wintun_installed',
  'wintun_enabled',
  'wintun_in_use',
  'meta_tun_installed',
  'meta_tun_enabled',
  'meta_tun_in_use',
].map((field) => 'terminal.proxy.' + field)
const networkIds = [
  'gateway_matches',
  'dns_matches',
  'ipv6_address_present',
  'ipv6_default_route_present',
  'ipv6_reachable',
  'ipv6_no_route',
  'ipv6_block_observed',
].map((field) => 'terminal.network.' + field)
const boolIds = new Set([
  ...proxyIds,
  ...networkIds,
  'terminal.dns.fakeip',
  'terminal.dns.aaaa_observed',
  'terminal.system.location_enabled',
])
const v4Ids = new Set(['terminal.egress.https_ipv4', 'terminal.egress.udp_ipv4', 'terminal.dns.a_ipv4'])
const integerIds = new Map([
  ['terminal.system.utc_offset_minutes', [-840, 840]],
  ['terminal.system.clock_offset_ms', [-86_400_000, 86_400_000]],
  ['terminal.system.clock_uncertainty_ms', [0, 86_400_000]],
])
const stringIds = new Set([
  'terminal.system.timezone',
  'terminal.system.region',
  'terminal.system.language',
  'terminal.system.clock_reference',
])
const known = (key: string) => boolIds.has(key) || v4Ids.has(key) || integerIds.has(key) || stringIds.has(key)

function ipv4(s: string, synthetic: boolean): boolean {
  if (!/^(?:0|[1-9]\d{0,2})(?:\.(?:0|[1-9]\d{0,2})){3}$/.test(s)) return false
  const parts = s.split('.').map(Number)
  if (parts.some((part) => part > 255)) return false
  const [a = 0, b = 0, c = 0] = parts
  const documentation =
    (a === 192 && b === 0 && c === 2) || (a === 198 && b === 51 && c === 100) || (a === 203 && b === 0 && c === 113)
  if (synthetic) return documentation
  return (
    !documentation &&
    a !== 0 &&
    a !== 10 &&
    a !== 127 &&
    a < 224 &&
    !(a === 100 && b >= 64 && b <= 127) &&
    !(a === 169 && b === 254) &&
    !(a === 172 && b >= 16 && b <= 31) &&
    !(a === 192 && b === 0 && c === 0) &&
    !(a === 192 && b === 168) &&
    !(a === 198 && (b === 18 || b === 19))
  )
}

function valueValid(id: string, value: unknown, synthetic: boolean): value is Scalar {
  if (boolIds.has(id)) return typeof value === 'boolean'
  if (v4Ids.has(id)) return typeof value === 'string' && ipv4(value, synthetic)
  const bounds = integerIds.get(id)
  if (bounds) {
    const [low = 0, high = 0] = bounds
    return typeof value === 'number' && Number.isInteger(value) && value >= low && value <= high
  }
  if (typeof value !== 'string' || value.length > 96) return false
  if (id === 'terminal.system.clock_reference')
    return /^(system_clock|windows_time|local_fallback|ntp_unspecified)$/.test(value)
  if (id === 'terminal.system.timezone') return /^[a-zA-Z0-9][a-zA-Z0-9/_+ .-]*$/.test(value)
  if (id === 'terminal.system.region') return /^(?:[A-Z]{2}|\d{3})$/.test(value)
  return id === 'terminal.system.language' && /^[a-zA-Z]{2,8}(?:-[a-zA-Z0-9]{1,8}){0,6}$/.test(value)
}

function strictShape(body: string): boolean {
  const tokens = [...body.matchAll(/"(?:\\.|[^"\\])*"|[{}[\]:,]/gs)]
  const seen: Set<string>[] = []
  for (let i = 0; i < tokens.length; i++) {
    const token = tokens[i]?.[0]
    if (token === '{') seen.push(new Set<string>())
    else if (token === '}') seen.pop()
    else if (token?.startsWith('"') && tokens[i + 1]?.[0] === ':') {
      const key = JSON.parse(token) as string
      const matching = seen.at(-1)
      if (!matching || matching.has(key)) return false
      matching.add(key)
    }
  }
  return true
}
function validRowShape(entry: Observation): boolean {
  const measured =
    entry.id.startsWith('terminal.egress.') ||
    entry.id.startsWith('terminal.dns.') ||
    /^terminal\.network\.ipv6_(reachable|no_route|block_observed)$/.test(entry.id) ||
    entry.id === 'terminal.system.clock_offset_ms' ||
    entry.id === 'terminal.system.clock_uncertainty_ms'
  if (entry.source !== (measured ? 'terminal_measured' : 'configuration') || has(entry, 'expected')) return false
  const value = has(entry, 'observed')
  switch (entry.status) {
    case 'observed':
      return (
        value &&
        (measured
          ? ['probe_observed', 'blocking_observed', 'rule_counters']
          : ['value_read', 'rule_counters']
        ).includes(entry.reason)
      )
    case 'not_tested':
      return !value && entry.reason === 'not_run'
    case 'unknown':
      return !value && ['access_denied', 'unsupported', 'uncorrelated'].includes(entry.reason)
    case 'unverified':
      return !value && ['timeout', 'uncorrelated', 'expired'].includes(entry.reason)
    default:
      return false
  }
}
function bad(): never {
  // Never echo raw bytes, file names or parser exception fragments.
  throw new Error('无法读取 Windows 检测 JSON。请核对文件格式和检测项目。')
}

export async function readTerminalReport(file: Pick<File, 'size' | 'arrayBuffer'>): Promise<CheckReport> {
  if (file.size < 2 || file.size > limit) throw new Error('请选择 Windows 检测 JSON。文件不能超过 128 KiB。')
  let input: unknown
  try {
    const bytes = await file.arrayBuffer()
    if (bytes.byteLength !== file.size || bytes.byteLength > limit) return bad()
    const body = new TextDecoder('utf-8', { fatal: true }).decode(bytes)
    input = JSON.parse(body) as unknown
    if (!strictShape(body)) return bad()
  } catch {
    return bad()
  }
  if (
    !isRecord(input) ||
    Object.keys(input).some((key) => !rootKeys.has(key)) ||
    input.format !== 'wayfinder-strict-check' ||
    input.version !== 1 ||
    typeof input.runId !== 'string' ||
    !/^[A-Za-z0-9_-]{32}$/.test(input.runId) ||
    typeof input.targetId !== 'string' ||
    !/^[a-f0-9]{32}$/.test(input.targetId) ||
    typeof input.startedAt !== 'string' ||
    typeof input.completedAt !== 'string' ||
    (input.environment !== 'synthetic' && input.environment !== 'field') ||
    !Array.isArray(input.observations) ||
    input.observations.length > 128
  )
    return bad()
  const start = evidenceUtc(input.startedAt)
  const end = evidenceUtc(input.completedAt)
  if (!Number.isFinite(start) || !Number.isFinite(end) || start > end || end - start > 120_000) return bad()
  const ids = new Set<string>()
  const observations: Observation[] = []
  for (const row of input.observations as unknown[]) {
    if (
      !isRecord(row) ||
      Object.keys(row).some((key) => !fields.has(key)) ||
      typeof row.id !== 'string' ||
      !known(row.id) ||
      ids.has(row.id) ||
      typeof row.status !== 'string' ||
      !states.has(row.status as State) ||
      (row.source !== 'terminal_measured' && row.source !== 'configuration') ||
      typeof row.reason !== 'string' ||
      !reasons.has(row.reason) ||
      typeof row.observedAt !== 'string'
    )
      return bad()
    const ms = evidenceUtc(row.observedAt)
    if (!Number.isFinite(ms) || ms < start || ms > end) return bad()
    const entry: Observation = {
      id: row.id,
      source: row.source satisfies Source,
      status: row.status as State,
      reason: row.reason,
      observedAt: row.observedAt,
    }
    for (const k of ['observed', 'expected'] as const) {
      if (!has(row, k)) continue
      const value = row[k]
      if (!valueValid(row.id, value, input.environment === 'synthetic')) return bad()
      entry[k] = value
    }
    if (!validRowShape(entry)) return bad()
    ids.add(row.id)
    observations.push(entry)
  }
  return {
    format: 'wayfinder-strict-check',
    version: 1,
    runId: input.runId,
    targetId: input.targetId,
    startedAt: input.startedAt,
    completedAt: input.completedAt,
    environment: input.environment,
    observations,
  }
}
