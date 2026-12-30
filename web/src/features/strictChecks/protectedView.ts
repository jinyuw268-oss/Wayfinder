import { evidenceUtc, type CheckReport, type Observation, type Scalar, type Source } from './viewModel'

const clockTolerance = 5_000
const checkedLifetime = 15 * 60_000
const maxRun = 120_000
const nanosPerMs = 1_000_000n

function nanos(ms: number): bigint {
  return BigInt(Math.trunc(ms)) * nanosPerMs
}

export function exactUtc(value: string): bigint | undefined {
  const ms = evidenceUtc(value)
  if (!Number.isFinite(ms)) return undefined
  const subMs = value.slice(20, -1).padEnd(9, '0').slice(3)
  return nanos(ms) + BigInt(subMs)
}
export const devicePattern = /^[a-f0-9]{16}$/
const runPattern = /^[A-Za-z0-9_-]{32}$/
const targetPattern = /^[a-f0-9]{32}$/
const countID = /^gateway\.telemetry\.(?:configured|active|exception|verified_denied)_count$/
export const pairedID = /^gateway\.telemetry\.(rule_match|control_match)_(\d{3})$/

export interface ProtectedRun {
  runId: string
  targetId: string
  startedAt: string
  deadline: string
  environment: CheckReport['environment']
}

export interface ProtectedView {
  run: ProtectedRun
  state: 'pending' | 'completed' | 'cancelled'
  networkVerdict: 'passed' | 'failed' | 'unverified'
  terminalCorrelated: boolean
  gateway?: CheckReport
  terminal?: CheckReport
  external?: CheckReport
}

type RecordObject = Record<string, unknown>
type Profile = 'gateway' | 'terminal' | 'external'
type ValueRule = (value: unknown, synthetic: boolean) => value is Scalar
type Spec = { kind: ValueRule; source: Source; network: boolean }

function invalid(): never {
  throw new Error('检测响应与本次请求不一致，未采用任何证据。')
}

function isObject(value: unknown): value is RecordObject {
  return !!value && typeof value === 'object' && !Array.isArray(value)
}

function knownKeys(
  value: unknown,
  required: readonly string[],
  optional: readonly string[] = [],
): value is RecordObject {
  if (!isObject(value)) return false
  return (
    required.every((key) => Object.hasOwn(value, key)) &&
    Object.keys(value).every((key) => required.includes(key) || optional.includes(key))
  )
}

const bool: ValueRule = (v): v is boolean => typeof v === 'boolean'
const integer =
  (min: number, max: number): ValueRule =>
  (v): v is number =>
    typeof v === 'number' && Number.isInteger(v) && v >= min && v <= max
const oneOf =
  (...values: string[]): ValueRule =>
  (v): v is string =>
    typeof v === 'string' && values.includes(v)
const pattern =
  (re: RegExp, max: number): ValueRule =>
  (v): v is string =>
    typeof v === 'string' && v.length <= max && re.test(v)

const ipv4: ValueRule = (v, synthetic): v is string => {
  if (typeof v !== 'string' || !/^(?:0|[1-9]\d{0,2})(?:\.(?:0|[1-9]\d{0,2})){3}$/.test(v)) return false
  const parts = v.split('.').map(Number)
  if (parts.some((n) => n > 255)) return false
  const [a = 0, b = 0, c = 0] = parts
  const testRange =
    (a === 192 && b === 0 && c === 2) || (a === 198 && b === 51 && c === 100) || (a === 203 && b === 0 && c === 113)
  if (synthetic) return testRange
  return (
    !testRange &&
    ![0, 10, 127].includes(a) &&
    a < 224 &&
    !(a === 100 && b >= 64 && b <= 127) &&
    !(a === 169 && b === 254) &&
    !(a === 172 && b >= 16 && b <= 31) &&
    !(a === 192 && ((b === 0 && c === 0) || b === 168)) &&
    !(a === 198 && (b === 18 || b === 19))
  )
}

