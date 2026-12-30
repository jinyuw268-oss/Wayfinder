// 本文件由 tools/apigen 生成，请勿手改（go run ./tools/apigen）。
// 契约文件：改动需同步 contracts.lock。
/* eslint-disable */

/**
 * 设置变更下发到内核的方式。
 *
 * - `none`:无需下发(内核未运行或配置无变化)
 * - `hot_replace`:运行中替换出站,不重启内核
 * - `redeploy`:重新生成配置并重启内核
 */
export type ApplyMode = 'none' | 'hot_replace' | 'redeploy'
export const applyModeValues: readonly ApplyMode[] = ['none', 'hot_replace', 'redeploy'] as const

/** 一次下发的结果。 */
export interface ApplyResult {
  mode: ApplyMode
  ok: boolean
  durationMs: number
  /** 热替换时新增 / 替换 / 删除的出站标签。 */
  created?: string[]
  replaced?: string[]
  removed?: string[]
  error?: ErrorInfo
}

/** 鉴权状态(免鉴权接口):前端据此决定进入设置密码页、登录页还是主界面。 */
export interface AuthState {
  passwordSet: boolean
  authenticated: boolean
  /** 登录失败过多被锁定时的解锁时间。 */
  lockedUntil?: string
}

/** 定时自动更新设置(订阅、规则集共用)。 */
export interface AutoUpdate {
  enabled: boolean
  mode: UpdateMode
  /** 每天更新的本地时刻 "HH:MM"(按面板时区)。 */
  at?: string
  intervalMin?: number
}

/** 开关开机自启。 */
export interface AutostartRequest {
  enabled: boolean
}

/** 导出备份。 */
export interface BackupExportRequest {
  include: BackupScope
}

/** 备份文件内容。Settings 为 settings.Document 去掉鉴权信息后的 JSON。 */
export interface BackupFile {
  format: string
  version: number
  createdAt: string
  include: BackupScope
  settings: unknown
}

/** 恢复备份。 */
export interface BackupImportRequest {
  mode: ImportMode
  file: BackupFile
}

/** 恢复结果:各部分导入 / 跳过的条数。 */
export interface BackupImportResult {
  imported: Record<string, number>
  skipped?: Record<string, number>
  apply?: ApplyResult
}

/**
 * 备份里按勾选包含的部分。节点组、目标分流、DNS、透明代理、测速设置、内核设置(管理接口密钥置空)
 * 与面板设置总是包含;鉴权数据永不包含。
 */
export interface BackupScope {
  /** 订阅,连同依附于订阅的订阅分享。 */
  subscriptions: boolean
  chains: boolean
  terminals: boolean
  sharedServers: boolean
}

/**
 * 链式代理:Hops[0] 是第一跳(先连上它),最后一个是出口;每一跳经前一跳拨号。
 * 内核里链以 Name 为出站标签,跳点按名字指向当前对象,替换某一跳不需要重启内核。
 */
export interface Chain {
  id: string
  name: string
  enabled: boolean
  hops: MemberRef[]
  /** 线路标记,与节点组共用编号。创建时由服务端分配。 */
  mark?: LineMark
}

/** conflicting_service 的 detail:需要先停用的服务。 */
export interface ConflictDetail {
  services: ConflictService[]
}

/** 会与本面板冲突的其他代理工具(如 OpenClash、PassWall)。 */
export interface ConflictService {
  /** 服务名(init 脚本名或进程名)。 */
  name: string
  running: boolean
  /** 是否开机自启。 */
  enabled: boolean
}

/** 一条活动连接(来自内核连接表)。 */
export interface Connection {
  id: string
  /** tcp / udp。 */
  network: string
  /** 入站标签,如透明代理入口、共享网络服务。 */
  inbound?: string
  sourceIp: string
  sourcePort: number
  /** 目标域名(嗅探或 FakeIP 找回),没有时为空。 */
  host?: string
  destinationIp?: string
  destinationPort: number
  /** 命中的规则与参数,内核原样给出。 */
  rule?: string
  rulePayload?: string
  /** 出站链,从最终节点到最外层的组(与内核顺序一致)。 */
  chain?: string[]
  /** 最终出口节点名(Chain 的第一个)。 */
  exit?: string
  uploadBytes: number
  downloadBytes: number
  start: string
}

/** 连接表快照。 */
export interface ConnectionsSnapshot {
  uploadTotalBytes: number
  downloadTotalBytes: number
  connections: Connection[]
  at: string
}

/** 网络检测的一项:经哪个出口访问哪个测速地址,结果如何。 */
export interface ConnectivityCheck {
  /** 测速地址;Host 是其中的主机名。 */
  url: string
  host: string
  /** 经过的出口(内核出站标签);代理一项在内核没运行或没读到内核的默认出口时为空。 */
  exit?: string
  /** 出口是组时,从出口起沿各级组当前的选择展开到实际出站,如 ["自动选择", "香港 01"];出口不是组时为空。 */
  chain?: string[]
  /**
   * 出口展开停在一个还没有当前选择的组上时为这个组的名字,其余情况省略:内核刚启动或刚热替换出站后,
   * 自动择优组首轮测速完成前没有选择,Chain 只展开到这个组。可达与不可达都可能带它;带它的结果是过渡状态,不在 60 秒内复用。
   */
  unselectedGroup?: string
  /** 可达:内核测速成功,且应答状态码在可接受范围内(内核不具备 expected_status 能力时不判状态码)。 */
  ok: boolean
  /** 可达时的延迟(毫秒,最小 1)。 */
  delayMs?: number
  /** 状态码不符时的应答状态码。 */
  statusCode?: number
  /** 不可达的原因分类;Reason 是不可达的原因摘要(内核原文或面板的错误信息),只用于展示。可达时两者都省略。 */
  failure?: ConnectivityFailure
  reason?: string
}

/**
 * 网络检测一项不可达的原因分类;原文见 ConnectivityCheck.Reason。
 *
 * - `kernel_not_running`:内核没在运行
 * - `not_supported`:当前内核做不了这项检测(如不支持 http:// 测速地址、没有给出默认出口)
 * - `timeout`:超时:内核测速超时,或等测速名额、等内核应答超时
 * - `unexpected_status`:应答状态码不在可接受范围内
 * - `failed`:内核报告测速失败(连不上、握手出错等)
 * - `error`:面板这边出错(读不到内核、内核拒绝请求、测速设置不合法等)
 */
export type ConnectivityFailure = 'kernel_not_running' | 'not_supported' | 'timeout' | 'unexpected_status' | 'failed' | 'error'
export const connectivityFailureValues: readonly ConnectivityFailure[] = ['kernel_not_running', 'not_supported', 'timeout', 'unexpected_status', 'failed', 'error'] as const

/** 网络检测结果。 */
export interface ConnectivityReport {
  /** 国内测速地址经内核的直连出站(direct)。 */
  direct: ConnectivityCheck
  /** 全局测速地址经内核的默认出口(内核配置的 route.final,即目标分流的兜底出口)。 */
  proxy: ConnectivityCheck
  /** 这次检测得出结果的时刻;Cached 为 true 表示结果取自缓存(60 秒内的上一次检测)。 */
  checkedAt: string
  cached?: boolean
}

/** 网络检测请求。 */
export interface ConnectivityRequest {
  /** 为 true 时不用缓存的结果,重新检测;同一时刻已有检测在进行时仍并入它。 */
  force?: boolean
}

/**
 * 一次域名查询由哪类 DNS 回答。
 *
 * - `direct`:直连 DNS
 * - `proxy`:代理 DNS(经出口)
 * - `fakeip`:FakeIP
 * - `cache`:命中缓存
 * - `system`:路由器系统 DNS(dnsmasq 等)
 * - `none`:目标是 IP,无需查询
 * - `rewrite`:DNS 改写:按设置直接回答,不查询上游
 */
export type DNSResolverKind = 'direct' | 'proxy' | 'fakeip' | 'cache' | 'system' | 'none' | 'rewrite'
export const dnsResolverKindValues: readonly DNSResolverKind[] = ['direct', 'proxy', 'fakeip', 'cache', 'system', 'none', 'rewrite'] as const

/** 一条 DNS 改写(为域名自定义应答):查询的域名命中时直接回答设定的地址,不再查询上游。 */
export interface DNSRewrite {
  /** 域名,不带通配符;要连子域名一起改写时匹配方式选 suffix。 */
  domain: string
  match: DNSRewriteMatch
  /** 回答的 IPv4 / IPv6 地址,至少一个。 */
  addresses: string[]
  enabled: boolean
}

