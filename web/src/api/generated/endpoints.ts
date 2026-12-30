// 本文件由 tools/apigen 生成，请勿手改（go run ./tools/apigen）。
// 契约文件：改动需同步 contracts.lock。
/* eslint-disable */
import { request, openStream, type StreamHandle, type StreamHandlers } from '../http'
import type * as T from './types'

export type Access = 'public' | 'protected'
export interface EndpointMeta {
  method: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'
  path: string
  absolute: boolean
  access: Access
  stream: boolean
  summary: string
}

/** 接口清单（与后端 apiregistry 一致）。 */
export const endpoints = {
  health: { method: 'GET', path: '/health', absolute: false, access: 'public', stream: false, summary: "健康检查" },
  meta: { method: 'GET', path: '/meta', absolute: false, access: 'protected', stream: false, summary: "面板构建信息与生效时区" },
  eventsStream: { method: 'GET', path: '/ws/events', absolute: false, access: 'protected', stream: true, summary: "事件流" },
  authState: { method: 'GET', path: '/auth/state', absolute: false, access: 'public', stream: false, summary: "鉴权状态" },
  authSetup: { method: 'POST', path: '/auth/setup', absolute: false, access: 'public', stream: false, summary: "首次设置访问密码（成功即登录）" },
  authLogin: { method: 'POST', path: '/auth/login', absolute: false, access: 'public', stream: false, summary: "登录" },
  authLogout: { method: 'POST', path: '/auth/logout', absolute: false, access: 'protected', stream: false, summary: "退出登录" },
  authChangePassword: { method: 'PUT', path: '/auth/password', absolute: false, access: 'protected', stream: false, summary: "修改访问密码" },
  panelSettingsGet: { method: 'GET', path: '/settings/panel', absolute: false, access: 'protected', stream: false, summary: "读取面板设置" },
  panelSettingsPut: { method: 'PUT', path: '/settings/panel', absolute: false, access: 'protected', stream: false, summary: "保存面板设置" },
  backupExport: { method: 'POST', path: '/backup/export', absolute: false, access: 'protected', stream: false, summary: "导出备份" },
  backupImport: { method: 'POST', path: '/backup/import', absolute: false, access: 'protected', stream: false, summary: "恢复备份" },
  diagnosticsExport: { method: 'GET', path: '/diagnostics', absolute: false, access: 'protected', stream: false, summary: "导出诊断信息（已去敏）" },
  shareLinksList: { method: 'GET', path: '/share-links', absolute: false, access: 'protected', stream: false, summary: "订阅分享列表" },
  shareLinksCreate: { method: 'POST', path: '/share-links', absolute: false, access: 'protected', stream: false, summary: "新增订阅分享" },
  shareLinksUpdate: { method: 'PUT', path: '/share-links/{id}', absolute: false, access: 'protected', stream: false, summary: "修改订阅分享" },
  shareLinksDelete: { method: 'DELETE', path: '/share-links/{id}', absolute: false, access: 'protected', stream: false, summary: "删除订阅分享（链接随即失效）" },
  shareFetch: { method: 'GET', path: '/share/{token}', absolute: true, access: 'public', stream: false, summary: "取用订阅分享内容（令牌鉴权）" },
  sharedServersList: { method: 'GET', path: '/shared-servers', absolute: false, access: 'protected', stream: false, summary: "共享网络列表" },
  sharedServersCreate: { method: 'POST', path: '/shared-servers', absolute: false, access: 'protected', stream: false, summary: "新增共享网络" },
  sharedServersUpdate: { method: 'PUT', path: '/shared-servers/{id}', absolute: false, access: 'protected', stream: false, summary: "修改共享网络" },
  sharedServersDelete: { method: 'DELETE', path: '/shared-servers/{id}', absolute: false, access: 'protected', stream: false, summary: "删除共享网络" },
  kernelStatus: { method: 'GET', path: '/kernel/status', absolute: false, access: 'protected', stream: false, summary: "内核状态" },
  kernelStart: { method: 'POST', path: '/kernel/start', absolute: false, access: 'protected', stream: false, summary: "启动内核" },
  kernelStop: { method: 'POST', path: '/kernel/stop', absolute: false, access: 'protected', stream: false, summary: "停止内核（同时关闭开机自启）" },
  kernelRestart: { method: 'POST', path: '/kernel/restart', absolute: false, access: 'protected', stream: false, summary: "重启内核（按当前设置重新生成配置）" },
  kernelDeploy: { method: 'POST', path: '/kernel/deploy', absolute: false, access: 'protected', stream: false, summary: "部署：重新生成配置并应用，失败回退直连" },
  kernelAutostart: { method: 'PUT', path: '/kernel/autostart', absolute: false, access: 'protected', stream: false, summary: "开关开机自启" },
  kernelConflicts: { method: 'GET', path: '/kernel/conflicts', absolute: false, access: 'protected', stream: false, summary: "检测冲突的代理工具" },
  kernelSettingsGet: { method: 'GET', path: '/kernel/settings', absolute: false, access: 'protected', stream: false, summary: "读取内核设置（密钥已抹去）" },
  kernelSettingsPut: { method: 'PUT', path: '/kernel/settings', absolute: false, access: 'protected', stream: false, summary: "保存内核设置（密钥为占位值时保留原值）" },
  kernelConfig: { method: 'GET', path: '/kernel/config', absolute: false, access: 'protected', stream: false, summary: "当前设置生成的内核配置预览（已去敏）" },
  subscriptionsList: { method: 'GET', path: '/subscriptions', absolute: false, access: 'protected', stream: false, summary: "订阅列表" },
  subscriptionsCreate: { method: 'POST', path: '/subscriptions', absolute: false, access: 'protected', stream: false, summary: "新增订阅" },
  subscriptionsGet: { method: 'GET', path: '/subscriptions/{id}', absolute: false, access: 'protected', stream: false, summary: "读取订阅" },
  subscriptionsUpdate: { method: 'PUT', path: '/subscriptions/{id}', absolute: false, access: 'protected', stream: false, summary: "修改订阅（地址与内容为 null 时保留）" },
  subscriptionsDelete: { method: 'DELETE', path: '/subscriptions/{id}', absolute: false, access: 'protected', stream: false, summary: "删除订阅" },
  subscriptionsRefresh: { method: 'POST', path: '/subscriptions/{id}/refresh', absolute: false, access: 'protected', stream: false, summary: "刷新一条订阅" },
  subscriptionsRefreshAll: { method: 'POST', path: '/subscriptions/refresh', absolute: false, access: 'protected', stream: false, summary: "刷新全部启用的订阅" },
  subscriptionsReorder: { method: 'PUT', path: '/subscriptions/order', absolute: false, access: 'protected', stream: false, summary: "订阅排序" },
  subscriptionsImport: { method: 'POST', path: '/subscriptions/import', absolute: false, access: 'protected', stream: false, summary: "本地导入为内联订阅" },
  subscriptionNodes: { method: 'GET', path: '/subscriptions/{id}/nodes', absolute: false, access: 'protected', stream: false, summary: "订阅节点预览（有效 / 过滤 / 停用 / 不支持）" },
  nodesList: { method: 'GET', path: '/nodes', absolute: false, access: 'protected', stream: false, summary: "全部有效节点" },
  groupsList: { method: 'GET', path: '/groups', absolute: false, access: 'protected', stream: false, summary: "节点组配置列表" },
  groupsCreate: { method: 'POST', path: '/groups', absolute: false, access: 'protected', stream: false, summary: "新增节点组" },
  groupsUpdate: { method: 'PUT', path: '/groups/{id}', absolute: false, access: 'protected', stream: false, summary: "修改节点组" },
  groupsDelete: { method: 'DELETE', path: '/groups/{id}', absolute: false, access: 'protected', stream: false, summary: "删除节点组（仍被引用时 409）" },
  groupsReorder: { method: 'PUT', path: '/groups/order', absolute: false, access: 'protected', stream: false, summary: "节点组排序" },
  proxiesGet: { method: 'GET', path: '/proxies', absolute: false, access: 'protected', stream: false, summary: "代理页：组与节点的运行时视图" },
  proxiesSelect: { method: 'PUT', path: '/proxies/{id}/selection', absolute: false, access: 'protected', stream: false, summary: "手动选择组成员" },
  probesStart: { method: 'POST', path: '/probes', absolute: false, access: 'protected', stream: false, summary: "发起测速（202 受理，后台执行）" },
  probesQueue: { method: 'GET', path: '/probes', absolute: false, access: 'protected', stream: false, summary: "测速排队状态" },
  probeSettingsGet: { method: 'GET', path: '/probes/settings', absolute: false, access: 'protected', stream: false, summary: "读取测速设置" },
  probeSettingsPut: { method: 'PUT', path: '/probes/settings', absolute: false, access: 'protected', stream: false, summary: "保存测速设置" },
  connectivityCheck: { method: 'POST', path: '/probes/connectivity', absolute: false, access: 'protected', stream: false, summary: "网络检测（直连与代理各测一次，60 秒内复用结果）" },
  sitesCheck: { method: 'POST', path: '/probes/sites', absolute: false, access: 'protected', stream: false, summary: "常用网站检测（按分流推算出口，60 秒内复用结果）" },
  overview: { method: 'GET', path: '/overview', absolute: false, access: 'protected', stream: false, summary: "概览" },
  connectionsList: { method: 'GET', path: '/connections', absolute: false, access: 'protected', stream: false, summary: "连接表快照" },
  connectionsClose: { method: 'DELETE', path: '/connections/{id}', absolute: false, access: 'protected', stream: false, summary: "关闭一条连接" },
  connectionsCloseAll: { method: 'DELETE', path: '/connections', absolute: false, access: 'protected', stream: false, summary: "关闭全部连接" },
  logsRecent: { method: 'GET', path: '/logs', absolute: false, access: 'protected', stream: false, summary: "最近日志" },
  memoryGet: { method: 'GET', path: '/runtime/memory', absolute: false, access: 'protected', stream: false, summary: "内核内存（RSS 优先）" },
  trafficStream: { method: 'GET', path: '/ws/traffic', absolute: false, access: 'protected', stream: true, summary: "流量实时流（约每秒一条）" },
  memoryStream: { method: 'GET', path: '/ws/memory', absolute: false, access: 'protected', stream: true, summary: "内存实时流" },
  connectionsStream: { method: 'GET', path: '/ws/connections', absolute: false, access: 'protected', stream: true, summary: "连接表实时流（定时快照）" },
  logsStream: { method: 'GET', path: '/ws/logs', absolute: false, access: 'protected', stream: true, summary: "日志实时流" },
  routingGet: { method: 'GET', path: '/routing', absolute: false, access: 'protected', stream: false, summary: "读取目标分流设置" },
  routingPut: { method: 'PUT', path: '/routing', absolute: false, access: 'protected', stream: false, summary: "保存目标分流设置（整体替换）" },
  routingEntryPatch: { method: 'PATCH', path: '/routing/entries/{id}', absolute: false, access: 'protected', stream: false, summary: "修改单条分流条目的开关或出口" },
  routingReset: { method: 'POST', path: '/routing/reset', absolute: false, access: 'protected', stream: false, summary: "恢复默认分流" },
  ruleSetsList: { method: 'GET', path: '/rulesets', absolute: false, access: 'protected', stream: false, summary: "规则集状态" },
  ruleSetsUpdate: { method: 'POST', path: '/rulesets/update', absolute: false, access: 'protected', stream: false, summary: "更新规则集" },
  terminalsList: { method: 'GET', path: '/terminals', absolute: false, access: 'protected', stream: false, summary: "终端策略列表" },
  terminalsCreate: { method: 'POST', path: '/terminals', absolute: false, access: 'protected', stream: false, summary: "新增终端策略" },
  terminalsUpdate: { method: 'PUT', path: '/terminals/{id}', absolute: false, access: 'protected', stream: false, summary: "修改终端策略" },
  terminalsDelete: { method: 'DELETE', path: '/terminals/{id}', absolute: false, access: 'protected', stream: false, summary: "删除终端策略" },
  terminalsReorder: { method: 'PUT', path: '/terminals/order', absolute: false, access: 'protected', stream: false, summary: "终端策略排序（即优先级）" },
  lanClients: { method: 'GET', path: '/terminals/clients', absolute: false, access: 'protected', stream: false, summary: "局域网终端及其生效策略" },
  strictCheckScope: { method: 'GET', path: '/strict-devices/{id}/checks', absolute: false, access: 'protected', stream: false, summary: "读取本机检测前告知" },
  strictCheckStart: { method: 'POST', path: '/strict-devices/{id}/checks', absolute: false, access: 'protected', stream: false, summary: "发起一次固定目标检测" },
  strictCheckRead: { method: 'GET', path: '/strict-devices/{id}/checks/{run}', absolute: false, access: 'protected', stream: false, summary: "读取检测进度或本轮结果" },
  strictCheckCancel: { method: 'DELETE', path: '/strict-devices/{id}/checks/{run}', absolute: false, access: 'protected', stream: false, summary: "取消未完成检测" },
  strictDevicesList: { method: 'GET', path: '/strict-devices', absolute: false, access: 'protected', stream: false, summary: "严格设备与独立阻断状态" },
  strictDevicesCreate: { method: 'POST', path: '/strict-devices', absolute: false, access: 'protected', stream: false, summary: "添加严格设备，先装防火墙" },
  strictDevicesUpdate: { method: 'PUT', path: '/strict-devices/{id}', absolute: false, access: 'protected', stream: false, summary: "修改严格设备出口及校验" },
  strictDevicesAction: { method: 'POST', path: '/strict-devices/{id}/action', absolute: false, access: 'protected', stream: false, summary: "暂停、恢复、检测或确认解除保护" },
  strictDevicesConnections: { method: 'GET', path: '/strict-devices/{id}/connections', absolute: false, access: 'protected', stream: false, summary: "严格设备的独立内核连接" },
  chainsList: { method: 'GET', path: '/chains', absolute: false, access: 'protected', stream: false, summary: "链式代理列表" },
  chainsCreate: { method: 'POST', path: '/chains', absolute: false, access: 'protected', stream: false, summary: "新增链式代理" },
  chainsUpdate: { method: 'PUT', path: '/chains/{id}', absolute: false, access: 'protected', stream: false, summary: "修改链式代理" },
  chainsDelete: { method: 'DELETE', path: '/chains/{id}', absolute: false, access: 'protected', stream: false, summary: "删除链式代理（仍被引用时 409）" },
  chainTest: { method: 'POST', path: '/chains/{id}/test', absolute: false, access: 'protected', stream: false, summary: "单条链测速（延迟含一次拨号链路）" },
  dnsGet: { method: 'GET', path: '/dns', absolute: false, access: 'protected', stream: false, summary: "读取 DNS 设置" },
  dnsPut: { method: 'PUT', path: '/dns', absolute: false, access: 'protected', stream: false, summary: "保存 DNS 设置" },
  directAnswerClear: { method: 'POST', path: '/dns/direct-answer/clear', absolute: false, access: 'protected', stream: false, summary: "清空直连应答放行集并通知相关进程" },
  tproxyGet: { method: 'GET', path: '/tproxy', absolute: false, access: 'protected', stream: false, summary: "读取透明代理设置" },
  tproxyPut: { method: 'PUT', path: '/tproxy', absolute: false, access: 'protected', stream: false, summary: "保存透明代理设置" },
  rulesLookup: { method: 'POST', path: '/rules/lookup', absolute: false, access: 'protected', stream: false, summary: "推算域名 / IP / 关键字命中的规则与出口" },
  routeDiagnose: { method: 'POST', path: '/diagnose/route', absolute: false, access: 'protected', stream: false, summary: "真实路由诊断（面板自测 / 模拟终端 / 内核诊断）" },
} as const satisfies Record<string, EndpointMeta>

