// 接入指南页的文字:接入步骤、确认生效与常见问题与坑点。与仓库里的 docs/guide.md 同结构、更精简,
// 各节标题、平台名与坑点标题须与文档逐条一致。文字里反引号括起的部分按代码显示。
import { isLoopbackHost, validateIp, type GuideTopic } from '@/views/shared'

/** 指南里链到的站内页面(路由名)。 */
export type GuideLinkTarget =
  | 'overview'
  | 'connections'
  | 'rules'
  | 'settings-panel'
  | 'settings-subscriptions'
  | 'settings-outbounds'
  | 'settings-routing'
  | 'settings-terminals'
  | 'settings-chains'
  | 'settings-dns'
  | 'settings-kernel'

export interface Segment {
  text: string
  code: boolean
}

/** 把一段文字按反引号切开:奇数段按代码显示。 */
export function segments(text: string): Segment[] {
  return text
    .split('`')
    .map((t, i) => ({ text: t, code: i % 2 === 1 }))
    .filter((s) => s.text !== '')
}

export interface RouterAddress {
  /** 步骤里写的旁路由地址;不能照填时是说明文字。 */
  text: string
  /** 取自打开面板用的主机名,可以照填。 */
  exact: boolean
}

/**
 * 接入步骤里的旁路由地址,取打开面板用的主机名(location.hostname)。它是 IPv4 地址时照用;
 * 是域名、IPv6 地址(带方括号)或本机回环地址时不能当网关填,只给说明。
 */
export function routerAddress(pageHost: string): RouterAddress {
  const host = pageHost.trim()
  const ipv4 = !host.includes(':') && validateIp(host) === undefined
  return ipv4 && !isLoopbackHost(host)
    ? { text: host, exact: true }
    : { text: '旁路由的局域网 IPv4 地址', exact: false }
}

/** 在文字里写出旁路由地址:能照填的地址按代码显示,前面带一个空格与中文隔开;说明文字直接接在中文后面。 */
export const addressText = (a: RouterAddress) => (a.exact ? ` \`${a.text}\`` : a.text)

export type PlatformKey = 'android' | 'ios' | 'windows' | 'macos'

/** 单台设备手动设置的各平台(与文档「方式一」下的各小节同名同序)。 */
export const platforms: readonly { value: PlatformKey; label: string }[] = [
  { value: 'android', label: '安卓' },
  { value: 'ios', label: 'iOS 与 iPadOS' },
  { value: 'windows', label: 'Windows' },
  { value: 'macos', label: 'macOS' },
]

/** 各平台的步骤;a 为 addressText 写出的旁路由地址。 */
export const platformSteps: Record<PlatformKey, (a: string) => string[]> = {
  android: (a) => [
    '「设置 → WLAN」（也叫「无线局域网」或「Wi-Fi」），点已连接网络旁的齿轮或详情，进入修改网络。',
    `「IP 设置」改为「静态」：网关填${a}，网络前缀长度 24，DNS 1 填${a}，DNS 2 留空，保存。`,
    '「私人 DNS」选「关闭」（位置因品牌而异，可以在设置里搜索「私人 DNS」）。',
  ],
  ios: (a) => [
    '「设置 → 无线局域网」，点已连接网络右侧的 ⓘ。',
    `「配置 IP」选「手动」：填 IP 地址、子网掩码，路由器填${a}，存储。`,
    `「配置 DNS」选「手动」：删掉原有的服务器，添加${a}，存储。`,
  ],
  windows: (a) => [
    '「设置 → 网络和 Internet → WLAN（或以太网）」，打开当前网络的属性，在「IP 分配」旁点「编辑」，选「手动」并打开 IPv4。',
    `填 IP 地址、子网掩码（或前缀长度 24），网关与首选 DNS 都填${a}；DNS 的加密选项选「关闭」或「仅未加密」，保存。`,
  ],
  macos: (a) => [
    '「系统设置 → 网络」，选 Wi-Fi 或以太网，点当前网络的「详细信息…」。',
    `「TCP/IP」里「配置 IPv4」选「手动」：填 IP 地址、子网掩码，路由器填${a}。`,
    `「DNS」里删掉原有的服务器，点「+」添加${a}，点「好」。`,
  ],
}