/**
 * DNS 改写匹配域名的方式。
 *
 * - `exact`:只匹配这个域名
 * - `suffix`:匹配这个域名和它的所有子域名
 */
export type DNSRewriteMatch = 'exact' | 'suffix'
export const dnsRewriteMatchValues: readonly DNSRewriteMatch[] = ['exact', 'suffix'] as const

/**
 * 一个 DNS 上游,地址写法:
 * "223.5.5.5"(UDP)、"tcp://1.1.1.1"、"tls://dns.google"、"https://1.1.1.1/dns-query"、
 * "quic://dns.adguard-dns.com"、"h3://dns.google/dns-query"、"dhcp://auto"、"local"。
 */
export interface DNSServer {
  address: string
  /** 代理 DNS 经哪个出口查询;直连 DNS 为空。 */
  exit?: MemberRef
}

/** 设置(internal/dns)。 */
export interface DNSSettings {
  proxyServers: DNSServer[]
  directServers: DNSServer[]
  /** 只用于查询节点服务器域名的 DNS(订阅开了 NodeDNS 时使用),不混入普通网站与局域网查询。 */
  nodeServers?: DNSServer[]
  fakeip: FakeIP
  /** 在防火墙层把局域网 DNS 劫持进内核。 */
  hijack: boolean
  /** prefer_ipv4 / prefer_ipv6 / ipv4_only / ipv6_only。 */
  strategy: string
  /** 直连应答在回复前写入放行集(需要内核 direct_answer 能力)。 */
  directAnswer: boolean
  /** DNS 改写,按顺序取第一条命中的启用条目;排在其余 DNS 规则之前。 */
  rewrites?: DNSRewrite[]
}

/** 路径中的 DNS 一步。 */
export interface DNSStep {
  resolver: DNSResolverKind
  /** 实际回答的服务器标签或地址(不含凭据)。 */
  server?: string
  /**
   * 应答记录,每条写成「<记录类型> <值>」,如 "A 93.184.216.34"、"AAAA 2001:db8::1"、
   * "CNAME edge.example.net"(域名末尾不带点);记录类型只有 A、AAAA、CNAME。
   */
  answers?: string[]
  durationMs?: number
  error?: ErrorInfo
}

/**
 * 真实路由诊断访问目标用的 HTTP 方法。
 *
 * - `GET`:默认
 */
export type DiagnoseMethod = 'GET' | 'HEAD'
export const diagnoseMethodValues: readonly DiagnoseMethod[] = ['GET', 'HEAD'] as const

/**
 * 真实路由诊断的发起方式。
 *
 * - `self`:面板自测:从路由器本机发起
 * - `virtual_client`:模拟局域网终端:临时虚拟终端经 DHCP 入网后发起
 * - `kernel`:内核诊断:经内核回环入站发起
 */
export type DiagnoseMode = 'self' | 'virtual_client' | 'kernel'
export const diagnoseModeValues: readonly DiagnoseMode[] = ['self', 'virtual_client', 'kernel'] as const

/** 真实路由诊断请求。 */
export interface DiagnoseRequest {
  /** 域名、IP 或完整 URL;只给主机名时按 https:// 访问。 */
  target: string
  mode: DiagnoseMode
  /** 访问方法,不给时按 GET。 */
  method?: DiagnoseMethod
}

/** 诊断信息导出(已去掉密码、密钥、节点与订阅地址)。 */
export interface DiagnosticsBundle {
  generatedAt: string
  panel: PanelMeta
  kernel: KernelStatus
  /** 去敏后的设置。 */
  settings: unknown
  /** 去敏后的内核配置。 */
  kernelConfig?: unknown
  logs?: LogEntry[]
  /** 系统信息键值(OpenWrt 版本、内核版本、内存、磁盘等)。 */
  system?: Record<string, string>
}

/** 清空直连应答放行集的结果。 */
export interface DirectAnswerClearResult {
  /** 直连应答放行是否开启;未开启时什么都不做。 */
  enabled: boolean
  /** 已清空的集合名。 */
  flushed?: string[]
  /** 已按进程特征通知重读缓存的进程(如 "dnsmasq[1234]")。 */
  signaled?: string[]
  /** 失败步骤的原因;不影响其余步骤。 */
  errors?: string[]
}

/**
 * 透明代理入口对目标的判定。
 *
 * - `kernel`:进内核
 * - `bypass`:入口旁路,不进内核
 */
export type EntryDecision = 'kernel' | 'bypass'
export const entryDecisionValues: readonly EntryDecision[] = ['kernel', 'bypass'] as const

/**
 * 透明代理入口模式。
 *
 * - `whitelist`:EntryWhitelist 入口白名单:只有命中「需要进内核」名单的目标进内核,其余在入口直接放行。
 * - `blacklist`:EntryBlacklist 入口黑名单:除命中旁路名单的目标外都进内核。
 */
export type EntryMode = 'whitelist' | 'blacklist'
export const entryModeValues: readonly EntryMode[] = ['whitelist', 'blacklist'] as const

/** 路径中的入口一步。 */
export interface EntryStep {
  decision: EntryDecision
  /** 进内核的方式:auto_redirect / tun;旁路时为空。 */
  via?: TProxyMode
  /** 判定依据的地址集合名(如旁路集合),没有时为空。 */
  matchedSet?: string
}

/** 错误响应体。 */
export interface ErrorBody {
  error: ErrorInfo | null
}

/**
 * 统一错误码。HTTP 状态码由错误码唯一决定(见 HTTPStatus)。
 *
 * - `bad_request`:400 请求参数或请求体不合法;能指出出错字段时 detail 为 FieldDetail
 * - `unauthorized`:401 未登录、会话失效或密码错误
 * - `forbidden`:403 缺少客户端标识头、跨站请求等
 * - `not_found`:404 对象不存在
 * - `conflict`:409 名称重复、仍被引用、状态不允许等
 * - `conflicting_service`:409 检测到其他代理工具在运行,detail 为 ConflictDetail
 * - `payload_too_large`:413 请求体超过该接口上限
 * - `too_many_requests`:429 节流或锁定中,detail 为 RetryDetail
 * - `internal`:500 未预期的内部错误(不带堆栈与凭据)
 * - `not_implemented`:501 接口尚未接上实现(桩),detail 为 NotImplementedDetail
 * - `not_supported`:501 当前内核或环境不具备该能力
 * - `kernel_unreachable`:502 内核管理接口不可达
 * - `kernel_rejected`:502 内核管理接口返回非 2xx,detail 带内核状态码与原文摘要
 * - `unavailable`:503 依赖的模块未就绪(未接线、内核未运行等)
 * - `timeout`:504 等待内核或外部资源超时
 */
export type ErrorCode = 'bad_request' | 'unauthorized' | 'forbidden' | 'not_found' | 'conflict' | 'conflicting_service' | 'payload_too_large' | 'too_many_requests' | 'internal' | 'not_implemented' | 'not_supported' | 'kernel_unreachable' | 'kernel_rejected' | 'unavailable' | 'timeout'
export const errorCodeValues: readonly ErrorCode[] = ['bad_request', 'unauthorized', 'forbidden', 'not_found', 'conflict', 'conflicting_service', 'payload_too_large', 'too_many_requests', 'internal', 'not_implemented', 'not_supported', 'kernel_unreachable', 'kernel_rejected', 'unavailable', 'timeout'] as const

/**
 * 统一错误封装:接口响应体为 {"error": {code, message, detail?}}。
 * message 是给人看的简短原因(中文),detail 是结构化补充,不得含堆栈、密码、密钥、订阅地址。
 */
export interface ErrorInfo {
  code: ErrorCode
  message: string
  detail?: unknown
}

/**
 * 事件流里的事件类型。
 *
 * - `kernel.state`:data: KernelStatus
 * - `apply.done`:data: ApplyResult
 * - `subscription.refreshed`:data: RefreshResult
 * - `probe.done`:data: ProbeAccepted(本轮完成的对象)
 * - `failover.switched`:data: GroupView
 * - `settings.changed`:data: SettingsChange
 * - `tproxy.degraded`:data: TransparentProxyStatus
 */