export type EndpointId = keyof typeof endpoints

/** 健康检查 */
export function health(signal?: AbortSignal): Promise<T.Health> {
  return request<T.Health>('GET', '/health', { signal })
}

/** 面板构建信息与生效时区 */
export function meta(signal?: AbortSignal): Promise<T.PanelMeta> {
  return request<T.PanelMeta>('GET', '/meta', { signal })
}

/** 事件流 */
export function eventsStream(handlers: StreamHandlers<T.PanelEvent>): StreamHandle {
  return openStream<T.PanelEvent>('/ws/events', handlers, undefined)
}

/** 鉴权状态 */
export function authState(signal?: AbortSignal): Promise<T.AuthState> {
  return request<T.AuthState>('GET', '/auth/state', { signal })
}

/** 首次设置访问密码（成功即登录） */
export function authSetup(body: T.PasswordSetup, signal?: AbortSignal): Promise<void> {
  return request<void>('POST', '/auth/setup', { body, signal })
}

/** 登录 */
export function authLogin(body: T.LoginRequest, signal?: AbortSignal): Promise<void> {
  return request<void>('POST', '/auth/login', { body, signal })
}

/** 退出登录 */
export function authLogout(signal?: AbortSignal): Promise<void> {
  return request<void>('POST', '/auth/logout', { signal })
}

