// 会话状态(契约文件:改动需同步 contracts.lock)。路由守卫与登录 / 设密页面共用。
import { shallowRef } from 'vue'
import { authState } from '@/api/generated/endpoints'
import type { AuthState } from '@/api/generated/types'
import type { ApiError } from '@/api/http'
import { toApiError } from './useResource'

const state = shallowRef<AuthState>()
const error = shallowRef<ApiError>()
const expired = shallowRef(false)
let pending: Promise<AuthState | undefined> | undefined

/** 重新读取鉴权状态;读不到时返回 undefined 并在 error 里给出原因(不假定已登录或未登录)。 */
export function refreshSession(): Promise<AuthState | undefined> {
  if (pending) return pending
  const read = authState()
    .then((s) => {
      if (pending !== read) return undefined
      state.value = s
      if (s.authenticated) expired.value = false
      error.value = undefined
      return s
    })
    .catch((err: unknown) => {
      if (pending === read) error.value = toApiError(err)
      return undefined
    })
    .finally(() => {
      if (pending === read) pending = undefined
    })
  pending = read
  return read
}

/** 有缓存用缓存,否则读取。 */
export async function ensureSession(): Promise<AuthState | undefined> {
  return state.value ?? (await refreshSession())
}

/** 本地标记为未登录(收到 401 时)。 */
export function markSessionExpired() {
  // 触发失效之前已发出的状态查询不能再恢复旧页面。
  pending = undefined
  expired.value = true
  if (state.value) state.value = { ...state.value, authenticated: false }
}

export function useSession() {
  return { state, error, expired, refresh: refreshSession }
}
