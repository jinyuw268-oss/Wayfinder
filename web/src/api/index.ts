// 前端接口入口(契约文件:改动需同步 contracts.lock)。视图一律从这里取类型与调用函数:
//   import { api, type SubscriptionView } from '@/api'
//   const list = await api.subscriptionsList()
export * as api from './generated/endpoints'
export { endpoints, type EndpointId } from './generated/endpoints'
export * from './generated/types'
export { ApiError, onSessionExpired, type StreamHandle, type StreamHandlers } from './http'