export type EventType = 'kernel.state' | 'apply.done' | 'subscription.refreshed' | 'probe.done' | 'failover.switched' | 'settings.changed' | 'tproxy.degraded'
export const eventTypeValues: readonly EventType[] = ['kernel.state', 'apply.done', 'subscription.refreshed', 'probe.done', 'failover.switched', 'settings.changed', 'tproxy.degraded'] as const

/** 路径中的出口一步。 */
export interface ExitStep {
  exit: MemberRef
  exitName?: string
  /** 实际经过的出站链,从组到最终节点,如 ["Google","自动选择","香港 01"]。 */
  chain?: string[]
  /** 真实访问得到的状态码(只有真实路由诊断有)。 */
  httpStatus?: number
  delayMs?: number
  error?: ErrorInfo
}

/** 故障转移组的一个页签;页签按数组顺序为优先级,当前页签不通才切到下一个。 */
export interface FailoverLane {
  name?: string
  mode: LaneMode
  members: GroupMembers
}

/** 设置。 */
export interface FakeIP {
  enabled: boolean
  inet4Range?: string
  inet6Range?: string
}

/** bad_request 的 detail:出错字段的 JSON 路径,如 "entries[2].match.domains[0]"。 */
export interface FieldDetail {
  field: string
}

/** 节点组配置。 */
export interface Group {
  id: string
  name: string
  type: GroupType
  /** urltest / selector 的成员;failover 用 Lanes。 */
  members: GroupMembers
  /** 故障转移页签,至少两个且各含一个有效成员。 */
  lanes?: FailoverLane[]
  probe: ProbeParams
  /** 线路标记。创建时由服务端分配,不采用客户端提交的值。直连与拒绝不使用本标记。 */
  mark?: LineMark
  /** 不在代理页展示(仍可被引用)。 */
  hidden?: boolean
}

/** 组成员的运行时视图。 */
export interface GroupMemberView {
  ref: MemberRef
  name: string
  /** 成员类型:节点协议或组类型,直连 / 拒绝为 direct / reject。 */
  type: string
  probe: NodeProbe
  selected: boolean
  /** 节点成员的倍率。非节点成员省略。 */
  rate?: NodeRate
}

/** 组成员。最终成员 = Refs(按序)+ 动态模式下筛出的节点(按订阅顺序与节点顺序)。 */
export interface GroupMembers {
  mode: MemberMode
  refs?: MemberRef[]
  /** 动态模式的来源订阅;为空表示全部订阅。 */
  subscriptionIds?: string[]
  /** 动态模式按节点显示名筛选的正则(RE2 语法),为空不筛。 */
  include?: string
  exclude?: string
  /** 倍率上限。省略表示不设上限;设了则须大于 0 且不超过 100,等于上限的节点保留。 */
  maxRate?: number
  /** 为真时去掉未标明倍率的节点。默认关。 */
  excludeUnmarked?: boolean
}

/**
 * 节点组类型。
 *
 * - `urltest`:按延迟自动择优(内核执行)
 * - `selector`:手动选择
 * - `failover`:故障转移:按页签优先级切换(面板调度,内核里是 selector)
 */
export type GroupType = 'urltest' | 'selector' | 'failover'
export const groupTypeValues: readonly GroupType[] = ['urltest', 'selector', 'failover'] as const

/** 组的运行时视图(代理页)。 */
export interface GroupView {
  id: string
  name: string
  type: GroupType
  /** 内核当前选中的成员显示名;内核未运行时为空。 */
  now?: string
  members: GroupMemberView[]
  /**
   * 故障转移当前生效的页签序号(从 0 起)。
   * 缺失 = 生效页签未知:内核没报该组(含内核未运行),或该组当前成员不在它的成员列表里。
   */
  activeLane?: number
  /** 生效的测速参数(已合并全局设置)。 */
  probe: ProbeParams
  alive: number
  total: number
  /**
   * 本次因倍率上限或「排除未标明」而未进入成员列表的节点数。名称规则拿掉的不计入。
   * 故障转移的成员列表是各页签按顺序合并、按显示名去重,不是只含当前生效页签。
   * 计数是各页签拿掉的个数相加,同一个节点在两个页签里都被拿掉时计两次。
   */
  excludedByRate?: number
}

/** 健康检查响应(免鉴权,不带版本与路径信息)。 */
export interface Health {
  ok: boolean
}

/**
 * 恢复备份的方式。
 *
 * - `replace`:替换:备份里包含的部分整体覆盖现有设置
 * - `append`:追加:列表类对象追加,重名的跳过
 */
export type ImportMode = 'replace' | 'append'
export const importModeValues: readonly ImportMode[] = ['replace', 'append'] as const

/**
 * 内核操作。
 *
 * - `restart`:必须真正重启进程并按当前设置重新生成配置
 * - `deploy`:按当前设置重新生成配置并应用
 */
export type KernelAction = 'start' | 'stop' | 'restart' | 'deploy'
export const kernelActionValues: readonly KernelAction[] = ['start', 'stop', 'restart', 'deploy'] as const

/** 内核构建方式(展示用)。 */
export interface KernelBuild {
  goVersion?: string
  cgo: boolean
  static: boolean
  tags?: string[]
}

/**
 * 内核能力。上游内核不具备的扩展能力由版本或接口探测得出,功能按能力降级。
 *
 * - `hot_replace_outbounds`:PUT /wayfinder/outbounds 运行中替换出站
 * - `probe_queue`:GET /wayfinder/probes 测速排队状态
 * - `memory_rss`:/memory 带 rss 字段
 * - `expected_status`:测速接口与 urltest 支持可接受状态码
 * - `http_probe`:测速接受原样的 http:// 地址
 * - `direct_answer`:直连应答在回复前写入放行集
 * - `pass_mark`:透明代理规则识别放行位
 * - `force_source`:直连不进内核时,出口或拒绝策略的来源仍进内核
 * - `exact_uid`:本机输出逐个匹配两个专用服务账户
 */
export type KernelCapability = 'hot_replace_outbounds' | 'probe_queue' | 'memory_rss' | 'expected_status' | 'http_probe' | 'direct_answer' | 'pass_mark' | 'force_source' | 'exact_uid'
export const kernelCapabilityValues: readonly KernelCapability[] = ['hot_replace_outbounds', 'probe_queue', 'memory_rss', 'expected_status', 'http_probe', 'direct_answer', 'pass_mark', 'force_source', 'exact_uid'] as const

/** 当前设置生成的内核配置(已抹去密钥、密码、订阅地址等敏感值)。 */
export interface KernelConfigPreview {
  generatedAt: string
  /** 配置 JSON 原文。 */
  config: unknown
}

/** 一次内核操作的结果。失败时 Error 给出原因;部署失败已自动回退直连时 FallbackToDirect 为 true。 */
export interface KernelOperation {
  action: KernelAction
  ok: boolean
  startedAt: string
  durationMs: number
  fallbackToDirect: boolean
  error?: ErrorInfo
}

/** kernel_rejected 的 detail:内核返回的状态码与原文摘要(截到 300 字)。 */
export interface KernelRejectedDetail {
  status: number
  body?: string
}

/** 内核运行设置(internal/kernel)。 */
export interface KernelSettings {
  autostart: boolean
  /** 内核日志级别:debug / info / warn / error。 */
  logLevel: string
  /** 内核管理接口监听地址(只听回环)。 */
  clashApiListen: string
  /**
   * 内核管理接口密钥,首次启动随机生成。
   * 敏感值：接口响应里为空或占位值。
   */
  clashApiSecret: string
  /** 回环混合入站端口,供面板经内核发起诊断与拉取。 */
  localInboundPort: number
  /** 内核 DNS 入站端口(供 dnsmasq 转发)。 */
  dnsInboundPort: number
}

/** 内核进程状态。 */
export type KernelState = 'stopped' | 'starting' | 'running' | 'stopping' | 'failed'
export const kernelStateValues: readonly KernelState[] = ['stopped', 'starting', 'running', 'stopping', 'failed'] as const

/** 内核运行状态。 */
export interface KernelStatus {
  state: KernelState
  /** 内核版本串(去掉程序名前缀),未运行时为最近一次读到的值。 */
  version?: string
  pid?: number
  startedAt?: string
  uptimeSec?: number
  /** 开机自启。 */
  autostart: boolean
  capabilities: KernelCapability[]
  transparentProxy: TransparentProxyStatus
  build?: KernelBuild
  lastOperation?: KernelOperation
  /** 处于 failed 时的原因。 */
  error?: ErrorInfo
}

