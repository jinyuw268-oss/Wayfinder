// 完整路由表与导航(契约文件:改动需同步 contracts.lock)。
//
// 信息结构:主导航 概览 / 代理 / 连接 / 日志 / 规则 / 设置 / 指南;手机底部改为 概览 / 代理 / 连接 / 设置 / 更多。设置下分页签
// 面板设置 / 订阅管理 / 出站节点 / 目标分流 / 终端分流 / 链式代理 / 共享网络 / DNS 设置 / 内核设置 / 远程管理。
// 每个页面指向 views/ 下自己的目录,页面只在自己的目录里实现;多个页面共用的视图组件放 views/shared/。
// meta.endpoints 列出该页面要用到的接口;routes.test.ts 校验全部接口都有页面承接。
import type { Component } from 'vue'
import type { RouteRecordRaw } from 'vue-router'
import { BookOpen, Cable, Ellipsis, Gauge, Globe, Route, ScrollText, Settings } from '@lucide/vue'
import type { EndpointId } from '@/api/generated/endpoints'

declare module 'vue-router' {
  interface RouteMeta {
    /** 页面标题(导航与浏览器标题)。 */
    title: string
    /** 出现在哪个导航里:main 侧栏 / settings 设置页签。 */
    nav?: 'main' | 'settings'
    icon?: Component
    /** 免登录页面(设置密码、登录)。 */
    public?: boolean
    /** bare:不带侧栏的整页布局。 */
    layout?: 'shell' | 'bare'
    /** 本页面要用到的接口。 */
    endpoints?: EndpointId[]
    /** 本页面要覆盖的需求(requirements.md 编号),供对照。 */
    covers?: string
  }
}

export const settingsRoutes: RouteRecordRaw[] = [
  {
    path: 'panel',
    name: 'settings-panel',
    component: () => import('@/views/settings/panel/PanelSettingsView.vue'),
    meta: {
      title: '面板设置',
      nav: 'settings',
      covers: '14.2 字体 / 配色 / 时区;15 修改密码与退出;14.1 备份恢复;14.3 诊断导出',
      endpoints: [
        'panelSettingsGet',
        'panelSettingsPut',
        'authChangePassword',
        'authLogout',
        'backupExport',
        'backupImport',
        'diagnosticsExport',
        'meta',
      ],
    },
  },
  {
    path: 'subscriptions',
    name: 'settings-subscriptions',
    component: () => import('@/views/settings/subscriptions/SubscriptionsView.vue'),
    meta: {
      title: '订阅管理',
      nav: 'settings',
      covers: '3 订阅;13.1 订阅分享(含二维码)',
      endpoints: [
        'subscriptionsList',
        'subscriptionsCreate',
        'subscriptionsGet',
        'subscriptionsUpdate',
        'subscriptionsDelete',
        'subscriptionsRefresh',
        'subscriptionsRefreshAll',
        'subscriptionsReorder',
        'subscriptionsImport',
        'subscriptionNodes',
        'shareLinksList',
        'shareLinksCreate',
        'shareLinksUpdate',
        'shareLinksDelete',
      ],
    },
  },
  {
    path: 'outbounds',
    name: 'settings-outbounds',
    component: () => import('@/views/settings/outbounds/OutboundsView.vue'),
    meta: {
      title: '出站节点',
      nav: 'settings',
      covers: '4 节点组(自动择优 / 手动 / 故障转移页签)',
      endpoints: ['groupsList', 'groupsCreate', 'groupsUpdate', 'groupsDelete', 'groupsReorder', 'nodesList'],
    },
  },
  {
    path: 'routing',
    name: 'settings-routing',
    component: () => import('@/views/settings/routing/RoutingView.vue'),
    meta: {
      title: '目标分流',
      nav: 'settings',
      covers: '5 目标分流(规则集、自定义、入口白 / 黑名单、直连集、恢复默认)',
      endpoints: ['routingGet', 'routingPut', 'routingEntryPatch', 'routingReset', 'ruleSetsList', 'ruleSetsUpdate'],
    },
  },
  {
    path: 'terminals',
    name: 'settings-terminals',
    component: () => import('@/views/settings/terminals/TerminalsView.vue'),
    meta: {
      title: '终端分流',
      nav: 'settings',
      covers: '6 终端分流(命中即覆盖目标分流)',
      endpoints: [
        'terminalsList',
        'terminalsCreate',
        'terminalsUpdate',
        'terminalsDelete',
        'terminalsReorder',
        'lanClients',
        'strictDevicesList',
        'strictDevicesCreate',
        'strictDevicesUpdate',
        'strictDevicesAction',
        'strictDevicesConnections',
        'strictCheckScope',
        'strictCheckStart',
        'strictCheckRead',
        'strictCheckCancel',
      ],
    },
  },
  {
    path: 'chains',
    name: 'settings-chains',
    component: () => import('@/views/settings/chains/ChainsView.vue'),
    meta: {
      title: '链式代理',
      nav: 'settings',
      covers: '7 链式代理(含单链测速)',
      endpoints: ['chainsList', 'chainsCreate', 'chainsUpdate', 'chainsDelete', 'chainTest'],
    },
  },
  {
    path: 'shared-network',
    name: 'settings-shared-network',
    component: () => import('@/views/settings/shared-network/SharedNetworkView.vue'),
    meta: {
      title: '共享网络',
      nav: 'settings',
      covers: '13.2 共享网络(开给其他设备连入的代理服务)',
      endpoints: ['sharedServersList', 'sharedServersCreate', 'sharedServersUpdate', 'sharedServersDelete'],
    },
  },
  {
    path: 'dns',
    name: 'settings-dns',
    component: () => import('@/views/settings/dns/DnsView.vue'),
    meta: {
      title: 'DNS 设置',
      nav: 'settings',
      covers: '8 DNS(代理 / 直连 / 节点专用、FakeIP、劫持、直连应答)',
      endpoints: ['dnsGet', 'dnsPut', 'directAnswerClear'],
    },
  },
  {
    path: 'kernel',
    name: 'settings-kernel',
    component: () => import('@/views/settings/kernel/KernelView.vue'),
    meta: {
      title: '内核设置',
      nav: 'settings',
      covers: '2 内核启停 / 重启 / 部署 / 自启 / 冲突;9 透明代理;10 测速设置',
      endpoints: [
        'kernelStatus',
        'kernelStart',
        'kernelStop',
        'kernelRestart',
        'kernelDeploy',
        'kernelAutostart',
        'kernelConflicts',
        'kernelSettingsGet',
        'kernelSettingsPut',
        'kernelConfig',
        'tproxyGet',
        'tproxyPut',
        'probeSettingsGet',
        'probeSettingsPut',
      ],
    },
  },
  {
    path: 'remote',
    name: 'settings-remote',
    component: () => import('@/views/settings/remote/RemoteSettingsView.vue'),
    meta: {
      title: '远程管理',
      nav: 'settings',
      covers: '16.1 设置页签；手机规范 2.1 独立管理扩展适配说明',
      endpoints: [],
    },
  },
]