const specs = new Map<string, Spec>()
function add(prefix: string, source: Source, kind: ValueRule, network: boolean, fields: string) {
  for (const field of fields.split(' ')) specs.set(prefix + field, { kind, source, network })
}
add(
  'terminal.proxy.',
  'configuration',
  bool,
  false,
  'system_enabled pac_configured winhttp_configured clash_running mihomo_running wintun_installed wintun_enabled wintun_in_use meta_tun_installed meta_tun_enabled meta_tun_in_use',
)
add('terminal.network.', 'configuration', bool, true, 'gateway_matches dns_matches')
add('terminal.network.', 'configuration', bool, false, 'ipv6_address_present ipv6_default_route_present')
add('terminal.network.', 'terminal_measured', bool, true, 'ipv6_reachable ipv6_no_route ipv6_block_observed')
add('terminal.egress.', 'terminal_measured', ipv4, true, 'https_ipv4 udp_ipv4')
add('terminal.dns.', 'terminal_measured', ipv4, true, 'a_ipv4')
add('terminal.dns.', 'terminal_measured', bool, true, 'fakeip aaaa_observed')
add('terminal.system.', 'configuration', bool, false, 'location_enabled')
add(
  'terminal.system.',
  'configuration',
  pattern(/^[A-Za-z](?!.*(?:\.\.|\/\/|\/.*\/.*\/))[A-Za-z0-9_+ /.-]*$/, 96),
  false,
  'timezone',
)
add('terminal.system.', 'configuration', pattern(/^[A-Z]{2}$/, 2), false, 'region')
add('terminal.system.', 'configuration', pattern(/^[A-Za-z]{2,8}(?:-[A-Za-z0-9]{1,8}){0,5}$/, 48), false, 'language')
add(
  'terminal.system.',
  'configuration',
  oneOf('system_clock', 'windows_time', 'local_fallback', 'ntp_unspecified'),
  false,
  'clock_reference',
)
add('terminal.system.', 'configuration', integer(-840, 840), false, 'utc_offset_minutes')
add('terminal.system.', 'terminal_measured', integer(-86_400_000, 86_400_000), false, 'clock_offset_ms')
add('terminal.system.', 'terminal_measured', integer(0, 86_400_000), false, 'clock_uncertainty_ms')
add(
  'gateway.dns.',
  'gateway_measured',
  bool,
  true,
  'tcp53 udp53 fakeip doh_via_expected_path first_hop_approved cache_interference aaaa_observed',
)
add('gateway.dns.', 'gateway_measured', ipv4, true, 'a_ipv4')
add('gateway.egress.', 'configuration', ipv4, false, 'expected_ipv4')
add('gateway.egress.', 'gateway_measured', ipv4, true, 'https_ipv4 udp_ipv4')
add(
  'gateway.egress.',
  'gateway_measured',
  bool,
  true,
  'ipv6_reachable ipv6_unexpected ipv6_no_route ipv6_block_observed',
)
add('gateway.protection.', 'configuration', bool, false, 'firewall_active boot_block router_manually_confirmed')
add('gateway.protection.', 'gateway_measured', bool, true, 'router_fallback_blocked backup_verified dual_path_blocked')
add('gateway.protection.', 'configuration', integer(0, 86_400_000), false, 'drill_age_ms')
add('gateway.protection.', 'configuration', integer(0, 20_000), false, 'lease_remaining_ms')
add('gateway.protection.', 'configuration', integer(1, 65_535), false, 'active_port')
add('gateway.protection.', 'gateway_measured', integer(0, 86_400_000), false, 'outage_ms')
add('gateway.protection.', 'configuration', oneOf('single', 'primary', 'backup', 'switching', 'blocked'), false, 'mode')
add('gateway.protection.', 'configuration', oneOf('reality', 'hysteria2', 'other'), false, 'active_protocol')
add('gateway.telemetry.', 'configuration', integer(0, 4096), false, 'configured_count active_count exception_count')
add('gateway.telemetry.', 'gateway_measured', integer(0, 4096), false, 'verified_denied_count')
add('external.', 'manual_record', oneOf('hgrguard', 'other_verified_tool'), false, 'tool')
add(
  'external.',
  'manual_record',
  pattern(/^[vV]?[0-9]+(?:\.[0-9]+){0,4}(?:[-+][A-Za-z0-9][A-Za-z0-9.-]*)?$/, 40),
  false,
  'version',
)
add('external.', 'manual_record', oneOf('gateway', 'redir_host', 'other'), false, 'mode')
add('external.', 'manual_record', integer(0, 1_000_000), false, 'score max_score warnings anomalies')

function lookup(id: string): Spec | undefined {
  const rule = pairedID.exec(id)
  const index = Number(rule?.[2])
  if (index >= 1 && index <= 256) return { kind: bool, source: 'gateway_measured', network: true }
  return specs.get(id)
}