/** 局域网终端及其当前生效的策略。 */
export interface LanClient {
  ip: string
  mac?: string
  hostname?: string
  source: LanClientSource
  lastSeen?: string
  /** 命中的终端策略;为空表示落目标分流。 */
  policyId?: string
  policyName?: string
  /** 生效的动作;未命中时为空。 */
  mode?: TerminalMode
  /** Mode 为 exit 时出口的显示名。 */
  exitName?: string
  /** 严格设备只走独立网关，其状态在严格代理设备列表查看。 */
  strictDeviceId?: string
}

/** 局域网终端信息的来源。 */
export type LanClientSource = 'dhcp' | 'arp'
export const lanClientSourceValues: readonly LanClientSource[] = ['dhcp', 'arp'] as const

/**
 * 故障转移页签内挑节点的方式。
 *
 * - `auto`:页签内按测速自动择优
 * - `manual`:页签内在代理页手动选择
 */
export type LaneMode = 'auto' | 'manual'
export const laneModeValues: readonly LaneMode[] = ['auto', 'manual'] as const

/**
 * 线路标记。Color 为 0–11,0 是合法颜色,不能省略。Number 从 1 起,节点组与链式代理共用。
 * 新建取两边都还没用到的最小正整数,删掉的编号可以再发给新建对象;已有对象的编号保持不变。
 */
export interface LineMark {
  color: number
  number: number
}

/** 一条日志。 */
export interface LogEntry {
  time: string
  level: LogLevel
  source: LogSource
  message: string
}

/** 日志级别(与内核管理接口的级别一致)。 */
export type LogLevel = 'debug' | 'info' | 'warning' | 'error'
export const logLevelValues: readonly LogLevel[] = ['debug', 'info', 'warning', 'error'] as const

/** 日志来源。 */
export type LogSource = 'kernel' | 'panel'
export const logSourceValues: readonly LogSource[] = ['kernel', 'panel'] as const

/** 登录。 */
export interface LoginRequest {
  password: string
}

/** 内核内存样本。展示优先用 RSSBytes,并保留 InuseBytes 的语义。 */
export interface MemSample {
  rssBytes?: number
  inuseBytes: number
  oslimitBytes?: number
  source: MemSource
  at: string
}

/**
 * 内存数值的口径。
 *
 * - `rss`:内核进程常驻内存(优先采用)
 * - `inuse`:Go 运行时在用内存(拿不到 RSS 时)
 */
export type MemSource = 'rss' | 'inuse'
export const memSourceValues: readonly MemSource[] = ['rss', 'inuse'] as const

/**
 * 组成员的取法。
 *
 * - `static`:只用 Refs 列出的成员
 * - `dynamic`:Refs 之后再按订阅与名称规则自动收入节点
 */
export type MemberMode = 'static' | 'dynamic'
export const memberModeValues: readonly MemberMode[] = ['static', 'dynamic'] as const

/** 对节点 / 组 / 链 / 直连 / 拒绝的引用;按 id 引用,改名不失效。 */
export interface MemberRef {
  kind: RefKind
  id?: string
}

/** 订阅预览中的一条节点。 */
export interface NodePreview {
  node: ProxyNode
  state: NodePreviewState
  /** 节点在订阅里的原始名(停用 / 恢复时按它登记)。 */
  rawName: string
  /** 不支持或被过滤的原因摘要。 */
  reason?: string
}

/**
 * 订阅预览里节点的去向。
 *
 * - `kept`:有效,会进入节点列表
 * - `excluded`:被订阅的包含 / 排除规则过滤
 * - `disabled`:用户手动停用
 * - `unsupported`:协议或参数当前内核不支持
 */
export type NodePreviewState = 'kept' | 'excluded' | 'disabled' | 'unsupported'
export const nodePreviewStateValues: readonly NodePreviewState[] = ['kept', 'excluded', 'disabled', 'unsupported'] as const

/** 最近一次测速结果。 */
export interface NodeProbe {
  status: NodeStatus
  /** 成功时的延迟(毫秒,最小 1)。 */
  delayMs?: number
  /** 应答状态码(状态码不符时有值)。 */
  statusCode?: number
  /** 失败原因摘要(内核原文截短),只用于展示。 */
  reason?: string
  testedAt?: string
}

/** 一个节点的倍率。未标明时省略 Value。 */
export interface NodeRate {
  status: RateStatus
  value?: number
}

/**
 * 节点(或组成员)最近一次测速的语义状态,自上而下取第一条命中:
 * testing(测速中)→ unexpected(状态码不符)→ failed(失败)→ slow(延迟偏高)→ ok(良好)→ untested(未测)。
 */
export type NodeStatus = 'testing' | 'unexpected' | 'failed' | 'slow' | 'ok' | 'untested'
export const nodeStatusValues: readonly NodeStatus[] = ['testing', 'unexpected', 'failed', 'slow', 'ok', 'untested'] as const

/**
 * 节点协议,取值与内核出站(或 endpoint)类型同名。
 *
 * - `wireguard`:内核里是 endpoint,不是 outbound
 */
export type NodeType = 'shadowsocks' | 'vmess' | 'vless' | 'trojan' | 'hysteria' | 'hysteria2' | 'tuic' | 'anytls' | 'shadowtls' | 'wireguard' | 'socks' | 'http' | 'ssh'
export const nodeTypeValues: readonly NodeType[] = ['shadowsocks', 'vmess', 'vless', 'trojan', 'hysteria', 'hysteria2', 'tuic', 'anytls', 'shadowtls', 'wireguard', 'socks', 'http', 'ssh'] as const

/** not_implemented 的 detail:哪个接口还没接上实现。 */
export interface NotImplementedDetail {
  endpoint: string
}

/** 按 id 列表重排对象。 */
export interface OrderRequest {
  ids: string[]
}

/** 概览页数据。 */
export interface OverviewSnapshot {
  kernel: KernelStatus
  traffic?: TrafficSample
  memory?: MemSample
  connections: number
  probes: ProbeQueueStatus
  /** 面板进程运行时长。 */
  panelUptimeSec: number
  /** 某项数据读不到时的原因(键为 traffic / memory / connections / probes),对应字段为空。 */
  errors?: Record<string, ErrorInfo>
}

/** 事件。前端收到后按类型刷新对应数据,不必轮询。 */
export interface PanelEvent {
  type: EventType
  at: string
  data?: unknown
}

/**
 * 界面字体。只用系统字体栈,不随产品分发字体文件。
 *
 * - `system`:系统无衬线
 * - `serif`:系统衬线
 * - `mono`:系统等宽
 */
export type PanelFont = 'system' | 'serif' | 'mono'
export const panelFontValues: readonly PanelFont[] = ['system', 'serif', 'mono'] as const

/** 面板构建信息与运行时信息。 */
export interface PanelMeta {
  version: string
  commit?: string
  buildTime?: string
  goVersion: string
  /** 面板进程启动时间。 */
  startedAt: string
  /**
   * 面板实际生效的时区(IANA 名,如 "Asia/Shanghai"、"UTC"):面板设置里的时区;留空(跟随系统)或本机没有
   * 该时区数据时为路由器的系统时区。订阅与规则集每天定点更新按它计算,界面上的时间也按它显示。系统时区没有名字时
   * 为空,界面这时按浏览器所在设备的时区显示。
   */
  timeZone?: string
}

/** 面板设置(internal/backup)。 */
export interface PanelSettings {
  /** 界面字体。 */
  font: PanelFont
  /** 界面配色。 */
  theme: PanelTheme
  /** IANA 时区名;空表示用系统时区。 */
  timeZone?: string
  /** 概览上检测的常用网站,最多 8 个。用户清空后保持空列表,不再填回缺省。 */
  sites?: WatchSite[]
}

/**
 * 界面配色。
 *
 * - `system`:随系统亮 / 暗切换
 * - `light`:浅色
 * - `dark`:深色
 */
export type PanelTheme = 'system' | 'light' | 'dark'
export const panelThemeValues: readonly PanelTheme[] = ['system', 'light', 'dark'] as const

/** 修改访问密码。 */
export interface PasswordChange {
  currentPassword: string
  newPassword: string
}