export const routes: RouteRecordRaw[] = [
  {
    path: '/setup',
    name: 'setup',
    component: () => import('@/views/auth/SetupView.vue'),
    meta: {
      title: '设置访问密码',
      public: true,
      layout: 'bare',
      covers: '15.1 / 15.4',
      endpoints: ['authState', 'authSetup'],
    },
  },
  {
    path: '/login',
    name: 'login',
    component: () => import('@/views/auth/LoginView.vue'),
    meta: { title: '登录', public: true, layout: 'bare', covers: '15.2 / 15.3', endpoints: ['authState', 'authLogin'] },
  },
  { path: '/', redirect: { name: 'overview' }, meta: { title: '' } },
  {
    path: '/overview',
    name: 'overview',
    component: () => import('@/views/overview/OverviewView.vue'),
    meta: {
      title: '概览',
      nav: 'main',
      icon: Gauge,
      covers: '11 概览(内核状态、流量、内存 RSS、连接数、测速排队);10.7 网络检测',
      endpoints: [
        'overview',
        'connectivityCheck',
        'sitesCheck',
        'trafficStream',
        'memoryStream',
        'memoryGet',
        'eventsStream',
        'routingGet',
        'groupsList',
        'chainsList',
        'proxiesGet',
        'subscriptionsList',
        'connectionsList',
        'panelSettingsGet',
        'lanClients',
      ],
    },
  },
  {
    path: '/proxies',
    name: 'proxies',
    component: () => import('@/views/proxies/ProxiesView.vue'),
    meta: {
      title: '代理',
      nav: 'main',
      icon: Globe,
      covers: '4.4 / 4.5 节点状态与测速;10.4 排队',
      endpoints: ['proxiesGet', 'proxiesSelect', 'probesStart', 'probesQueue', 'groupsList', 'groupsUpdate'],
    },
  },
  {
    path: '/connections',
    name: 'connections',
    component: () => import('@/views/connections/ConnectionsView.vue'),
    meta: {
      title: '连接',
      nav: 'main',
      icon: Cable,
      covers: '11.2 连接(来源、目标、规则、出口、流量)',
      endpoints: [
        'connectionsStream',
        'connectionsList',
        'connectionsClose',
        'connectionsCloseAll',
        'lanClients',
        'routingGet',
        'groupsList',
        'chainsList',
      ],
    },
  },
  {
    path: '/logs',
    name: 'logs',
    component: () => import('@/views/logs/LogsView.vue'),
    meta: {
      title: '日志',
      nav: 'main',
      icon: ScrollText,
      covers: '11.1 日志',
      endpoints: ['logsRecent', 'logsStream'],
    },
  },
  {
    path: '/rules',
    name: 'rules',
    component: () => import('@/views/rules/RulesView.vue'),
    meta: {
      title: '规则',
      nav: 'main',
      icon: Route,
      covers: '12 规则推算与真实路由诊断',
      endpoints: ['rulesLookup', 'routeDiagnose'],
    },
  },
  {
    path: '/settings',
    name: 'settings',
    component: () => import('@/components/SettingsLayout.vue'),
    redirect: { name: 'settings-panel' },
    meta: { title: '设置', nav: 'main', icon: Settings },
    children: settingsRoutes,
  },
  {
    path: '/guide',
    name: 'guide',
    component: () => import('@/views/guide/GuideView.vue'),
    meta: { title: '指南', nav: 'main', icon: BookOpen, covers: '16.6 接入指南' },
  },
  {
    path: '/more',
    name: 'more',
    component: () => import('@/views/more/MoreView.vue'),
    meta: { title: '更多', icon: Ellipsis },
  },
  {
    path: '/:pathMatch(.*)*',
    name: 'not-found',
    component: () => import('@/components/NotFound.vue'),
    meta: { title: '页面不存在' },
  },
]

/** 侧栏(主导航)条目。平板和桌面都用这一份。 */
export const mainNav = routes.filter((r) => r.meta?.nav === 'main')

const phoneNames = ['overview', 'proxies', 'connections', 'settings', 'more'] as const

/** 手机底部五项。日志、规则、指南在「更多」里。 */
export const phoneNav = phoneNames.map((name) => {
  const route = routes.find((item) => item.name === name)
  if (!route) throw new Error(`missing phone route ${name}`)
  return route
})

/** 设置页签。 */
export const settingsNav = settingsRoutes