function validateRow(
  row: RecordObject,
  id: string,
  spec: Spec,
  profile: Profile,
  synthetic: boolean,
): Observation['status'] {
  if (row.source !== spec.source) return invalid()
  const hasValue = Object.hasOwn(row, 'observed')
  if (
    (hasValue && !spec.kind(row.observed, synthetic)) ||
    (Object.hasOwn(row, 'expected') && (profile !== 'gateway' || !spec.network || !spec.kind(row.expected, synthetic)))
  )
    return invalid()
  switch (row.status) {
    case 'observed':
      if (
        hasValue &&
        ((spec.source === 'configuration' && (row.reason === 'value_read' || row.reason === 'rule_counters')) ||
          ((spec.source === 'terminal_measured' || spec.source === 'gateway_measured') &&
            (row.reason === 'probe_observed' ||
              row.reason === 'blocking_observed' ||
              row.reason === 'rule_counters')) ||
          (profile === 'external' && row.reason === 'manual_entry'))
      )
        return row.status
      break
    case 'passed':
    case 'failed':
      if (
        profile === 'gateway' &&
        pairedID.test(id) &&
        hasValue &&
        (row.status === 'passed'
          ? row.reason === 'prior_confirmed' && row.observed === true
          : row.reason === 'prior_mismatch' && row.observed === false)
      )
        return row.status
      if (
        profile === 'gateway' &&
        spec.source === 'gateway_measured' &&
        spec.network &&
        hasValue &&
        (row.status === 'failed'
          ? row.reason === 'mismatch'
          : row.reason === 'check_confirmed' || row.reason === 'blocking_observed')
      )
        return row.status
      break
    case 'not_tested':
      if (!hasValue && row.reason === 'not_run') return row.status
      break
    case 'unknown':
      if (
        !hasValue &&
        (row.reason === 'access_denied' || row.reason === 'unsupported' || row.reason === 'uncorrelated')
      )
        return row.status
      break
    case 'unverified':
      if (!hasValue && profile === 'gateway' && pairedID.test(id) && row.reason === 'no_receipt') return row.status
      if (!hasValue && (row.reason === 'timeout' || row.reason === 'uncorrelated' || row.reason === 'expired'))
        return row.status
      break
    case 'not_applicable':
      if (!hasValue && profile === 'gateway' && row.reason === 'policy_not_applicable' && countID.test(id))
        return row.status
      if (
        !hasValue &&
        profile === 'gateway' &&
        row.reason === 'policy_absent' &&
        (countID.test(id) ||
          pairedID.test(id) ||
          id === 'gateway.protection.backup_verified' ||
          id === 'gateway.protection.dual_path_blocked')
      )
        return row.status
  }
  return invalid()
}

const runKeys = ['runId', 'targetId', 'startedAt', 'deadline', 'environment'] as const
function parseRun(value: unknown, now: number): ProtectedRun {
  if (
    !knownKeys(value, runKeys) ||
    typeof value.runId !== 'string' ||
    !runPattern.test(value.runId) ||
    typeof value.targetId !== 'string' ||
    !targetPattern.test(value.targetId) ||
    typeof value.startedAt !== 'string' ||
    typeof value.deadline !== 'string' ||
    (value.environment !== 'synthetic' && value.environment !== 'field')
  )
    return invalid()
  const start = exactUtc(value.startedAt)
  const end = exactUtc(value.deadline)
  if (!Number.isFinite(now) || start === undefined || end === undefined) return invalid()
  if (
    end <= start ||
    end - start > nanos(maxRun) ||
    start > nanos(now + clockTolerance) ||
    start < nanos(now - checkedLifetime - maxRun)
  )
    return invalid()
  return {
    runId: value.runId,
    targetId: value.targetId,
    startedAt: value.startedAt,
    deadline: value.deadline,
    environment: value.environment,
  }
}

