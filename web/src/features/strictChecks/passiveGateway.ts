import { ApiError, MAX_RETRY_AFTER_MS, request } from '@/api/http'
import { retryAfterSec } from '@/views/shared/action'
import { evidenceUtc } from './viewModel'

export interface PassiveGatewaySnapshot {
  version: 1
  sampledAt: string
  guardRecorded: boolean
  admission: 'lease_recorded' | 'not_recorded'
  network: 'not_tested'
  localProtection?: {
    state: 'blocked' | 'paused'
    firewall: boolean | null
    boot: boolean | null
    confirmed: boolean
  }
}

function parseGatewaySnapshot(v: unknown): PassiveGatewaySnapshot {
  if (v === null || typeof v !== 'object' || Array.isArray(v)) {
    throw new Error('invalid gateway snapshot')
  }
  const s = v as Partial<PassiveGatewaySnapshot>
  const local = s.localProtection
  if (
    Object.keys(v).length !== (local === undefined ? 5 : 6) ||
    s.version !== 1 ||
    s.network !== 'not_tested' ||
    typeof s.sampledAt !== 'string' ||
    !Number.isFinite(evidenceUtc(s.sampledAt)) ||
    typeof s.guardRecorded !== 'boolean' ||
    (s.admission !== 'not_recorded' && (s.admission !== 'lease_recorded' || !s.guardRecorded))
  ) {
    throw new Error('invalid gateway snapshot')
  }
  if (
    local !== undefined &&
    (local === null ||
      typeof local !== 'object' ||
      Array.isArray(local) ||
      Object.keys(local).length !== 4 ||
      s.admission !== 'not_recorded' ||
      (local.state !== 'blocked' && local.state !== 'paused') ||
      (local.firewall !== null && typeof local.firewall !== 'boolean') ||
      (local.boot !== null && typeof local.boot !== 'boolean') ||
      typeof local.confirmed !== 'boolean')
  )
    throw new Error('invalid local protection')
  return {
    version: 1,
    sampledAt: s.sampledAt,
    guardRecorded: s.guardRecorded,
    admission: s.admission,
    network: 'not_tested',
    ...(local && { localProtection: local }),
  }
}

// 仅用于用户点读的只读快照。鉴权、格式、目标与不可用入口错误均需重新核对。
export function gatewayReadFailure(error: unknown): { message: string; waitMs?: number } {
  const invalid = { message: '快照格式未通过核对。当前设备无法读取。' }
  if (!(error instanceof ApiError)) return invalid
  const { status, code } = error
  if (status === 401 || code === 'unauthorized') return { message: '登录已失效。请重新登录。' }
  if (status === 403 || code === 'forbidden') return { message: '快照只允许在本机同源读取。' }
  if (status === 404) return { message: '快照未启用，或当前设备无法读取。' }
  if (status === 429) {
    // 快照接口限流时要求等一分钟。没有可用的响应头时也不能马上重发。
    const detail = (retryAfterSec(error) ?? 0) * 1000
    return {
      message: '网关快照请求过多。',
      waitMs: Math.min(MAX_RETRY_AFTER_MS, Math.max(error.retryAfterMs ?? 60_000, detail)),
    }
  }
  const waitMs = error.retryAfterMs ?? 0
  if (status === 0 && code === 'network') return { message: '暂时无法连接面板。', waitMs }
  if (status === 408 || status === 504 || (status === 0 && code === 'timeout')) {
    return { message: '读取网关快照超时。', waitMs }
  }
  if ([500, 502, 503].includes(status)) return { message: '快照服务暂不可用。', waitMs }
  return invalid
}

export async function readPassiveGateway(device: string, signal: AbortSignal): Promise<PassiveGatewaySnapshot> {
  if (!/^[a-f0-9]{16}$/.test(device)) throw new Error('invalid target')
  return parseGatewaySnapshot(
    await request<unknown>('GET', '/strict-devices/' + device + '/checks/gateway', {
      signal,
      timeoutMs: 3000,
      redirect: 'error',
      expectedStatuses: [200],
    }),
  )
}