/** 修改访问密码 */
export function authChangePassword(body: T.PasswordChange, signal?: AbortSignal): Promise<void> {
  return request<void>('PUT', '/auth/password', { body, signal })
}

/** 读取面板设置 */
export function panelSettingsGet(signal?: AbortSignal): Promise<T.PanelSettings> {
  return request<T.PanelSettings>('GET', '/settings/panel', { signal })
}

/** 保存面板设置 */
export function panelSettingsPut(body: T.PanelSettings, signal?: AbortSignal): Promise<T.PanelSettings> {
  return request<T.PanelSettings>('PUT', '/settings/panel', { body, signal })
}

/** 导出备份 */
export function backupExport(body: T.BackupExportRequest, signal?: AbortSignal): Promise<T.BackupFile> {
  return request<T.BackupFile>('POST', '/backup/export', { body, signal })
}

/** 恢复备份 */
export function backupImport(body: T.BackupImportRequest, signal?: AbortSignal): Promise<T.BackupImportResult> {
  return request<T.BackupImportResult>('POST', '/backup/import', { body, signal })
}

/** 导出诊断信息（已去敏） */
export function diagnosticsExport(signal?: AbortSignal): Promise<T.DiagnosticsBundle> {
  return request<T.DiagnosticsBundle>('GET', '/diagnostics', { signal })
}

