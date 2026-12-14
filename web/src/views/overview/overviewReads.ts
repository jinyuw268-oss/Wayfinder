// 概览上出口表和网络检测共用同一次读取，避免同时打两次小路由器。
import { effectScope, onScopeDispose, type EffectScope } from 'vue'
import { api, type ConnectivityReport, type Group } from '@/api'
import { useResource, type Resource } from '@/composables/useResource'
import { useEvents } from '@/views/shared'

const CLOSE_DELAY_MS = 2000
const droppers: Array<() => void> = []

/** 测试里拆掉共用读取，下一回挂上时重新请求。页面上不要调用。 */
export function dropSharedSources(): void {
  for (const drop of droppers) drop()
}

function sharedSource<T>(factory: () => T): () => T {
  let current: { scope: EffectScope; value: T } | undefined
  let users = 0
  let closeTimer: ReturnType<typeof setTimeout> | undefined
  droppers.push(() => {
    if (closeTimer) clearTimeout(closeTimer)
    closeTimer = undefined
    current?.scope.stop()
    current = undefined
    users = 0
  })
  return () => {
    users++
    if (closeTimer) {
      clearTimeout(closeTimer)
      closeTimer = undefined
    }
    if (!current) {
      const scope = effectScope(true)
      current = { scope, value: scope.run(factory) as T }
    }
    onScopeDispose(() => {
      if (--users > 0) return
      closeTimer = setTimeout(() => {
        closeTimer = undefined
        current?.scope.stop()
        current = undefined
      }, CLOSE_DELAY_MS)
    })
    return current.value
  }
}

export const useSharedGroups = sharedSource(() => useResource((signal) => api.groupsList(signal)))

export interface ConnectivitySource {
  report: Resource<ConnectivityReport>
  recheck: () => void
}

export const useSharedConnectivity = sharedSource<ConnectivitySource>(() => {
  let forcePending = false
  const report = useResource(async (signal) => {
    const r = await api.connectivityCheck(forcePending ? { force: true } : {}, signal)
    forcePending = false
    return r
  })
  useEvents('kernel.state', () => void report.reload())
  return {
    report,
    recheck() {
      forcePending = true
      void report.reload()
    },
  }
})

export type GroupsResource = Resource<Group[]>