/** 首次设置访问密码。 */
export interface PasswordSetup {
  password: string
}

/** 按端口筛选:哪些端口的连接直连出去(仍经过内核,见 PortFilterMode)。 */
export interface PortFilter {
  mode: PortFilterMode
  /** 端口与端口段,如 "80,443,8000-8100"。 */
  ports?: string
}

/**
 * 按端口筛选的方式。上游内核不能按端口在透明代理入口放行,筛选由内核的路由规则实现:
 * 筛出的连接经路由规则直连出去,仍经过内核,只是不走代理;这条规则排在目标分流条目之前。
 *
 * - `all`:全部端口按目标分流
 * - `whitelist`:只有所列端口按目标分流,其余端口的连接经路由规则直连出去(仍经过内核)
 * - `blacklist`:所列端口的连接经路由规则直连出去(仍经过内核),其余按目标分流
 */
export type PortFilterMode = 'all' | 'whitelist' | 'blacklist'
export const portFilterModeValues: readonly PortFilterMode[] = ['all', 'whitelist', 'blacklist'] as const

/** 测速已受理(202),结果经 GET /proxies 或事件流查看。 */
export interface ProbeAccepted {
  /** 本次受理的对象 id;同参数的测速仍在进行时不重复发起,但照常列出。 */
  started: string[]
}

/** 测速参数;零值字段表示沿用全局测速设置(settings.Probe)。 */
export interface ProbeParams {
  url?: string
  /** 可接受状态码,写法如 "204"、"200-299"、"200-299/302";空表示任意应答都算通。 */
  acceptStatus?: string
  timeoutMs?: number
  /** 自动择优组的检查间隔。 */
  intervalSec?: number
  /** 自动择优组的切换容差。 */
  toleranceMs?: number
}

/**
 * 测速优先级。所有测速共用一份并发额度与最小间隔,critical / interactive 有保留名额。
 *
 * - `critical`:故障转移复查、正在使用的节点复查
 * - `interactive`:用户在界面上发起的测速
 * - `background`:定时后台测速
 */
export type ProbePriority = 'critical' | 'interactive' | 'background'
export const probePriorityValues: readonly ProbePriority[] = ['critical', 'interactive', 'background'] as const

/** 测速排队状态。 */
export interface ProbeQueueStatus {
  running: number
  queued: number
  critical: QueueCounts
  interactive: QueueCounts
  background: QueueCounts
  /** 内核自身的测速排队(需要 probe_queue 能力),原样转出。 */
  kernel?: unknown
}

/**
 * 发起测速。URL / AcceptStatus / TimeoutMs 为空时按组参数或全局设置。
 * 接口发起的测速一律按 interactive 排队,Priority 只供模块之间调用时指定。
 */
export interface ProbeRequest {
  scope: ProbeScope
  /** 组 / 节点 / 链的 id;Scope 为 all 时为空。 */
  target?: string
  url?: string
  acceptStatus?: string
  timeoutMs?: number
  priority?: ProbePriority
}

/**
 * 测速范围。
 *
 * - `all`:全部组
 * - `group`:一个组的全部成员
 * - `node`:单个节点
 * - `chain`:单条链式代理(延迟含一次拨号链路)
 */
export type ProbeScope = 'all' | 'group' | 'node' | 'chain'
export const probeScopeValues: readonly ProbeScope[] = ['all', 'group', 'node', 'chain'] as const

/** 全局测速与调度设置(internal/probe)。 */
export interface ProbeSettings {
  /** 测速地址(节点与组测速、网络检测的代理一项);DomesticURL 国内测速地址(网络检测的直连一项,经直连出站访问)。 */
  url: string
  domesticUrl: string
  acceptStatus?: string
  timeoutMs: number
  /** 全部测速共用的并发额度;ReservedCritical / ReservedInteractive 为前两档保留的名额。 */
  concurrency: number
  reservedCritical: number
  reservedInteractive: number
  /** 相邻两次发起测速的最小间隔。 */
  minIntervalMs: number
  /** 延迟达到它判为「延迟偏高」。 */
  slowThresholdMs: number
  /** 正在使用的节点测速失败后,隔多久复查。 */
  recheckDelaySec: number
  /** 后台定时测速间隔;0 表示不做后台测速。 */
  backgroundIntervalSec: number
}

/** 代理页数据:组(按配置顺序)与全部节点。 */
export interface ProxiesView {
  groups: GroupView[]
  nodes: ProxyNode[]
  /** 读到了内核里各组的当前状态;为 false 时 Now / 选中状态 / 生效页签不可用,原因见 KernelError。 */
  kernelRunning: boolean
  /**
   * KernelRunning 为 false 时读取内核失败的原因:内核未运行或模块未接线为 unavailable,
   * 管理接口不可达为 kernel_unreachable,返回非 2xx 为 kernel_rejected,等待应答超时为 timeout。
   */
  kernelError?: ErrorInfo
}

/** 节点的展示视图,不含服务器凭据。 */
export interface ProxyNode {
  /** 面板内稳定标识:订阅 id 与节点在订阅里的原始名决定,改名前缀不影响它。 */
  id: string
  /** 显示名,同时是内核里的出站标签(全局唯一)。 */
  name: string
  type: NodeType
  /** 来源订阅;手动或本地导入的节点所属的内联订阅也有 id。 */
  subscriptionId: string
  udp: boolean
  probe: NodeProbe
  /** 由显示名识别的倍率,不写入设置。手动节点也识别;订阅关掉识别时,该订阅的节点为未标明。 */
  rate?: NodeRate
}

/** 一个优先级的排队数。 */
export interface QueueCounts {
  running: number
  queued: number
}

/**
 * 倍率有没有从显示名里识别出来。
 *
 * - `marked`:标明,Value 有效
 * - `unmarked`:未标明
 */
export type RateStatus = 'marked' | 'unmarked'
export const rateStatusValues: readonly RateStatus[] = ['marked', 'unmarked'] as const

/**
 * 引用对象的种类。
 *
 * - `node`:节点(Node.ID)
 * - `group`:节点组(Group.ID)
 * - `chain`:链式代理(Chain.ID)
 * - `direct`:直连,ID 为空
 * - `reject`:拒绝,ID 为空
 */
export type RefKind = 'node' | 'group' | 'chain' | 'direct' | 'reject'
export const refKindValues: readonly RefKind[] = ['node', 'group', 'chain', 'direct', 'reject'] as const

/** 一次订阅刷新的结果。 */
export interface RefreshResult {
  subscriptionId: string
  ok: boolean
  nodeCount: number
  added: number
  removed: number
  /** 识别失败、被丢弃的条目数。 */
  failed: number
  /** 失败原因摘要(已去掉地址与密钥)。 */
  errors?: string[]
  at: string
}

/** too_many_requests 的 detail:多少秒后可重试。 */
export interface RetryDetail {
  retryAfterSec: number
}

/** 真实路由诊断结果。 */
export interface RouteDiagnosis {
  mode: DiagnoseMode
  trace: RouteTrace
  client?: VirtualClient
  startedAt: string
  durationMs: number
}

/** 分流条目的匹配条件,任一条命中即命中该条目。 */
export interface RouteMatch {
  /** 规则集名,如 "geosite-cn"、"geoip-telegram"(公共来源,见 RuleSetInfo)。 */
  ruleSets?: string[]
  domains?: string[]
  domainSuffixes?: string[]
  domainKeywords?: string[]
  domainRegexes?: string[]
  ipCidrs?: string[]
  /** 目标端口或端口段,如 "443"、"8000-8100"。 */
  ports?: string[]
}

/** 一条访问的路径:DNS → 入口 → 规则 → 出口。规则页的推算与真实路由诊断都用它。 */
export interface RouteTrace {
  target: string
  dns?: DNSStep
  entry?: EntryStep
  rule?: RuleStep
  exit?: ExitStep
  notes?: TraceNote[]
}

/** 目标分流条目(按目的地分流)。 */
export interface RoutingEntry {
  id: string
  name: string
  /** 内置条目:可改出口、可开关、可恢复默认,不可删除。 */
  builtin: boolean
  enabled: boolean
  exit: MemberRef
  match: RouteMatch
}

/** 单条分流条目的局部修改;为 null 的字段不改。 */
export interface RoutingEntryPatch {
  enabled?: boolean
  exit?: MemberRef
}