function parseReport(value: unknown, run: ProtectedRun, profile: Profile, now: number): CheckReport {
  if (
    !knownKeys(value, [
      'format',
      'version',
      'runId',
      'targetId',
      'environment',
      'startedAt',
      'completedAt',
      'observations',
    ]) ||
    value.format !== 'wayfinder-strict-check' ||
    value.version !== 1 ||
    value.runId !== run.runId ||
    value.targetId !== run.targetId ||
    value.environment !== run.environment ||
    typeof value.startedAt !== 'string' ||
    typeof value.completedAt !== 'string' ||
    !Array.isArray(value.observations) ||
    value.observations.length > (profile === 'gateway' ? 128 + 4 + 2 * 256 : 128)
  )
    return invalid()
  const start = exactUtc(value.startedAt)
  const end = exactUtc(value.completedAt)
  const runStart = exactUtc(run.startedAt)
  const runEnd = exactUtc(run.deadline)
  if (
    start === undefined ||
    end === undefined ||
    runStart === undefined ||
    runEnd === undefined ||
    end < start ||
    start < runStart ||
    end > runEnd ||
    end > nanos(now + clockTolerance) ||
    (profile === 'gateway' && start !== runStart)
  )
    return invalid()
  let ordinaryRows = 0
  const ids = new Set<string>()
  const observations: Observation[] = []
  for (const row of value.observations as unknown[]) {
    if (
      !knownKeys(row, ['id', 'source', 'status', 'reason', 'observedAt'], ['observed', 'expected']) ||
      typeof row.id !== 'string' ||
      !row.id.startsWith(profile + '.') ||
      ids.has(row.id) ||
      typeof row.reason !== 'string' ||
      typeof row.observedAt !== 'string'
    )
      return invalid()
    if (!row.id.startsWith('gateway.telemetry.') && ++ordinaryRows > 128) return invalid()
    const spec = lookup(row.id)
    const observedAt = exactUtc(row.observedAt)
    if (!spec || observedAt === undefined || observedAt < start || observedAt > end) return invalid()
    const status = validateRow(row, row.id, spec, profile, run.environment === 'synthetic')
    const entry: Observation = {
      id: row.id,
      source: spec.source,
      status,
      reason: row.reason,
      observedAt: row.observedAt,
    }
    if (spec.kind(row.observed, run.environment === 'synthetic')) entry.observed = row.observed
    if (spec.kind(row.expected, run.environment === 'synthetic')) entry.expected = row.expected
    ids.add(row.id)
    observations.push(entry)
  }
  return {
    format: 'wayfinder-strict-check',
    version: 1,
    runId: run.runId,
    targetId: run.targetId,
    startedAt: value.startedAt,
    completedAt: value.completedAt,
    environment: run.environment,
    observations,
  }
}

export function parseProtectedView(value: unknown, now: number, pinned?: ProtectedRun, sentAt?: number): ProtectedView {
  if (!knownKeys(value, ['run', 'state', 'networkVerdict', 'terminalCorrelated'], ['gateway', 'terminal', 'external']))
    return invalid()
  const run = parseRun(value.run, now)
  const start = exactUtc(run.startedAt)
  if (
    start === undefined ||
    (pinned &&
      (run.runId !== pinned.runId ||
        run.targetId !== pinned.targetId ||
        run.environment !== pinned.environment ||
        start !== exactUtc(pinned.startedAt) ||
        exactUtc(run.deadline) !== exactUtc(pinned.deadline))) ||
    (sentAt !== undefined && (!Number.isFinite(sentAt) || start < nanos(sentAt - clockTolerance)))
  )
    return invalid()
  const { state, terminalCorrelated, networkVerdict } = value
  if (
    (state !== 'pending' && state !== 'completed' && state !== 'cancelled') ||
    (networkVerdict !== 'passed' && networkVerdict !== 'failed' && networkVerdict !== 'unverified') ||
    typeof terminalCorrelated !== 'boolean' ||
    (state !== 'completed' && (networkVerdict !== 'unverified' || terminalCorrelated)) ||
    (networkVerdict === 'passed' && (!terminalCorrelated || run.environment !== 'field'))
  )
    return invalid()
  const view: ProtectedView = { run, state, terminalCorrelated, networkVerdict }
  for (const profile of ['gateway', 'terminal', 'external'] as const) {
    if (Object.hasOwn(value, profile)) view[profile] = parseReport(value[profile], run, profile, now)
  }
  if ((state === 'completed' && !view.gateway) || (state !== 'completed' && view.gateway)) return invalid()
  // Both reports have already been checked against the original run window.
  // A terminal handoff can finish after the gateway's initial measurement.
  if (terminalCorrelated && (!view.gateway || !view.terminal)) return invalid()
  if (networkVerdict === 'passed' && (!view.gateway?.observations.length || !view.terminal?.observations.length))
    return invalid()
  return view
}

export function protectedViewExpiresAt(view: ProtectedView): number {
  return view.state === 'completed' && view.gateway
    ? evidenceUtc(view.gateway.completedAt) + checkedLifetime
    : evidenceUtc(view.run.deadline)
}