export interface Pitfall {
  id: GuideTopic
  title: string
  /** 正文,一项一段。 */
  body: string[]
  /** 相关的站内页面。 */
  links: GuideLinkTarget[]
}

/** 常见问题与坑点(与文档同名同序)。 */
export const pitfalls: readonly Pitfall[] = [
  {
    id: 'ipv6',
    title: '局域网里别的设备下发 IPv6 路由或 DNS',
    body: [
      '主路由（或光猫）在局域网里发 IPv6 路由通告、下发 IPv6 DNS 时，设备的 IPv6 连接与 DNS 查询直接走它，不经过旁路由；内核设置里透明代理的 IPv6 开关管不到这部分。这个开关关掉时，内核回答的 DNS 只给 IPv4。',
      '在主路由上关掉局域网的 IPv6 下发（OpenWrt 主路由：LAN 的「RA 服务」与「DHCPv6 服务」设为「已禁用」），或在个别设备上关掉 IPv6。',
    ],
    links: ['settings-kernel'],
  },
  {
    id: 'encrypted-dns',
    title: '设备或浏览器开了加密 DNS',
    body: [
      '安卓的「私人 DNS」、浏览器的「安全 DNS」、Windows 11 的 DNS over HTTPS 等不经过 53 端口，DNS 劫持拦不到：设备拿到真实地址而不是 FakeIP，白名单入口下直连出去，黑名单入口下分流不准，DNS 改写也不生效。',
      '在设备与浏览器上关掉加密 DNS，设备的 DNS 只填旁路由地址；填了公共 DNS 时，系统与浏览器可能自动改用加密 DNS。',
    ],
    links: ['settings-dns'],
  },
  {
    id: 'device-vpn',
    title: '设备上另开了 VPN 或代理软件',
    body: [
      '流量先封装发往这类软件自己的服务器，旁路由只看得到这条隧道，分流对它不起作用，两层代理还会绕远。',
      '接入旁路由的设备上关掉这类软件；确实要用的设备不接入旁路由，或在终端分流里给它一条「全部直连」的策略。',
    ],
    links: ['connections', 'settings-terminals'],
  },
  {
    id: 'ai-region',
    title: 'AI 服务提示所在地区不可用',
    body: [
      '不少 AI 服务按出口 IP 的地区限制访问（例如有的服务不对香港开放），而内置的「AI 服务」条目出厂走「自动选择」组，常常选中香港节点。',
      '在出站节点里新建一个按名称正则只收入可用地区节点的组（例如包含 `美国|日本|新加坡`，按机场的命名调整），再把「AI 服务」条目的出口改成它。改好后在规则页推算，确认命中「AI 服务」、出口是新组。',
    ],
    links: ['settings-outbounds', 'settings-routing'],
  },
  {
    id: 'chain-first-hop',
    title: '链式代理的第一跳：选组还是固定节点',
    body: [
      '后一跳看到的来源地址是前一跳的出口地址。第一跳可以是节点、节点组或另一条链，其后各跳须是节点。',
      '上游按来源 IP 白名单认证时，第一跳选已加进白名单的固定节点：节点组换了节点，来源地址跟着变，上游会拒绝。上游不按来源地址认证时，第一跳选组，节点故障时可以自动切换。',
    ],
    links: ['settings-chains'],
  },
  {
    id: 'manual-nodes',
    title: '手动节点被「全部订阅」的组收了进去',
    body: [
      '以「本地内容」或「本地导入」添加的手动节点也是一条订阅。来源订阅都不勾选的组（出厂的「自动选择」「手动选择」）会把它们一起收进去，留作别用的节点可能被选中。',
      '编辑这些组：来源订阅只勾机场的订阅，或用「排除（正则）」去掉手动节点。',
    ],
    links: ['settings-outbounds', 'settings-subscriptions'],
  },
  {
    id: 'traffic-rate',
    title: '机场节点的流量倍率',
    body: [
      '机场常给不同线路设倍率，用 1 GB 计作几 GB。自动择优按延迟选，不看倍率，常选中延迟低的高倍率线路。',
      '在节点组里填写倍率上限。需要时再打开「排除未标明」。等于上限的留下，只有更高的才排除。名称排除仍可用，但不再作为去掉高倍率的推荐做法。',
      '显示名对不上倍率写法时显示「未标明」。自动组不会因此自动排除，除非打开了「排除未标明」。每个订阅可以关掉「从节点名识别倍率」，关掉后这个订阅的节点都显示未标明；手动添加的节点不受这个开关管。已用流量与到期时间在「订阅管理」。',
    ],
    links: ['settings-outbounds', 'settings-subscriptions'],
  },
  {
    id: 'terminal-hostname',
    title: '终端策略按主机名写不生效',
    body: [
      '主机名只能从旁路由自己的 DHCP 租约得到。旁路由一般不做 DHCP，局域网终端往往没有主机名，按主机名写的策略匹配不到。',
      '按 IP 或 MAC 写。按 IP 写时在主路由上给这台设备保留地址；按 MAC 写时关掉随机 MAC，否则地址会变。只写了 IPv4 时这条策略只管 IPv4；改成网卡地址后，已经进内核的 IPv6 也走这条。局域网终端列表里「为它新建策略」会预填 IP 与 MAC。主路由仍不要下发 IPv6。',
    ],
    links: ['settings-terminals'],
  },
  {
    id: 'first-match',
    title: '分流按第一条命中，没命中的走兜底',
    body: [
      '目标分流从上到下逐条匹配，第一条命中的启用条目决定出口；一条都没命中走兜底出口。新加的自定义条目放在最前面，可以拖动调整顺序。终端策略命中时覆盖目标分流。出口不符合预期时，到规则页看命中的是哪一条。',
      '有单独出口或拒绝策略的设备，在「直连不进内核」打开时，发往直连目的地的流量仍会进内核，不论策略写的是网卡地址还是 IP。没写策略的设备不会因此被拉进来。',
      '常用网站显示在概览上，能看到出口和延迟。名单在「面板设置」里增删，最多 8 个。这里测的是内核出站的延迟。',
    ],
    links: ['settings-routing', 'rules'],
  },
  {
    id: 'whitelist-entry',
    title: '白名单入口要开 FakeIP 与 DNS 劫持',
    body: [
      '白名单入口只让命中名单的目标进内核，其余在入口直接放行。按域名走代理的网站要拿到 FakeIP 才进得来，所以透明代理开着时 FakeIP 与 DNS 劫持都要开，面板保存时会拦下不符合的组合。设备开了加密 DNS 时，白名单入口下这些网站会直连出去。',
    ],
    links: ['settings-routing', 'settings-dns'],
  },
  {
    id: 'time-zone',
    title: '定时更新的时刻差了几个小时',
    body: [
      '定时更新与界面上的时间都按面板时区；留空时跟随路由器的系统时区，OpenWrt 出厂是 UTC，比北京时间慢 8 小时。规则集「每天 04:30」在出厂时区下实际是北京时间 12:30。在面板设置里选 `Asia/Shanghai`，或在系统里改时区。',
    ],
    links: ['settings-panel'],
  },
  {
    id: 'rule-set-missing',
    title: '规则集下载不到',
    body: [
      '下载不到的规则集不写进内核配置，引用它的条目里这项条件暂不生效；来源里根本没有的标为「来源里没有」，不再反复重试。在目标分流的规则集列表里看原因，可以立即更新。旁路由要能访问这些下载地址。',
    ],
    links: ['settings-routing'],
  },
  {
    id: 'dns-rewrite',
    title: 'DNS 改写只能回答地址',
    body: [
      'DNS 改写只支持「域名 → 地址」，不支持「域名 → 另一个域名」；只对进了内核的查询生效，设备开了加密 DNS 时不生效。想用另一个域名的地址，先查出再填，地址变了要跟着改。',
    ],
    links: ['settings-dns'],
  },
]