/** 订阅分享列表 */
export function shareLinksList(signal?: AbortSignal): Promise<T.ShareLinkView[]> {
  return request<T.ShareLinkView[]>('GET', '/share-links', { signal })
}

/** 新增订阅分享 */
export function shareLinksCreate(body: T.ShareLinkInput, signal?: AbortSignal): Promise<T.ShareLinkView> {
  return request<T.ShareLinkView>('POST', '/share-links', { body, signal })
}

/** 修改订阅分享 */
export function shareLinksUpdate(id: string, body: T.ShareLinkInput, signal?: AbortSignal): Promise<T.ShareLinkView> {
  return request<T.ShareLinkView>('PUT', `/share-links/${encodeURIComponent(id)}`, { body, signal })
}

/** 删除订阅分享（链接随即失效） */
export function shareLinksDelete(id: string, signal?: AbortSignal): Promise<void> {
  return request<void>('DELETE', `/share-links/${encodeURIComponent(id)}`, { signal })
}

/** 共享网络列表 */
export function sharedServersList(signal?: AbortSignal): Promise<T.SharedServer[]> {
  return request<T.SharedServer[]>('GET', '/shared-servers', { signal })
}

/** 新增共享网络 */
export function sharedServersCreate(body: T.SharedServer, signal?: AbortSignal): Promise<T.SharedServer> {
  return request<T.SharedServer>('POST', '/shared-servers', { body, signal })
}

