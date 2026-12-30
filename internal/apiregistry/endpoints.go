package apiregistry

import (
	"net/http"
	"reflect"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
	"wayfinder/internal/strictchecks"
)

// StrictCheckScope is read without starting any network action.
type StrictCheckScope struct {
	Review        string `json:"review"`
	Device        string `json:"device"`
	Node          string `json:"node"`
	Service       string `json:"service"`
	CompareOnly   bool   `json:"compareOnly"`
	WindowSeconds int    `json:"windowSeconds"`
}

type StrictCheckResponse struct {
	Run                strictchecks.Run     `json:"run"`
	State              strictchecks.State   `json:"state"`
	NetworkVerdict     strictchecks.Status  `json:"networkVerdict"`
	TerminalCorrelated bool                 `json:"terminalCorrelated"`
	Gateway            *strictchecks.Report `json:"gateway,omitempty"`
	Terminal           *strictchecks.Report `json:"terminal,omitempty"`
	External           *strictchecks.Report `json:"external,omitempty"`
}

// 接口 id。功能包按 id 挂实现:apiregistry.Handle(apiregistry.EpSubscriptionsList, h)。
const (
	// 面板自身(internal/httpserver)
	EpHealth EndpointID = "health"
	EpMeta   EndpointID = "meta"
	EpEvents EndpointID = "eventsStream"

	// 鉴权(internal/auth)
	EpAuthState          EndpointID = "authState"
	EpAuthSetup          EndpointID = "authSetup"
	EpAuthLogin          EndpointID = "authLogin"
	EpAuthLogout         EndpointID = "authLogout"
	EpAuthChangePassword EndpointID = "authChangePassword"
	// 面板设置、备份、诊断导出(internal/backup)
	EpPanelSettingsGet  EndpointID = "panelSettingsGet"
	EpPanelSettingsPut  EndpointID = "panelSettingsPut"
	EpBackupExport      EndpointID = "backupExport"
	EpBackupImport      EndpointID = "backupImport"
	EpDiagnosticsExport EndpointID = "diagnosticsExport"
	// 订阅分享(internal/subscription/sharelink)、共享网络(internal/share)
	EpShareLinksList      EndpointID = "shareLinksList"
	EpShareLinksCreate    EndpointID = "shareLinksCreate"
	EpShareLinksUpdate    EndpointID = "shareLinksUpdate"
	EpShareLinksDelete    EndpointID = "shareLinksDelete"
	EpShareFetch          EndpointID = "shareFetch"
	EpSharedServersList   EndpointID = "sharedServersList"
	EpSharedServersCreate EndpointID = "sharedServersCreate"
	EpSharedServersUpdate EndpointID = "sharedServersUpdate"
	EpSharedServersDelete EndpointID = "sharedServersDelete"

	// 内核(internal/kernel)
	EpKernelStatus      EndpointID = "kernelStatus"
	EpKernelStart       EndpointID = "kernelStart"
	EpKernelStop        EndpointID = "kernelStop"
	EpKernelRestart     EndpointID = "kernelRestart"
	EpKernelDeploy      EndpointID = "kernelDeploy"
	EpKernelAutostart   EndpointID = "kernelAutostart"
	EpKernelConflicts   EndpointID = "kernelConflicts"
	EpKernelSettingsGet EndpointID = "kernelSettingsGet"
	EpKernelSettingsPut EndpointID = "kernelSettingsPut"
	EpKernelConfig      EndpointID = "kernelConfig"

	// 订阅(internal/subscription)
	EpSubscriptionsList       EndpointID = "subscriptionsList"
	EpSubscriptionsCreate     EndpointID = "subscriptionsCreate"
	EpSubscriptionsGet        EndpointID = "subscriptionsGet"
	EpSubscriptionsUpdate     EndpointID = "subscriptionsUpdate"
	EpSubscriptionsDelete     EndpointID = "subscriptionsDelete"
	EpSubscriptionsRefresh    EndpointID = "subscriptionsRefresh"
	EpSubscriptionsRefreshAll EndpointID = "subscriptionsRefreshAll"
	EpSubscriptionsReorder    EndpointID = "subscriptionsReorder"
	EpSubscriptionsImport     EndpointID = "subscriptionsImport"
	EpSubscriptionNodes       EndpointID = "subscriptionNodes"
	// 节点、节点组、代理页(internal/outbound)
	EpNodesList     EndpointID = "nodesList"
	EpGroupsList    EndpointID = "groupsList"
	EpGroupsCreate  EndpointID = "groupsCreate"
	EpGroupsUpdate  EndpointID = "groupsUpdate"
	EpGroupsDelete  EndpointID = "groupsDelete"
	EpGroupsReorder EndpointID = "groupsReorder"
	EpProxiesGet    EndpointID = "proxiesGet"
	EpProxiesSelect EndpointID = "proxiesSelect"

	// 测速与网络检测(internal/probe)
	EpProbesStart       EndpointID = "probesStart"
	EpProbesQueue       EndpointID = "probesQueue"
	EpProbeSettingsGet  EndpointID = "probeSettingsGet"
	EpProbeSettingsPut  EndpointID = "probeSettingsPut"
	EpConnectivityCheck EndpointID = "connectivityCheck"
	EpSitesCheck        EndpointID = "sitesCheck"
	// 实时态(internal/runtime)
	EpOverview            EndpointID = "overview"
	EpConnectionsList     EndpointID = "connectionsList"
	EpConnectionsClose    EndpointID = "connectionsClose"
	EpConnectionsCloseAll EndpointID = "connectionsCloseAll"
	EpLogsRecent          EndpointID = "logsRecent"
	EpMemoryGet           EndpointID = "memoryGet"
	EpTrafficStream       EndpointID = "trafficStream"
	EpMemoryStream        EndpointID = "memoryStream"
	EpConnectionsStream   EndpointID = "connectionsStream"
	EpLogsStream          EndpointID = "logsStream"

	// 目标分流与规则集(internal/routing)
	EpRoutingGet        EndpointID = "routingGet"
	EpRoutingPut        EndpointID = "routingPut"
	EpRoutingEntryPatch EndpointID = "routingEntryPatch"
	EpRoutingReset      EndpointID = "routingReset"
	EpRuleSetsList      EndpointID = "ruleSetsList"
	EpRuleSetsUpdate    EndpointID = "ruleSetsUpdate"
	// 终端分流(internal/routing)
	EpTerminalsList            EndpointID = "terminalsList"
	EpTerminalsCreate          EndpointID = "terminalsCreate"
	EpTerminalsUpdate          EndpointID = "terminalsUpdate"
	EpTerminalsDelete          EndpointID = "terminalsDelete"
	EpTerminalsReorder         EndpointID = "terminalsReorder"
	EpLanClients               EndpointID = "lanClients"
	EpStrictCheckScope         EndpointID = "strictCheckScope"
	EpStrictCheckStart         EndpointID = "strictCheckStart"
	EpStrictCheckRead          EndpointID = "strictCheckRead"
	EpStrictCheckCancel        EndpointID = "strictCheckCancel"
	EpStrictDevicesList        EndpointID = "strictDevicesList"
	EpStrictDevicesCreate      EndpointID = "strictDevicesCreate"
	EpStrictDevicesUpdate      EndpointID = "strictDevicesUpdate"
	EpStrictDevicesAction      EndpointID = "strictDevicesAction"
	EpStrictDevicesConnections EndpointID = "strictDevicesConnections"
	// 链式代理(internal/routing)
	EpChainsList   EndpointID = "chainsList"
	EpChainsCreate EndpointID = "chainsCreate"
	EpChainsUpdate EndpointID = "chainsUpdate"
	EpChainsDelete EndpointID = "chainsDelete"
	EpChainTest    EndpointID = "chainTest"
	// DNS(internal/dns)、透明代理(internal/tproxy)
	EpDNSGet            EndpointID = "dnsGet"
	EpDNSPut            EndpointID = "dnsPut"
	EpDirectAnswerClear EndpointID = "directAnswerClear"
	EpTProxyGet         EndpointID = "tproxyGet"
	EpTProxyPut         EndpointID = "tproxyPut"
	// 规则页与真实路由诊断(internal/diagnose)
	EpRulesLookup   EndpointID = "rulesLookup"
	EpRouteDiagnose EndpointID = "routeDiagnose"
)

