// 会话状态(契约文件:改动需同步 contracts.lock)。路由守卫与登录 / 设密页面共用。
import { shallowRef } from 'vue'
import { authState } from '@/api/generated/endpoints'
import type { AuthState } from '@/api/generated/types'
import type { ApiError } from '@/api/http'
import { toApiError } from './useResource'

const state = shallowRef<AuthState>()
const error = shallowRef<ApiError>()
let pending: Promise<AuthState | undefined> | undefined

/** 重新读取鉴权状态;读不到时返回 undefined 并在 error 里给出原因(不假定已登录或未登录)。 */
export function refreshSession(): Promise<AuthState | undefined> {
  pending ??= authState()
    .then((s) => {
      state.value = s
      error.value = undefined
      return s
    })
    .catch((err: unknown) => {
      error.value = toApiError(err)
      return undefined
    })
    .finally(() => {
      pending = undefined
    })
  return pending
}

/** 有缓存用缓存,否则读取。 */
export async function ensureSession(): Promise<AuthState | undefined> {
  return state.value ?? (await refreshSession())
}

/** 本地标记为未登录(收到 401 时)。 */
export function markSessionExpired() {
  if (state.value) state.value = { ...state.value, authenticated: false }
}

export function useSession() {
  return { state, error, refresh: refreshSession }
}