/** 修改共享网络 */
export function sharedServersUpdate(id: string, body: T.SharedServer, signal?: AbortSignal): Promise<T.SharedServer> {
  return request<T.SharedServer>('PUT', `/shared-servers/${encodeURIComponent(id)}`, { body, signal })
}

/** 删除共享网络 */
export function sharedServersDelete(id: string, signal?: AbortSignal): Promise<void> {
  return request<void>('DELETE', `/shared-servers/${encodeURIComponent(id)}`, { signal })
}

/** 内核状态 */
export function kernelStatus(signal?: AbortSignal): Promise<T.KernelStatus> {
  return request<T.KernelStatus>('GET', '/kernel/status', { signal })
}

/** 启动内核 */
export function kernelStart(signal?: AbortSignal): Promise<T.KernelOperation> {
  return request<T.KernelOperation>('POST', '/kernel/start', { signal })
}

/** 停止内核（同时关闭开机自启） */
export function kernelStop(signal?: AbortSignal): Promise<T.KernelOperation> {
  return request<T.KernelOperation>('POST', '/kernel/stop', { signal })
}

/** 重启内核（按当前设置重新生成配置） */
export function kernelRestart(signal?: AbortSignal): Promise<T.KernelOperation> {
  return request<T.KernelOperation>('POST', '/kernel/restart', { signal })
}

/** 部署：重新生成配置并应用，失败回退直连 */
export function kernelDeploy(signal?: AbortSignal): Promise<T.KernelOperation> {
  return request<T.KernelOperation>('POST', '/kernel/deploy', { signal })
}

/** 开关开机自启 */
export function kernelAutostart(body: T.AutostartRequest, signal?: AbortSignal): Promise<T.KernelStatus> {
  return request<T.KernelStatus>('PUT', '/kernel/autostart', { body, signal })
}

/** 检测冲突的代理工具 */
export function kernelConflicts(signal?: AbortSignal): Promise<T.ConflictService[]> {
  return request<T.ConflictService[]>('GET', '/kernel/conflicts', { signal })
}

/** 读取内核设置（密钥已抹去） */
export function kernelSettingsGet(signal?: AbortSignal): Promise<T.KernelSettings> {
  return request<T.KernelSettings>('GET', '/kernel/settings', { signal })
}

/** 保存内核设置（密钥为占位值时保留原值） */
export function kernelSettingsPut(body: T.KernelSettings, signal?: AbortSignal): Promise<T.KernelSettings> {
  return request<T.KernelSettings>('PUT', '/kernel/settings', { body, signal })
}

/** 当前设置生成的内核配置预览（已去敏） */
export function kernelConfig(signal?: AbortSignal): Promise<T.KernelConfigPreview> {
  return request<T.KernelConfigPreview>('GET', '/kernel/config', { signal })
}

/** 订阅列表 */
export function subscriptionsList(signal?: AbortSignal): Promise<T.SubscriptionView[]> {
  return request<T.SubscriptionView[]>('GET', '/subscriptions', { signal })
}

/** 新增订阅 */
export function subscriptionsCreate(body: T.SubscriptionInput, signal?: AbortSignal): Promise<T.SubscriptionView> {
  return request<T.SubscriptionView>('POST', '/subscriptions', { body, signal })
}

/** 读取订阅 */
export function subscriptionsGet(id: string, signal?: AbortSignal): Promise<T.SubscriptionView> {
  return request<T.SubscriptionView>('GET', `/subscriptions/${encodeURIComponent(id)}`, { signal })
}

/** 修改订阅（地址与内容为 null 时保留） */
export function subscriptionsUpdate(id: string, body: T.SubscriptionInput, signal?: AbortSignal): Promise<T.SubscriptionView> {
  return request<T.SubscriptionView>('PUT', `/subscriptions/${encodeURIComponent(id)}`, { body, signal })
}

/** 删除订阅 */
export function subscriptionsDelete(id: string, signal?: AbortSignal): Promise<void> {
  return request<void>('DELETE', `/subscriptions/${encodeURIComponent(id)}`, { signal })
}

/** 刷新一条订阅 */
export function subscriptionsRefresh(id: string, signal?: AbortSignal): Promise<T.RefreshResult> {
  return request<T.RefreshResult>('POST', `/subscriptions/${encodeURIComponent(id)}/refresh`, { signal })
}

/** 刷新全部启用的订阅 */
export function subscriptionsRefreshAll(signal?: AbortSignal): Promise<T.RefreshResult[]> {
  return request<T.RefreshResult[]>('POST', '/subscriptions/refresh', { signal })
}