/** 目标分流设置(internal/routing)。 */
export interface RoutingSettings {
  entryMode: EntryMode
  entries: RoutingEntry[]
  /** 未命中任何条目时的出口。 */
  fallback: MemberRef
  /** 订阅和节点站点直连:订阅地址与节点服务器的域名 / IP 一律直连。 */
  subscriptionSitesDirect: boolean
  /** 直连不进内核:被判直连的目标在透明代理入口直接放行。 */
  directBypassKernel: boolean
  /** 公共规则集的下载地址模板,{name} 替换为规则集名;空表示用默认来源。 */
  ruleSetSource?: string
  /** 规则集定时更新。 */
  ruleSetUpdate: AutoUpdate
}

/** 规则推算请求:域名、IP 或关键字。 */
export interface RuleLookupRequest {
  query: string
  /** 来源终端,可选。给了来源才按终端策略推算(命中的终端策略覆盖目标分流);不给只按目标分流推算。 */
  source?: RuleLookupSource
}

/** 规则推算假定的来源终端;IP、MAC 至少给一个,写法与终端策略的识别条件(TerminalMatch)相同。 */
export interface RuleLookupSource {
  /** 终端的 IPv4 / IPv6 地址(单个地址,不是网段)。 */
  ip?: string
  /** 终端的 MAC 地址,如 "aa:bb:cc:dd:ee:ff"。 */
  mac?: string
}

/** 规则集的本地状态。 */
export interface RuleSetInfo {
  name: string
  kind: RuleSetKind
  /** 公共数据来源说明(仓库名或地址,不含凭据)。 */
  source?: string
  updatedAt?: string
  sizeBytes: number
  /** 引用它的分流条目 id。 */
  usedBy?: string[]
  /** 来源里没有这个规则集:最近一次下载时来源的每个下载地址都回 404。 */
  missing?: boolean
  /**
   * 最近一次下载失败的原因(立即更新、定时更新与后台补下载都算);之后下载成功即清空。
   * 只记在面板进程的内存里,面板重启后为空,直到下一次下载。
   */
  lastError?: string
  /** 最近一次下载失败的时间。 */
  lastErrorAt?: string
}

/**
 * 规则集种类。
 *
 * - `local`:面板按设置生成的本地规则集(直连集合等)
 */
export type RuleSetKind = 'geosite' | 'geoip' | 'local'
export const ruleSetKindValues: readonly RuleSetKind[] = ['geosite', 'geoip', 'local'] as const

/** 规则集更新结果。 */
export interface RuleSetUpdateResult {
  updated: string[]
  failed?: string[]
  errors?: string[]
  at: string
}

/**
 * 最终判定来自哪一层。
 *
 * - `terminal`:终端策略命中(覆盖目标分流)
 * - `target`:目标分流条目
 * - `fallback`:未命中任何条目,走兜底
 */
export type RuleSource = 'terminal' | 'target' | 'fallback'
export const ruleSourceValues: readonly RuleSource[] = ['terminal', 'target', 'fallback'] as const

/** 路径中的规则匹配一步。 */
export interface RuleStep {
  source: RuleSource
  entryId?: string
  entryName?: string
  /** 命中的具体规则,如 "domain_suffix:google.com"、"rule_set:geosite-cn"。 */
  rule?: string
}

/** 手动选择组成员。 */
export interface SelectRequest {
  member: MemberRef
}

/** 共享网络服务的用户。 */
export interface ServerUser {
  name: string
  /** 敏感值：接口响应里为空或占位值。 */
  password: string
}

/** 设置变更通知:哪些部分变了。 */
export interface SettingsChange {
  revision: number
  /** 变了的部分,取值为 settings.Section(前端类型 SettingsSection);鉴权数据(auth)的变化不发通知,不会出现。 */
  sections: string[]
}

/**
 * 设置文档的一个部分,用于变更通知与默认值登记。
 *
 * - `subscriptions`:订阅(internal/subscription)
 * - `groups`:节点组(internal/outbound)
 * - `routing`:目标分流(internal/routing)
 * - `terminals`:终端策略(internal/routing)
 * - `strictDevices`:独立严格代理设备（不参与面板备份）
 * - `chains`:链式代理(internal/routing)
 * - `sharedServers`:共享网络(internal/share)
 * - `shareLinks`:订阅分享(internal/subscription/sharelink)
 * - `dns`:DNS(internal/dns)
 * - `tproxy`:透明代理(internal/tproxy)
 * - `probe`:测速设置(internal/probe)
 * - `kernel`:内核设置(internal/kernel)
 * - `panel`:面板设置(internal/backup)
 * - `auth`:鉴权数据(internal/auth;它的变化不发设置变更通知)
 */
export type SettingsSection = 'subscriptions' | 'groups' | 'routing' | 'terminals' | 'strictDevices' | 'chains' | 'sharedServers' | 'shareLinks' | 'dns' | 'tproxy' | 'probe' | 'kernel' | 'panel' | 'auth'
export const settingsSectionValues: readonly SettingsSection[] = ['subscriptions', 'groups', 'routing', 'terminals', 'strictDevices', 'chains', 'sharedServers', 'shareLinks', 'dns', 'tproxy', 'probe', 'kernel', 'panel', 'auth'] as const

/**
 * 订阅分享输出的格式,由取用方在链接上用 ?format= 选择。
 *
 * - `uri`:base64 编码的节点链接列表
 * - `clash`:Clash / Mihomo YAML
 * - `singbox`:内核 JSON 出站列表
 */
export type ShareFormat = 'uri' | 'clash' | 'singbox'
export const shareFormatValues: readonly ShareFormat[] = ['uri', 'clash', 'singbox'] as const

/** 新增 / 修改订阅分享的请求体(令牌由后端生成;RotateToken 为 true 时换新令牌)。 */
export interface ShareLinkInput {
  name: string
  enabled: boolean
  selection: ShareSelection
  /** 过期时间;为空表示不过期。修改(PUT 整体替换)时不带 expireAt 即清除原来的过期时间,不是保留。 */
  expireAt?: string
  rotateToken?: boolean
}

/** 订阅分享的接口视图。 */
export interface ShareLinkView {
  id: string
  name: string
  enabled: boolean
  selection: ShareSelection
  expireAt?: string
  createdAt: string
  /** 分享地址的路径部分(/share/<令牌>);前端按当前访问地址拼成完整链接与二维码。 */
  path: string
  /** 当前会输出的节点数。 */
  nodeCount: number
  lastAccessAt?: string
  accessCount: number
  expired: boolean
}

/** 订阅分享包含的节点:All 为 true 时为全部节点,否则为所列订阅的节点并上所列节点。 */
export interface ShareSelection {
  all: boolean
  subscriptionIds?: string[]
  nodeIds?: string[]
}

/** 共享网络:一个对外提供的代理服务,连入的流量按分流或指定出口走。 */
export interface SharedServer {
  id: string
  name: string
  enabled: boolean
  type: SharedServerType
  /** 监听地址,如 "0.0.0.0"、"::" 或某个 LAN 地址。 */
  listen: string
  port: number
  /** shadowsocks 的加密方式。 */
  method?: string
  users?: ServerUser[]
  /** 为空表示连入流量按分流规则走;否则全部经该出口。 */
  exit?: MemberRef
}

/** 共享网络的服务类型(路由器上开给其他设备连入的代理服务)。 */
export type SharedServerType = 'shadowsocks' | 'socks' | 'http' | 'mixed'
export const sharedServerTypeValues: readonly SharedServerType[] = ['shadowsocks', 'socks', 'http', 'mixed'] as const

/** 一个常用网站的检测结果。 */
export interface SiteCheck {
  url: string
  host: string
  exitKind: SiteExitKind
  exitName?: string
  mark?: SiteMark
  ok: boolean
  delayMs?: number
  failure?: ConnectivityFailure
  reason?: string
  /** 出口展开停在还没有当前选择的组上时,为这个组的名字。 */
  unselectedGroup?: string
  /** 出口是拒绝。拒绝不是测速失败,不填 Failure。 */
  blocked?: boolean
}

/** 常用网站检测时推算出的出口种类。 */
export type SiteExitKind = 'group' | 'chain' | 'node' | 'direct' | 'reject'
export const siteExitKindValues: readonly SiteExitKind[] = ['group', 'chain', 'node', 'direct', 'reject'] as const