func typ[T any]() reflect.Type { return reflect.TypeFor[T]() }

const (
	get   = http.MethodGet
	post  = http.MethodPost
	put   = http.MethodPut
	patch = http.MethodPatch
	del   = http.MethodDelete
)

// catalogue 接口清单。顺序即前端生成顺序。
var catalogue = []Endpoint{
	// ---- 面板自身(internal/httpserver) --------------------------------------
	{ID: EpHealth, Method: get, Path: "/health", Access: Public, Summary: "健康检查", Response: typ[model.Health]()},
	{ID: EpMeta, Method: get, Path: "/meta", Summary: "面板构建信息与生效时区", Response: typ[model.PanelMeta]()},
	{ID: EpEvents, Method: get, Path: "/ws/events", Summary: "事件流", Response: typ[model.Event](), Stream: true},

	// ---- 鉴权(internal/auth) ------------------------------------------------
	{ID: EpAuthState, Method: get, Path: "/auth/state", Access: Public, Summary: "鉴权状态", Response: typ[model.AuthState]()},
	{ID: EpAuthSetup, Method: post, Path: "/auth/setup", Access: Public, Summary: "首次设置访问密码（成功即登录）", Request: typ[model.PasswordSetup]()},
	{ID: EpAuthLogin, Method: post, Path: "/auth/login", Access: Public, Summary: "登录", Request: typ[model.LoginRequest]()},
	{ID: EpAuthLogout, Method: post, Path: "/auth/logout", Summary: "退出登录"},
	{ID: EpAuthChangePassword, Method: put, Path: "/auth/password", Summary: "修改访问密码", Request: typ[model.PasswordChange]()},

	// ---- 面板设置、备份、诊断导出(internal/backup) --------------------------
	{ID: EpPanelSettingsGet, Method: get, Path: "/settings/panel", Summary: "读取面板设置", Response: typ[settings.Panel]()},
	{ID: EpPanelSettingsPut, Method: put, Path: "/settings/panel", Summary: "保存面板设置", Request: typ[settings.Panel](), Response: typ[settings.Panel]()},
	{ID: EpBackupExport, Method: post, Path: "/backup/export", Summary: "导出备份", Request: typ[model.BackupExportRequest](), Response: typ[model.BackupFile]()},
	{ID: EpBackupImport, Method: post, Path: "/backup/import", Summary: "恢复备份", Request: typ[model.BackupImportRequest](), Response: typ[model.BackupImportResult](), MaxBody: 32 << 20},
	{ID: EpDiagnosticsExport, Method: get, Path: "/diagnostics", Summary: "导出诊断信息（已去敏）", Response: typ[model.DiagnosticsBundle]()},

	// ---- 订阅分享(internal/subscription/sharelink)、共享网络(internal/share) ----
	{ID: EpShareLinksList, Method: get, Path: "/share-links", Summary: "订阅分享列表", Response: typ[[]model.ShareLinkView]()},
	{ID: EpShareLinksCreate, Method: post, Path: "/share-links", Summary: "新增订阅分享", Request: typ[model.ShareLinkInput](), Response: typ[model.ShareLinkView](), Status: http.StatusCreated},
	{ID: EpShareLinksUpdate, Method: put, Path: "/share-links/{id}", Summary: "修改订阅分享", Request: typ[model.ShareLinkInput](), Response: typ[model.ShareLinkView]()},
	{ID: EpShareLinksDelete, Method: del, Path: "/share-links/{id}", Summary: "删除订阅分享（链接随即失效）"},
	{ID: EpShareFetch, Method: get, Path: "/share/{token}", Absolute: true, Access: Public, Summary: "取用订阅分享内容（令牌鉴权）", Raw: true,
		Query: []Param{{Name: "format", Type: "ShareFormat", Doc: "输出格式，缺省按 User-Agent 判断"}}},
	{ID: EpSharedServersList, Method: get, Path: "/shared-servers", Summary: "共享网络列表", Response: typ[[]model.SharedServer]()},
	{ID: EpSharedServersCreate, Method: post, Path: "/shared-servers", Summary: "新增共享网络", Request: typ[model.SharedServer](), Response: typ[model.SharedServer](), Status: http.StatusCreated},
	{ID: EpSharedServersUpdate, Method: put, Path: "/shared-servers/{id}", Summary: "修改共享网络", Request: typ[model.SharedServer](), Response: typ[model.SharedServer]()},
	{ID: EpSharedServersDelete, Method: del, Path: "/shared-servers/{id}", Summary: "删除共享网络"},

	// ---- 内核(internal/kernel) ----------------------------------------------
	{ID: EpKernelStatus, Method: get, Path: "/kernel/status", Summary: "内核状态", Response: typ[model.KernelStatus]()},
	{ID: EpKernelStart, Method: post, Path: "/kernel/start", Summary: "启动内核", Response: typ[model.KernelOperation]()},
	{ID: EpKernelStop, Method: post, Path: "/kernel/stop", Summary: "停止内核（同时关闭开机自启）", Response: typ[model.KernelOperation]()},
	{ID: EpKernelRestart, Method: post, Path: "/kernel/restart", Summary: "重启内核（按当前设置重新生成配置）", Response: typ[model.KernelOperation]()},
	{ID: EpKernelDeploy, Method: post, Path: "/kernel/deploy", Summary: "部署：重新生成配置并应用，失败回退直连", Response: typ[model.KernelOperation]()},
	{ID: EpKernelAutostart, Method: put, Path: "/kernel/autostart", Summary: "开关开机自启", Request: typ[model.AutostartRequest](), Response: typ[model.KernelStatus]()},
	{ID: EpKernelConflicts, Method: get, Path: "/kernel/conflicts", Summary: "检测冲突的代理工具", Response: typ[[]model.ConflictService]()},
	{ID: EpKernelSettingsGet, Method: get, Path: "/kernel/settings", Summary: "读取内核设置（密钥已抹去）", Response: typ[settings.Kernel]()},
	{ID: EpKernelSettingsPut, Method: put, Path: "/kernel/settings", Summary: "保存内核设置（密钥为占位值时保留原值）", Request: typ[settings.Kernel](), Response: typ[settings.Kernel]()},
	{ID: EpKernelConfig, Method: get, Path: "/kernel/config", Summary: "当前设置生成的内核配置预览（已去敏）", Response: typ[model.KernelConfigPreview]()},

	// ---- 订阅(internal/subscription) ----------------------------------------
	{ID: EpSubscriptionsList, Method: get, Path: "/subscriptions", Summary: "订阅列表", Response: typ[[]model.SubscriptionView]()},
	{ID: EpSubscriptionsCreate, Method: post, Path: "/subscriptions", Summary: "新增订阅", Request: typ[model.SubscriptionInput](), Response: typ[model.SubscriptionView](), Status: http.StatusCreated, MaxBody: 8 << 20},
	{ID: EpSubscriptionsGet, Method: get, Path: "/subscriptions/{id}", Summary: "读取订阅", Response: typ[model.SubscriptionView]()},
	{ID: EpSubscriptionsUpdate, Method: put, Path: "/subscriptions/{id}", Summary: "修改订阅（地址与内容为 null 时保留）", Request: typ[model.SubscriptionInput](), Response: typ[model.SubscriptionView](), MaxBody: 8 << 20},
	{ID: EpSubscriptionsDelete, Method: del, Path: "/subscriptions/{id}", Summary: "删除订阅"},
	{ID: EpSubscriptionsRefresh, Method: post, Path: "/subscriptions/{id}/refresh", Summary: "刷新一条订阅", Response: typ[model.RefreshResult]()},
	{ID: EpSubscriptionsRefreshAll, Method: post, Path: "/subscriptions/refresh", Summary: "刷新全部启用的订阅", Response: typ[[]model.RefreshResult]()},
	{ID: EpSubscriptionsReorder, Method: put, Path: "/subscriptions/order", Summary: "订阅排序", Request: typ[model.OrderRequest]()},
	{ID: EpSubscriptionsImport, Method: post, Path: "/subscriptions/import", Summary: "本地导入为内联订阅", Request: typ[model.SubscriptionImport](), Response: typ[model.SubscriptionView](), Status: http.StatusCreated, MaxBody: 8 << 20},
	{ID: EpSubscriptionNodes, Method: get, Path: "/subscriptions/{id}/nodes", Summary: "订阅节点预览（有效 / 过滤 / 停用 / 不支持）", Response: typ[[]model.NodePreview]()},

	// ---- 节点、节点组、代理页(internal/outbound) ----------------------------
	{ID: EpNodesList, Method: get, Path: "/nodes", Summary: "全部有效节点", Response: typ[[]model.Node]()},
	{ID: EpGroupsList, Method: get, Path: "/groups", Summary: "节点组配置列表", Response: typ[[]model.Group]()},
	{ID: EpGroupsCreate, Method: post, Path: "/groups", Summary: "新增节点组", Request: typ[model.Group](), Response: typ[model.Group](), Status: http.StatusCreated},
	{ID: EpGroupsUpdate, Method: put, Path: "/groups/{id}", Summary: "修改节点组", Request: typ[model.Group](), Response: typ[model.Group]()},
	{ID: EpGroupsDelete, Method: del, Path: "/groups/{id}", Summary: "删除节点组（仍被引用时 409）"},
	{ID: EpGroupsReorder, Method: put, Path: "/groups/order", Summary: "节点组排序", Request: typ[model.OrderRequest]()},
	{ID: EpProxiesGet, Method: get, Path: "/proxies", Summary: "代理页：组与节点的运行时视图", Response: typ[model.ProxiesView]()},
	{ID: EpProxiesSelect, Method: put, Path: "/proxies/{id}/selection", Summary: "手动选择组成员", Request: typ[model.SelectRequest](), Response: typ[model.GroupView]()},

	// ---- 测速与网络检测(internal/probe) -------------------------------------
	{ID: EpProbesStart, Method: post, Path: "/probes", Summary: "发起测速（202 受理，后台执行）", Request: typ[model.ProbeRequest](), Response: typ[model.ProbeAccepted](), Status: http.StatusAccepted},
	{ID: EpProbesQueue, Method: get, Path: "/probes", Summary: "测速排队状态", Response: typ[model.ProbeQueueStatus]()},
	{ID: EpProbeSettingsGet, Method: get, Path: "/probes/settings", Summary: "读取测速设置", Response: typ[settings.Probe]()},
	{ID: EpProbeSettingsPut, Method: put, Path: "/probes/settings", Summary: "保存测速设置", Request: typ[settings.Probe](), Response: typ[settings.Probe]()},
	{ID: EpConnectivityCheck, Method: post, Path: "/probes/connectivity", Summary: "网络检测（直连与代理各测一次，60 秒内复用结果）", Request: typ[model.ConnectivityRequest](), Response: typ[model.ConnectivityReport]()},
	{ID: EpSitesCheck, Method: post, Path: "/probes/sites", Summary: "常用网站检测（按分流推算出口，60 秒内复用结果）", Request: typ[model.SitesRequest](), Response: typ[model.SitesReport]()},

	// ---- 实时态(internal/runtime) -------------------------------------------
	{ID: EpOverview, Method: get, Path: "/overview", Summary: "概览", Response: typ[model.OverviewSnapshot]()},
	{ID: EpConnectionsList, Method: get, Path: "/connections", Summary: "连接表快照", Response: typ[model.ConnectionsSnapshot]()},
	{ID: EpConnectionsClose, Method: del, Path: "/connections/{id}", Summary: "关闭一条连接"},
	{ID: EpConnectionsCloseAll, Method: del, Path: "/connections", Summary: "关闭全部连接"},
	{ID: EpLogsRecent, Method: get, Path: "/logs", Summary: "最近日志", Response: typ[[]model.LogEntry](),
		Query: []Param{{Name: "level", Type: "LogLevel", Doc: "最低级别，缺省 info"}, {Name: "limit", Type: "number", Doc: "条数上限，缺省 500"}}},
	{ID: EpMemoryGet, Method: get, Path: "/runtime/memory", Summary: "内核内存（RSS 优先）", Response: typ[model.MemSample]()},
	{ID: EpTrafficStream, Method: get, Path: "/ws/traffic", Summary: "流量实时流（约每秒一条）", Response: typ[model.TrafficSample](), Stream: true},
	{ID: EpMemoryStream, Method: get, Path: "/ws/memory", Summary: "内存实时流", Response: typ[model.MemSample](), Stream: true},
	{ID: EpConnectionsStream, Method: get, Path: "/ws/connections", Summary: "连接表实时流（定时快照）", Response: typ[model.ConnectionsSnapshot](), Stream: true,
		Query: []Param{{Name: "intervalMs", Type: "number", Doc: "快照间隔，缺省 1000"}}},
	{ID: EpLogsStream, Method: get, Path: "/ws/logs", Summary: "日志实时流", Response: typ[model.LogEntry](), Stream: true,
		Query: []Param{{Name: "level", Type: "LogLevel", Doc: "最低级别，缺省 info"}}},

	// ---- 目标分流与规则集(internal/routing) ---------------------------------
	{ID: EpRoutingGet, Method: get, Path: "/routing", Summary: "读取目标分流设置", Response: typ[settings.Routing]()},
	{ID: EpRoutingPut, Method: put, Path: "/routing", Summary: "保存目标分流设置（整体替换）", Request: typ[settings.Routing](), Response: typ[settings.Routing]()},
	{ID: EpRoutingEntryPatch, Method: patch, Path: "/routing/entries/{id}", Summary: "修改单条分流条目的开关或出口", Request: typ[model.RoutingEntryPatch](), Response: typ[model.RoutingEntry]()},
	{ID: EpRoutingReset, Method: post, Path: "/routing/reset", Summary: "恢复默认分流", Response: typ[settings.Routing]()},
	{ID: EpRuleSetsList, Method: get, Path: "/rulesets", Summary: "规则集状态", Response: typ[[]model.RuleSetInfo]()},
	{ID: EpRuleSetsUpdate, Method: post, Path: "/rulesets/update", Summary: "更新规则集", Response: typ[model.RuleSetUpdateResult]()},

	// ---- 终端分流(internal/routing) -----------------------------------------
	{ID: EpTerminalsList, Method: get, Path: "/terminals", Summary: "终端策略列表", Response: typ[[]model.TerminalPolicy]()},
	{ID: EpTerminalsCreate, Method: post, Path: "/terminals", Summary: "新增终端策略", Request: typ[model.TerminalPolicy](), Response: typ[model.TerminalPolicy](), Status: http.StatusCreated},
	{ID: EpTerminalsUpdate, Method: put, Path: "/terminals/{id}", Summary: "修改终端策略", Request: typ[model.TerminalPolicy](), Response: typ[model.TerminalPolicy]()},
	{ID: EpTerminalsDelete, Method: del, Path: "/terminals/{id}", Summary: "删除终端策略"},
	{ID: EpTerminalsReorder, Method: put, Path: "/terminals/order", Summary: "终端策略排序（即优先级）", Request: typ[model.OrderRequest]()},
	{ID: EpLanClients, Method: get, Path: "/terminals/clients", Summary: "局域网终端及其生效策略", Response: typ[[]model.LanClient]()},

	{ID: EpStrictCheckScope, Method: get, Path: "/strict-devices/{id}/checks", Summary: "读取本机检测前告知", LocalCheck: true, Response: typ[StrictCheckScope]()},
	{ID: EpStrictCheckStart, Method: post, Path: "/strict-devices/{id}/checks", Summary: "发起一次固定目标检测", LocalCheck: true, Response: typ[StrictCheckResponse]()},
	{ID: EpStrictCheckRead, Method: get, Path: "/strict-devices/{id}/checks/{run}", Summary: "读取检测进度或本轮结果", LocalCheck: true, Response: typ[StrictCheckResponse]()},
	{ID: EpStrictCheckCancel, Method: del, Path: "/strict-devices/{id}/checks/{run}", Summary: "取消未完成检测", LocalCheck: true},
	{ID: EpStrictDevicesList, Method: get, Path: "/strict-devices", Summary: "严格设备与独立阻断状态", Response: typ[model.StrictDeviceList]()},
	{ID: EpStrictDevicesCreate, Method: post, Path: "/strict-devices", Summary: "添加严格设备，先装防火墙", Request: typ[model.StrictDeviceInput](), Response: typ[model.StrictDeviceStatus](), Status: http.StatusCreated},
	{ID: EpStrictDevicesUpdate, Method: put, Path: "/strict-devices/{id}", Summary: "修改严格设备出口及校验", Request: typ[model.StrictDeviceChange](), Response: typ[model.StrictDeviceStatus]()},
	{ID: EpStrictDevicesAction, Method: post, Path: "/strict-devices/{id}/action", Summary: "暂停、恢复、检测或确认解除保护", Request: typ[model.StrictActionRequest](), Response: typ[model.StrictDeviceStatus]()},
	{ID: EpStrictDevicesConnections, Method: get, Path: "/strict-devices/{id}/connections", Summary: "严格设备的独立内核连接", Response: typ[[]model.StrictDeviceConnection]()},

	// ---- 链式代理(internal/routing) -----------------------------------------
	{ID: EpChainsList, Method: get, Path: "/chains", Summary: "链式代理列表", Response: typ[[]model.Chain]()},
	{ID: EpChainsCreate, Method: post, Path: "/chains", Summary: "新增链式代理", Request: typ[model.Chain](), Response: typ[model.Chain](), Status: http.StatusCreated},
	{ID: EpChainsUpdate, Method: put, Path: "/chains/{id}", Summary: "修改链式代理", Request: typ[model.Chain](), Response: typ[model.Chain]()},
	{ID: EpChainsDelete, Method: del, Path: "/chains/{id}", Summary: "删除链式代理（仍被引用时 409）"},
	{ID: EpChainTest, Method: post, Path: "/chains/{id}/test", Summary: "单条链测速（延迟含一次拨号链路）", Response: typ[model.NodeProbe]()},

	// ---- DNS(internal/dns)、透明代理(internal/tproxy) ------------------------
	{ID: EpDNSGet, Method: get, Path: "/dns", Summary: "读取 DNS 设置", Response: typ[settings.DNS]()},
	{ID: EpDNSPut, Method: put, Path: "/dns", Summary: "保存 DNS 设置", Request: typ[settings.DNS](), Response: typ[settings.DNS]()},
	{ID: EpDirectAnswerClear, Method: post, Path: "/dns/direct-answer/clear", Summary: "清空直连应答放行集并通知相关进程", Response: typ[model.DirectAnswerClearResult]()},
	{ID: EpTProxyGet, Method: get, Path: "/tproxy", Summary: "读取透明代理设置", Response: typ[settings.TProxy]()},
	{ID: EpTProxyPut, Method: put, Path: "/tproxy", Summary: "保存透明代理设置", Request: typ[settings.TProxy](), Response: typ[settings.TProxy]()},

	// ---- 规则页与真实路由诊断(internal/diagnose) ----------------------------
	{ID: EpRulesLookup, Method: post, Path: "/rules/lookup", Summary: "推算域名 / IP / 关键字命中的规则与出口", Request: typ[model.RuleLookupRequest](), Response: typ[model.RouteTrace]()},
	{ID: EpRouteDiagnose, Method: post, Path: "/diagnose/route", Summary: "真实路由诊断（面板自测 / 模拟终端 / 内核诊断）", Request: typ[model.DiagnoseRequest](), Response: typ[model.RouteDiagnosis]()},
}