/** 订阅排序 */
export function subscriptionsReorder(body: T.OrderRequest, signal?: AbortSignal): Promise<void> {
  return request<void>('PUT', '/subscriptions/order', { body, signal })
}

/** 本地导入为内联订阅 */
export function subscriptionsImport(body: T.SubscriptionImport, signal?: AbortSignal): Promise<T.SubscriptionView> {
  return request<T.SubscriptionView>('POST', '/subscriptions/import', { body, signal })
}

/** 订阅节点预览（有效 / 过滤 / 停用 / 不支持） */
export function subscriptionNodes(id: string, signal?: AbortSignal): Promise<T.NodePreview[]> {
  return request<T.NodePreview[]>('GET', `/subscriptions/${encodeURIComponent(id)}/nodes`, { signal })
}

/** 全部有效节点 */
export function nodesList(signal?: AbortSignal): Promise<T.ProxyNode[]> {
  return request<T.ProxyNode[]>('GET', '/nodes', { signal })
}

/** 节点组配置列表 */
export function groupsList(signal?: AbortSignal): Promise<T.Group[]> {
  return request<T.Group[]>('GET', '/groups', { signal })
}

/** 新增节点组 */
export function groupsCreate(body: T.Group, signal?: AbortSignal): Promise<T.Group> {
  return request<T.Group>('POST', '/groups', { body, signal })
}

/** 修改节点组 */
export function groupsUpdate(id: string, body: T.Group, signal?: AbortSignal): Promise<T.Group> {
  return request<T.Group>('PUT', `/groups/${encodeURIComponent(id)}`, { body, signal })
}

/** 删除节点组（仍被引用时 409） */
export function groupsDelete(id: string, signal?: AbortSignal): Promise<void> {
  return request<void>('DELETE', `/groups/${encodeURIComponent(id)}`, { signal })
}

/** 节点组排序 */
export function groupsReorder(body: T.OrderRequest, signal?: AbortSignal): Promise<void> {
  return request<void>('PUT', '/groups/order', { body, signal })
}

/** 代理页：组与节点的运行时视图 */
export function proxiesGet(signal?: AbortSignal): Promise<T.ProxiesView> {
  return request<T.ProxiesView>('GET', '/proxies', { signal })
}

/** 手动选择组成员 */
export function proxiesSelect(id: string, body: T.SelectRequest, signal?: AbortSignal): Promise<T.GroupView> {
  return request<T.GroupView>('PUT', `/proxies/${encodeURIComponent(id)}/selection`, { body, signal })
}

/** 发起测速（202 受理，后台执行） */
export function probesStart(body: T.ProbeRequest, signal?: AbortSignal): Promise<T.ProbeAccepted> {
  return request<T.ProbeAccepted>('POST', '/probes', { body, signal })
}

/** 测速排队状态 */
export function probesQueue(signal?: AbortSignal): Promise<T.ProbeQueueStatus> {
  return request<T.ProbeQueueStatus>('GET', '/probes', { signal })
}

/** 读取测速设置 */
export function probeSettingsGet(signal?: AbortSignal): Promise<T.ProbeSettings> {
  return request<T.ProbeSettings>('GET', '/probes/settings', { signal })
}

/** 保存测速设置 */
export function probeSettingsPut(body: T.ProbeSettings, signal?: AbortSignal): Promise<T.ProbeSettings> {
  return request<T.ProbeSettings>('PUT', '/probes/settings', { body, signal })
}

/** 网络检测（直连与代理各测一次，60 秒内复用结果） */
export function connectivityCheck(body: T.ConnectivityRequest, signal?: AbortSignal): Promise<T.ConnectivityReport> {
  return request<T.ConnectivityReport>('POST', '/probes/connectivity', { body, signal })
}

/** 常用网站检测（按分流推算出口，60 秒内复用结果） */
export function sitesCheck(body: T.SitesRequest, signal?: AbortSignal): Promise<T.SitesReport> {
  return request<T.SitesReport>('POST', '/probes/sites', { body, signal })
}

/** 概览 */
export function overview(signal?: AbortSignal): Promise<T.OverviewSnapshot> {
  return request<T.OverviewSnapshot>('GET', '/overview', { signal })
}

/** 连接表快照 */
export function connectionsList(signal?: AbortSignal): Promise<T.ConnectionsSnapshot> {
  return request<T.ConnectionsSnapshot>('GET', '/connections', { signal })
}

/** 关闭一条连接 */
export function connectionsClose(id: string, signal?: AbortSignal): Promise<void> {
  return request<void>('DELETE', `/connections/${encodeURIComponent(id)}`, { signal })
}

/** 关闭全部连接 */
export function connectionsCloseAll(signal?: AbortSignal): Promise<void> {
  return request<void>('DELETE', '/connections', { signal })
}

/**
 * 最近日志
 * @param query.level 最低级别，缺省 info
 * @param query.limit 条数上限，缺省 500
 */