/**
 * 常用网站检测里展示的标记。Kind 为 direct 或 reject 时是固定标记;
 * 组或链省略 Kind,用 Color 与 Number(与保存的线路标记相同)。
 */
export interface SiteMark {
  kind?: string
  color?: number
  number?: number
}

/** 常用网站检测结果。 */
export interface SitesReport {
  sites: SiteCheck[]
  checkedAt: string
  cached?: boolean
}

/** 常用网站检测。Force 为真时不复用 60 秒内的结果。 */
export interface SitesRequest {
  force?: boolean
}

/**
 * WebSocket 实时流的每条消息:type 为 data 时 data 是该流的数据类型,
 * 为 error 时 error 给出原因(数据源不可达等),连接保持,数据源恢复后继续发 data。
 */
export interface StreamMessage {
  type: StreamMessageType
  data?: unknown
  error?: ErrorInfo
}

/** 实时流消息类型。 */
export type StreamMessageType = 'data' | 'error'
export const streamMessageTypeValues: readonly StreamMessageType[] = ['data', 'error'] as const

export interface StrictActionRequest {
  pair?: StrictPairProposal
  generation?: number
  action: StrictDeviceAction
  /** 只供 release；必须逐字为当前设备 MAC。 */
  confirm?: string
}

export interface StrictCheckObservation {
  id: string
  source: string
  status: string
  observedAt: string
  reason: string
  observed?: unknown
  expected?: unknown
}

export interface StrictCheckReport {
  format: string
  version: number
  runId: string
  targetId: string
  startedAt: string
  completedAt: string
  environment: string
  observations: StrictCheckObservation[]
}

export interface StrictCheckResponse {
  run: StrictCheckRun
  state: string
  networkVerdict: string
  terminalCorrelated: boolean
  gateway?: StrictCheckReport
  terminal?: StrictCheckReport
  external?: StrictCheckReport
}

/**
 * contains only public round metadata, not a credential. The independent
 * Worker value allows a local asynchronous worker to finish exactly this job.
 */
export interface StrictCheckRun {
  runId: string
  targetId: string
  startedAt: string
  deadline: string
  environment: string
}

export interface StrictCheckScope {
  review: string
  device: string
  node: string
  service: string
  compareOnly: boolean
  windowSeconds: number
}

/** 保存设备的期望配置；启动后仍须独立检查出口，才能打开放行。 */
export interface StrictDevice {
  failover?: StrictPairPlan
  config: StrictDeviceInput
  id: string
  paused: boolean
}

export type StrictDeviceAction = 'pause' | 'resume' | 'check' | 'release' | 'pairReview' | 'pairWithdraw' | 'pairLeave' | 'pairReturn'
export const strictDeviceActionValues: readonly StrictDeviceAction[] = ['pause', 'resume', 'check', 'release', 'pairReview', 'pairWithdraw', 'pairLeave', 'pairReturn'] as const

/** 不在运行中更换设备身份或网关；这类变更须先显式解除旧保护。 */
export interface StrictDeviceChange {
  name: string
  exit: MemberRef
  keyCheck: StrictKeyCheck
  upstreamConfirmed: boolean
}

export interface StrictDeviceConnection {
  host: string
  ip: string
  port: string
  network: string
  upload: number
  download: number
}

/** 一台终端及其在 OpenWrt 上的独立 IPv4 网关。上游确认是管理员的声明，不是自动检测结果。 */
export interface StrictDeviceInput {
  name: string
  ip: string
  mac: string
  interface: string
  gatewayCIDR: string
  upstream: string
  exit: MemberRef
  keyCheck: StrictKeyCheck
  upstreamConfirmed: boolean
}

export interface StrictDeviceList {
  pairReview?: boolean
  supported: boolean
  guardHealthy: boolean
  message?: string
  devices: StrictDeviceStatus[]
}

export type StrictDeviceState = 'blocked' | 'ready' | 'paused' | 'guardOnly'
export const strictDeviceStateValues: readonly StrictDeviceState[] = ['blocked', 'ready', 'paused', 'guardOnly'] as const

export interface StrictDeviceStatus {
  domainStats?: StrictDomainStats
  failover?: StrictPairStatus
  device: StrictDevice
  state: StrictDeviceState
  residentGuard: boolean
  online: boolean
  gatewayMAC: string
  exitName?: string
  message: string
  lastCheck?: string
  exitIP?: string
}

export interface StrictDomainHit {
  ruleId: number
  count: number
  lastHit: string
}

export interface StrictDomainStats {
  total: number
  hits: StrictDomainHit[]
}

/** 加严独立内核的服务端身份校验。 */
export type StrictKeyCheck = 'verify' | 'pinned'
export const strictKeyCheckValues: readonly StrictKeyCheck[] = ['verify', 'pinned'] as const

export interface StrictPairEvent {
  at: string
  before: string
  after: string
  reason: string
  retest: string
  blockedMillis: number
  reconnect: boolean
}

/**
 * is independently approved inventory, not a node name or a measured exit.
 * Seal is the SHA-256 of the exact immutable node definition; Instance changes on replacement.
 */
export interface StrictPairPath {
  node: string
  instance: number
  seal: string
  protocol: string
  serverIPv4: string
  port: number
}

/** The zero value has no on-disk representation and retains the old single-exit path. */
export interface StrictPairPlan {
  version: number
  generation: number
  approvedIPv4: string
  fixedTarget: string
  primary: StrictPairPath
  standby: StrictPairPath
  autoReturn?: boolean
  failures?: number
  recoveries?: number
  stableSeconds?: number
}

/** A proposal cannot supply the inventory seal, process approval or an observed verdict. */
export interface StrictPairProposal {
  primary: string
  standby: string
  primaryPort: number
  standbyPort: number
  approvedIPv4: string
  autoReturn: boolean
  failures: number
  recoveries: number
  stableSeconds: number
}

export interface StrictPairStatus {
  events?: StrictPairEvent[]
  before: string
  after: string
  active: string
  reason: string
  retest: string
  blocked: boolean
  blockedMillis: number
  priorConnectionsMayBreak: boolean
}

/** 本地导入:把一段内容(节点链接、订阅文本或配置文件内容)存成内联订阅。 */
export interface SubscriptionImport {
  name: string
  content: string
}

/** 新增 / 修改订阅的请求体。URLs、Inline 为 null(或缺省)表示保留原值。 */
export interface SubscriptionInput {
  name: string
  source: SubscriptionSource
  urls?: string[]
  inline?: string
  enabled: boolean
  autoUpdate: AutoUpdate
  namePrefix: boolean
  nodeDns: boolean
  verifyTls: boolean
  /** 省略时,新增默认开启,修改保持原值。 */
  recognizeRate?: boolean
  userAgent?: string
  include?: string
  exclude?: string
  disabledNodes?: string[]
}

/**
 * 订阅来源。
 *
 * - `remote`:订阅链接(一行一个,可含内网 / 本机地址)
 * - `inline`:手动节点或本地导入的内容(节点链接或配置文本)
 */
export type SubscriptionSource = 'remote' | 'inline'
export const subscriptionSourceValues: readonly SubscriptionSource[] = ['remote', 'inline'] as const

/** 订阅的运行状态。 */
export interface SubscriptionStatus {
  nodeCount: number
  updatedAt?: string
  nextUpdateAt?: string
  updating: boolean
  /** 最近一次刷新失败的原因(已去掉地址与密钥)。 */
  lastError?: string
  /** 连续刷新失败的次数,成功后清零。0 省略。次数记在订阅缓存里,组装视图时写入。 */
  failCount?: number
  traffic?: SubscriptionTraffic
  /** 最近一次成功刷新的响应没有给出上传与下载两项用量,这时 Traffic 里的两项不代表实际用量。 */
  usageMissing?: boolean
}

/** 订阅提供方给出的流量与到期信息。 */
export interface SubscriptionTraffic {
  uploadBytes: number
  downloadBytes: number
  totalBytes: number
  expireAt?: string
}

/** 订阅的接口视图:不含订阅地址与内联内容。 */
export interface SubscriptionView {
  id: string
  name: string
  source: SubscriptionSource
  enabled: boolean
  autoUpdate: AutoUpdate
  namePrefix: boolean
  nodeDns: boolean
  verifyTls: boolean
  recognizeRate: boolean
  userAgent?: string
  include?: string
  exclude?: string
  /** 用户停用的节点(原始名)。 */
  disabledNodes?: string[]
  /** 订阅链接的主机名提示(如 "sub.example.com"),只供识别,不含路径与参数。 */
  urlHosts?: string[]
  /** 订阅链接条数。 */
  urlCount: number
  status: SubscriptionStatus
}