export function logsRecent(query?: { level?: T.LogLevel; limit?: number }, signal?: AbortSignal): Promise<T.LogEntry[]> {
  return request<T.LogEntry[]>('GET', '/logs', { query, signal })
}

/** 内核内存（RSS 优先） */
export function memoryGet(signal?: AbortSignal): Promise<T.MemSample> {
  return request<T.MemSample>('GET', '/runtime/memory', { signal })
}

/** 流量实时流（约每秒一条） */
export function trafficStream(handlers: StreamHandlers<T.TrafficSample>): StreamHandle {
  return openStream<T.TrafficSample>('/ws/traffic', handlers, undefined)
}

/** 内存实时流 */
export function memoryStream(handlers: StreamHandlers<T.MemSample>): StreamHandle {
  return openStream<T.MemSample>('/ws/memory', handlers, undefined)
}

/**
 * 连接表实时流（定时快照）
 * @param query.intervalMs 快照间隔，缺省 1000
 */
export function connectionsStream(handlers: StreamHandlers<T.ConnectionsSnapshot>, query?: { intervalMs?: number }): StreamHandle {
  return openStream<T.ConnectionsSnapshot>('/ws/connections', handlers, query)
}

/**
 * 日志实时流
 * @param query.level 最低级别，缺省 info
 */
export function logsStream(handlers: StreamHandlers<T.LogEntry>, query?: { level?: T.LogLevel }): StreamHandle {
  return openStream<T.LogEntry>('/ws/logs', handlers, query)
}

/** 读取目标分流设置 */
export function routingGet(signal?: AbortSignal): Promise<T.RoutingSettings> {
  return request<T.RoutingSettings>('GET', '/routing', { signal })
}

/** 保存目标分流设置（整体替换） */
export function routingPut(body: T.RoutingSettings, signal?: AbortSignal): Promise<T.RoutingSettings> {
  return request<T.RoutingSettings>('PUT', '/routing', { body, signal })
}

/** 修改单条分流条目的开关或出口 */
export function routingEntryPatch(id: string, body: T.RoutingEntryPatch, signal?: AbortSignal): Promise<T.RoutingEntry> {
  return request<T.RoutingEntry>('PATCH', `/routing/entries/${encodeURIComponent(id)}`, { body, signal })
}

/** 恢复默认分流 */
export function routingReset(signal?: AbortSignal): Promise<T.RoutingSettings> {
  return request<T.RoutingSettings>('POST', '/routing/reset', { signal })
}

/** 规则集状态 */
export function ruleSetsList(signal?: AbortSignal): Promise<T.RuleSetInfo[]> {
  return request<T.RuleSetInfo[]>('GET', '/rulesets', { signal })
}

/** 更新规则集 */
export function ruleSetsUpdate(signal?: AbortSignal): Promise<T.RuleSetUpdateResult> {
  return request<T.RuleSetUpdateResult>('POST', '/rulesets/update', { signal })
}

/** 终端策略列表 */
export function terminalsList(signal?: AbortSignal): Promise<T.TerminalPolicy[]> {
  return request<T.TerminalPolicy[]>('GET', '/terminals', { signal })
}

/** 新增终端策略 */
export function terminalsCreate(body: T.TerminalPolicy, signal?: AbortSignal): Promise<T.TerminalPolicy> {
  return request<T.TerminalPolicy>('POST', '/terminals', { body, signal })
}

/** 修改终端策略 */
export function terminalsUpdate(id: string, body: T.TerminalPolicy, signal?: AbortSignal): Promise<T.TerminalPolicy> {
  return request<T.TerminalPolicy>('PUT', `/terminals/${encodeURIComponent(id)}`, { body, signal })
}

/** 删除终端策略 */
export function terminalsDelete(id: string, signal?: AbortSignal): Promise<void> {
  return request<void>('DELETE', `/terminals/${encodeURIComponent(id)}`, { signal })
}

/** 终端策略排序（即优先级） */
export function terminalsReorder(body: T.OrderRequest, signal?: AbortSignal): Promise<void> {
  return request<void>('PUT', '/terminals/order', { body, signal })
}

/** 局域网终端及其生效策略 */
export function lanClients(signal?: AbortSignal): Promise<T.LanClient[]> {
  return request<T.LanClient[]>('GET', '/terminals/clients', { signal })
}

/** 读取本机检测前告知 */
export function strictCheckScope(id: string, signal?: AbortSignal): Promise<T.StrictCheckScope> {
  return request<T.StrictCheckScope>('GET', `/strict-devices/${encodeURIComponent(id)}/checks`, { signal, redirect: 'error', expectedStatuses: [200] })
}

/** 发起一次固定目标检测 */
export function strictCheckStart(id: string, review: string, signal?: AbortSignal): Promise<T.StrictCheckResponse> {
  return request<T.StrictCheckResponse>('POST', `/strict-devices/${encodeURIComponent(id)}/checks`, { review, signal, redirect: 'error', expectedStatuses: [200, 202] })
}