/**
 * 透明代理方式。
 *
 * - `auto_redirect`:内核 auto_redirect(默认)
 * - `tun`:纯 tun(auto_redirect 不可用时的降级方式)
 * - `off`:不接管流量,只提供本机入站
 */
export type TProxyMode = 'auto_redirect' | 'tun' | 'off'
export const tProxyModeValues: readonly TProxyMode[] = ['auto_redirect', 'tun', 'off'] as const

/** 透明代理设置(internal/tproxy)。不自写防火墙规则,由内核 auto_redirect 实现。 */
export interface TProxySettings {
  mode: TProxyMode
  portFilter: PortFilter
  blockQuic: boolean
  ipv6: boolean
  tun: TunParams
}

/** 终端识别条件,任一条命中即命中。 */
export interface TerminalMatch {
  /** IP 或 CIDR。 */
  ips?: string[]
  macs?: string[]
  /** 主机名(DHCP 上报名),支持 * 通配。 */
  names?: string[]
}

/**
 * 终端策略的动作。命中终端策略即覆盖目标分流;未命中的终端落目标分流。
 *
 * - `direct`:该终端全部直连(FakeIP 关闭时按 MAC 命中的在入口放行、不进内核;FakeIP 生效时以及按 IP / 主机名命中的,由内核按来源直连)
 * - `exit`:该终端全部经指定出口
 * - `reject`:该终端的流量全部拒绝
 */
export type TerminalMode = 'direct' | 'exit' | 'reject'
export const terminalModeValues: readonly TerminalMode[] = ['direct', 'exit', 'reject'] as const

/** 终端分流策略(按来源终端分流)。数组顺序即优先级。 */
export interface TerminalPolicy {
  id: string
  name: string
  enabled: boolean
  match: TerminalMatch
  mode: TerminalMode
  /** Mode 为 exit 时的出口。 */
  exit?: MemberRef
}

/** 附加说明:语义码 + 参数,文案由前端按 Code 映射。 */
export interface TraceNote {
  code: TraceNoteCode
  /** 参数,键为 TraceNoteParam 的取值;哪个码带哪些键见该码的说明,没写参数的码不带。 */
  params?: Record<string, string>
}

/**
 * 附加说明的语义码。
 *
 * - `gateway_repointed`:NoteGatewayRepointed 旁路由形态:虚拟终端的网关 / DNS 已改指本机,结果不代表某台真实终端。
 * 参数 dhcpGateway、dhcpDns、repointedTo。
 * - `log_stream_timeout`:NoteLogStreamTimeout 没等到内核的 DNS 日志,DNS 一步的结论来自应答本身。日志流出错结束时带参数 error。
 * - `kernel_mode_no_entry`:NoteKernelModeNoEntry 内核诊断经内核回环入站发起,看不到入口旁路。
 * - `kernel_stopped`:NoteKernelStopped 内核未运行,只能给出推算结果。
 * - `virtual_client_unsupported`:NoteVirtualClientLimit 设备缺少 veth / ip-full,不能模拟终端;出现在 not_supported 错误的 detail.notes 里。
 * - `dns_queried`:NoteDNSQueried 规则页推算为了给出入口判定,经内核做了一次真实的直连 DNS 查询,DNS 一步的应答来自这次查询。
 * - `connection_not_observed`:NoteConnectionNotObserved 推算应进内核,但访问期间内核连接表里没有这次访问(可能被拒绝,或内核没有登记)。
 * 参数 rule、exit。
 * - `prediction_mismatch`:NotePredictionMismatch 内核实际选择的出口与按当前设置推算的不一致(设置可能尚未下发到内核)。
 * 参数 predicted、actual。
 * - `entry_needs_address`:NoteEntryNeedsAddress 规则页推算拿不到目标地址(关键字、代理 DNS 在远端查询、DNS 拒绝、直连 DNS 查询失败或内核不在跑),
 * 而透明代理入口要按地址判定:入口一步留空,规则与出口按进内核给出。
 * - `fakeip_address`:NoteFakeIPAddress 规则页推算的目标是 FakeIP 地址:内核会把它换回当初查询的域名再按域名分流(没有记录时断开),
 * 推算不知道它对应哪个域名,只给入口一步。
 * - `dns_hijacked`:NoteDNSHijacked 规则页推算命中劫持 DNS 的规则(发往 53 端口):查询由内核的 DNS 回答,不经出站,没有出口一步。
 */
export type TraceNoteCode = 'gateway_repointed' | 'log_stream_timeout' | 'kernel_mode_no_entry' | 'kernel_stopped' | 'virtual_client_unsupported' | 'dns_queried' | 'connection_not_observed' | 'prediction_mismatch' | 'entry_needs_address' | 'fakeip_address' | 'dns_hijacked'
export const traceNoteCodeValues: readonly TraceNoteCode[] = ['gateway_repointed', 'log_stream_timeout', 'kernel_mode_no_entry', 'kernel_stopped', 'virtual_client_unsupported', 'dns_queried', 'connection_not_observed', 'prediction_mismatch', 'entry_needs_address', 'fakeip_address', 'dns_hijacked'] as const

/**
 * 附加说明的参数键(TraceNote.Params 的键)。
 *
 * - `dhcpGateway`:gateway_repointed:DHCP 给的网关,没给时为空
 * - `dhcpDns`:gateway_repointed:DHCP 给的 DNS,没给时为空
 * - `repointedTo`:gateway_repointed:改指到的本机地址
 * - `error`:log_stream_timeout:内核日志流出错结束时的原因
 * - `rule`:connection_not_observed:推算命中的规则
 * - `exit`:connection_not_observed:推算的出口标签
 * - `predicted`:prediction_mismatch:按当前设置推算的出口标签
 * - `actual`:prediction_mismatch:内核实际选择的出口标签
 */
export type TraceNoteParam = 'dhcpGateway' | 'dhcpDns' | 'repointedTo' | 'error' | 'rule' | 'exit' | 'predicted' | 'actual'
export const traceNoteParamValues: readonly TraceNoteParam[] = ['dhcpGateway', 'dhcpDns', 'repointedTo', 'error', 'rule', 'exit', 'predicted', 'actual'] as const

/** 流量样本:速率为字节 / 秒,总量为内核本次运行累计。 */
export interface TrafficSample {
  upBps: number
  downBps: number
  upTotalBytes: number
  downTotalBytes: number
  at: string
}

/** 透明代理的生效状态。 */
export interface TransparentProxyStatus {
  /** 设置里选的方式;Effective 实际生效的方式(降级后为 tun)。 */
  configured: TProxyMode
  effective: TProxyMode
  degraded: boolean
  /** 降级原因摘要(如 auto_redirect 规则提交失败的内核原文)。 */
  degradedReason?: string
  /** 放行位(十六进制,如 "0x02000000");只按位或写入、按位与判断。 */
  passMark?: string
  /**
   * 设置为 auto_redirect 且这颗内核没报 force_source。
   * 内核在跑正常配置时由状态接口填写;没在跑时不报。为 true 时两个强制进入字段不会写入。
   */
  forceSourceMissing?: boolean
}

/** TUN 高级参数。 */
export interface TunParams {
  interfaceName: string
  mtu?: number
  /** system / gvisor / mixed。 */
  stack: string
  inet4Address: string
  inet6Address?: string
  udpTimeoutSec?: number
  strictRoute: boolean
}

/**
 * 自动更新方式。
 *
 * - `daily`:每天在 At 时刻
 * - `interval`:每 IntervalMin 分钟
 */
export type UpdateMode = 'daily' | 'interval'
export const updateModeValues: readonly UpdateMode[] = ['daily', 'interval'] as const

/** 模拟终端的入网信息。 */
export interface VirtualClient {
  name: string
  mac: string
  ip?: string
  gateway?: string
  dns?: string
  /** 旁路由形态下网关 / DNS 已改指本机。 */
  repointed: boolean
}

/** 一个常用网站。 */
export interface WatchSite {
  name: string
  url: string
}

/** 出口引用(分流条目、终端策略、共享网络的出口),与 MemberRef 同形。 */
export type ExitRef = MemberRef