/** 读取检测进度或本轮结果 */
export function strictCheckRead(id: string, run: string, signal?: AbortSignal): Promise<T.StrictCheckResponse> {
  return request<T.StrictCheckResponse>('GET', `/strict-devices/${encodeURIComponent(id)}/checks/${encodeURIComponent(run)}`, { signal, redirect: 'error', expectedStatuses: [200] })
}

/** 取消未完成检测 */
export function strictCheckCancel(id: string, run: string, signal?: AbortSignal): Promise<void> {
  return request<void>('DELETE', `/strict-devices/${encodeURIComponent(id)}/checks/${encodeURIComponent(run)}`, { signal, redirect: 'error', expectedStatuses: [204] })
}

/** 严格设备与独立阻断状态 */
export function strictDevicesList(signal?: AbortSignal): Promise<T.StrictDeviceList> {
  return request<T.StrictDeviceList>('GET', '/strict-devices', { signal })
}

/** 添加严格设备，先装防火墙 */
export function strictDevicesCreate(body: T.StrictDeviceInput, signal?: AbortSignal): Promise<T.StrictDeviceStatus> {
  return request<T.StrictDeviceStatus>('POST', '/strict-devices', { body, signal })
}

/** 修改严格设备出口及校验 */
export function strictDevicesUpdate(id: string, body: T.StrictDeviceChange, signal?: AbortSignal): Promise<T.StrictDeviceStatus> {
  return request<T.StrictDeviceStatus>('PUT', `/strict-devices/${encodeURIComponent(id)}`, { body, signal })
}

/** 暂停、恢复、检测或确认解除保护 */
export function strictDevicesAction(id: string, body: T.StrictActionRequest, signal?: AbortSignal): Promise<T.StrictDeviceStatus> {
  return request<T.StrictDeviceStatus>('POST', `/strict-devices/${encodeURIComponent(id)}/action`, { body, signal })
}

/** 严格设备的独立内核连接 */
export function strictDevicesConnections(id: string, signal?: AbortSignal): Promise<T.StrictDeviceConnection[]> {
  return request<T.StrictDeviceConnection[]>('GET', `/strict-devices/${encodeURIComponent(id)}/connections`, { signal })
}

/** 链式代理列表 */
export function chainsList(signal?: AbortSignal): Promise<T.Chain[]> {
  return request<T.Chain[]>('GET', '/chains', { signal })
}

/** 新增链式代理 */
export function chainsCreate(body: T.Chain, signal?: AbortSignal): Promise<T.Chain> {
  return request<T.Chain>('POST', '/chains', { body, signal })
}

/** 修改链式代理 */
export function chainsUpdate(id: string, body: T.Chain, signal?: AbortSignal): Promise<T.Chain> {
  return request<T.Chain>('PUT', `/chains/${encodeURIComponent(id)}`, { body, signal })
}

/** 删除链式代理（仍被引用时 409） */
export function chainsDelete(id: string, signal?: AbortSignal): Promise<void> {
  return request<void>('DELETE', `/chains/${encodeURIComponent(id)}`, { signal })
}

/** 单条链测速（延迟含一次拨号链路） */
export function chainTest(id: string, signal?: AbortSignal): Promise<T.NodeProbe> {
  return request<T.NodeProbe>('POST', `/chains/${encodeURIComponent(id)}/test`, { signal })
}

/** 读取 DNS 设置 */
export function dnsGet(signal?: AbortSignal): Promise<T.DNSSettings> {
  return request<T.DNSSettings>('GET', '/dns', { signal })
}

/** 保存 DNS 设置 */
export function dnsPut(body: T.DNSSettings, signal?: AbortSignal): Promise<T.DNSSettings> {
  return request<T.DNSSettings>('PUT', '/dns', { body, signal })
}

/** 清空直连应答放行集并通知相关进程 */
export function directAnswerClear(signal?: AbortSignal): Promise<T.DirectAnswerClearResult> {
  return request<T.DirectAnswerClearResult>('POST', '/dns/direct-answer/clear', { signal })
}

/** 读取透明代理设置 */
export function tproxyGet(signal?: AbortSignal): Promise<T.TProxySettings> {
  return request<T.TProxySettings>('GET', '/tproxy', { signal })
}

/** 保存透明代理设置 */
export function tproxyPut(body: T.TProxySettings, signal?: AbortSignal): Promise<T.TProxySettings> {
  return request<T.TProxySettings>('PUT', '/tproxy', { body, signal })
}

/** 推算域名 / IP / 关键字命中的规则与出口 */
export function rulesLookup(body: T.RuleLookupRequest, signal?: AbortSignal): Promise<T.RouteTrace> {
  return request<T.RouteTrace>('POST', '/rules/lookup', { body, signal })
}

/** 真实路由诊断（面板自测 / 模拟终端 / 内核诊断） */
export function routeDiagnose(body: T.DiagnoseRequest, signal?: AbortSignal): Promise<T.RouteDiagnosis> {
  return request<T.RouteDiagnosis>('POST', '/diagnose/route', { body, signal })
}
