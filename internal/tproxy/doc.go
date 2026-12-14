// Package tproxy 透明代理:把局域网流量交给内核的 tun 入站与 auto_redirect(需求 9.1),管理其参数、
// 失败退避与降级(需求 9.2),并与路由器既有的防火墙 fw4、多线 mwan3 共存(需求 9.3)。
// 本包不写任何防火墙规则,也不 reload fw4。
//
// # 组成
//
//   - defaults.go:settings.SectionTProxy 的出厂默认值;
//   - validate.go:透明代理设置的校验与规范化,接口保存与配置生成共用;
//   - api.go:接口 EpTProxyGet / EpTProxyPut;
//   - inbounds.go:配置分段 "tproxy"(kconfig.StageInbounds):tun-in、dns-in、local-in;
//   - marks.go:auto_redirect 的三个防火墙标记与放行位;
//   - degrade.go、module.go:后台模块 "tproxy"(ports.OrderRouting):规则提交失败的退避重试与降级;
//   - predict.go:Status 与 PredictEntry(diagnose 使用)。
//
// # 接口
//
// EpTProxyGet 返回 settings.TProxy。EpTProxyPut 整体保存,校验失败回 bad_request:消息为「字段:原因」,detail 为
// model.FieldDetail(字段在请求体里的 JSON 路径,如 "tun.inet4Address"、"portFilter.ports";routing、dns 同一写法)。
// 各字段的规则:
//   - mode:auto_redirect / tun / off;
//   - portFilter:方式 all / whitelist / blacklist;端口写法「80,443,8000-8100」,端口 1–65535,段首不大于段尾,
//     半角、全角逗号与空白都可分隔,保存为去重后的半角逗号写法;whitelist / blacklist 至少要有一个端口;
//   - tun:网卡名 1–15 字节,只用字母、数字与 . _ -,不得与 lo、eth*、br-*、wan、pppoe-*、tun*、wg*、veth* 等
//     系统与 OpenWrt 常见网卡名冲突;MTU 为 0(内核缺省)或 1280–65535;stack 为 system / gvisor / mixed;
//     IPv4 地址必填,开启 IPv6 时 IPv6 地址必填,都须是段内的主机地址且段内还有下一个地址
//     (内核把下一个地址用作 tun 上的 DNS 地址);UDP 超时为 0(内核缺省)或 10–3600 秒;
//     tun 地址所在的段不得与 DNS 设置里开启的 FakeIP 地址段重叠(dns 包保存 FakeIP 时做反方向的核对;FakeIP 关着时
//     留着的旧地址段不核对)。
//
// 与 routing、dns 对称:目标分流的入口模式为白名单时,mode 不为 off 要求 DNS 设置里的 FakeIP 与 DNS 劫持都开着
// (mode 回 bad_request,提示先开启或把入口模式改成黑名单):否则按域名走代理的网站拿不到 FakeIP 地址,在入口被放行。
// 这样三处保存都挡住「白名单而拿不到 FakeIP」的组合;生成时仍有兜底(include 为空时不写 route_address_set,见下文)。
//
// 写入成功即回保存后的设置,同时清除降级(重新尝试 auto_redirect;原先处于降级时发布一条 Degraded 为 false
// 的 tproxy.degraded 事件),随后在后台 ApplyFull。
//
// # 默认值
//
//   - mode auto_redirect:TCP 经 nftables 重定向到内核的重定向服务,不经 tun 协议栈,开销最小;
//   - portFilter all:全部端口进内核。端口放行与屏蔽 QUIC 由 routing 用路由规则在内核里实现
//     (上游 tun 没有按端口放行的能力),本包不处理;
//   - blockQuic 开:浏览器回落到 TCP 上的 TLS,内核能按域名分流,UDP 代理质量差的节点也不受影响;
//   - ipv6 关:局域网里常有设备乱发 IPv6 路由公告,只接管 IPv4 更稳。关时 tun 只配 IPv4 地址,
//     IPv6 流量不进内核;
//   - 网卡名 wayfinder0:用产品自己的名字,不与 tun0 等常见名字相撞;
//   - IPv4 172.31.254.1/30:172.16.0.0/12 私有段的末尾,不与家用网络常见的 192.168.0.0/16、10.0.0.0/8 相撞,
//     也避开 Docker 缺省网桥 172.17.0.0/16 与上游示例 172.19.0.1/30;/30 正好留出 tun 上的 DNS 地址 .2;
//     IPv6 fdfe:dcba:9876::1/126(唯一本地地址,只在开启 IPv6 时写入);
//   - MTU 9000:上游在 Android 上的缺省值,大于常见链路的 MTU;填 0 用上游 Linux 缺省 65535;
//   - stack system:上游 v1.14.1 的 tun 入站在 Linux 上只要配置里有支持 TCP 的 FlowOutbound 出站
//     (每份配置都有的 direct 就是)就打开 GSO(protocol/tun/inbound.go),stack 为空时随之选 system
//     (sing-tun stack.go);mixed 与 gvisor 还要求内核带 with_gvisor 构建标签,否则启动失败。
//     auto_redirect 下 TCP 不经 tun 栈,栈只处理 UDP 与 ICMP;
//   - UDP 超时 300 秒:与上游缺省 5 分钟相同,写明以便在界面上看到;
//   - strict_route 关:只接管 IPv4 时,strict_route 会让上游在入口拒绝全部 IPv6(nft reject 与
//     ip rule unreachable),路由器本机的 IPv6 也一并断掉。
//
// # 配置分段 "tproxy"
//
// 生成前按保存时的规则再校验一遍透明代理设置(恢复备份等途径写入的设置也不会生成非法配置),错误写法与保存时相同。
// 另外两处生成时的 bad_request 也是「字段:原因」加 FieldDetail:内核设置的回环入站端口超出 1–65535 时为
// dnsInboundPort / localInboundPort;终端策略里写错的 MAC 为 match.macs[j](与 routing 保存终端策略时的路径相同,
// 消息里带策略名)。
//
// tun-in(mode 不为 off 时):interface_name、mtu、address(IPv4;开启 IPv6 时再加 IPv6 段)、auto_route、
// strict_route、stack、udp_timeout、dns_mode。生效方式为 auto_redirect 时另写:
//   - auto_redirect 与三个标记(见下文「标记选位」);
//   - route_address_set / route_exclude_address_set:routing.EntrySets 给的 include / exclude
//     (入口白名单只让 include 里的目标进内核,exclude 里的目标在入口放行);上游在规则集更新时同步改 nft 集合。
//     入口白名单而 include 为空(FakeIP 没开,只会在设置绕过 routing / dns 的保存校验时出现)时不写
//     route_address_set,即全部进内核、由内核的路由规则分流,并记一条警告:不让该走代理的流量在入口被放行;
//   - exclude_mac_address(FakeIP 关闭时):终端策略里启用、动作为直连、按 MAC 识别的终端,在入口直接放行。只取能确定
//     首条命中的 MAC:同一 MAC 已出现在前面启用的策略里不取;前面有启用的非直连策略按 IP 或主机名识别时一个也不取
//     (同一台终端可能先命中那条)。没取的终端仍由 routing 的终端分流规则在内核里处理。
//     FakeIP 生效(设置开启且 mode 不为 off,与 dns 包同一条件)时一个也不写:DNS 不分终端,这些终端查询走代理的域名,
//     拿到的也是 FakeIP 地址,只有进了内核才能换回域名,在入口放行的连接发往 FakeIP 地址就打不开。所以这时它们也进内核,
//     由 routing 的终端分流规则(source_mac_address → direct)换回域名后直连,代价是这些终端的连接都要经过内核;
//     FakeIP 关闭时终端拿到的都是真实地址,照旧在入口放行,省一次进内核。按 IP 或主机名识别的直连终端本来就不写入口
//     放行(本分段只按 MAC 放行终端),一律进内核,由同一类规则(source_ip_cidr / source_hostname → direct)直连。
//     上游只在 auto_redirect 的 nft prerouting 规则里使用这个字段;
//   - force_mac_address / force_source_address(内核报了 force_source 时):启用的、动作为走代理或拒绝的终端策略里,
//     实际用来匹配来源的网卡地址和来源地址。网卡地址与 exclude_mac_address 重叠的不写。主机名展不成网卡地址或地址,
//     不写。没报这项能力时两个键都不写,门口行为与没有这两个字段时相同,TransparentProxyStatus.ForceSourceMissing 为 true。
//
// 纯 tun(设置为 tun,或 auto_redirect 降级后)不写上面这些只在 auto_redirect 生效的项:上游只在启动时把地址集合换算成静态路由、
// 规则集更新后不跟着变,exclude_mac_address 也不生效,所以纯 tun 下全部流量进内核,直连由 routing 的规则处理。
// 纯 tun 时设 route.auto_detect_interface = true(cfg.Options.Route 为 nil 时先建,只设这一个字段):
// 没有 auto_redirect 的出站标记,内核自身的出站要绑定默认网卡才不会被路由回 tun(上游 tun 文档的防回环要求)。
// auto_redirect 下不设:上游给内核自身的全部出站打 output 标记(route/network.go 的 AutoRedirectOutputMarkFunc),
// 带这个标记的流量由策略路由直接查主表、不进 tun;再绑定默认网卡只会让内核自身的出站绕开 mwan3 的多线选路。
//
// dns_mode 跟随 settings.DNS.Hijack(与 routing 的 DNS 劫持规则一致):
//   - 开 → hijack。auto_redirect 下由 nft 改指目标:prerouting 把来源属于本机网段(上游的
//     inet4_local_address_set)、发往 53 端口的 TCP / UDP 查询改指 tun 上的 DNS 地址(tun 段里的下一个地址);
//     output 把路由器本机发往非回环地址 53 端口的查询也改指过去(内核自身带 output 标记的出站除外),
//     所以 dnsmasq 转发给外部上游的查询同样进内核 DNS,经 dns-in(127.0.0.1)转发的不受影响。
//     发往 tun 上 DNS 地址的 UDP 查询在 tun 入口直接交给内核 DNS;TCP 查询带上 dns 协议进入路由,
//     由 routing 生成的 `protocol: dns → hijack-dns` 规则处理。纯 tun 下只有发往该地址的查询在 tun 入口
//     被劫持,其余查询随普通流量进内核,由 routing 的规则处理;
//   - 关 → disabled:tun 不劫持任何 DNS(上游不建 nft 劫持规则、tun 栈不认 DNS 地址),DNS 按普通流量分流;
//     routing 此时也不生成 `protocol: dns` 的劫持规则。另外 dns_mode 不为 disabled 时,上游会在有
//     resolvectl 的系统上调用它把 tun 设为系统 DNS(OpenWrt 上没有 resolvectl)。
//
// dns-in(settings.Kernel.DNSInboundPort > 0):direct 入站,只听 127.0.0.1,TCP 与 UDP(network 留空),
// 供 dnsmasq 转发;routing 在同样条件下生成 `inbound: [dns-in] → hijack-dns`。
// local-in(settings.Kernel.LocalInboundPort > 0):mixed 入站,只听 127.0.0.1,供面板经内核发起诊断与下载。
// mode off 时只建这两个。
//
// 防火墙:上游 auto_redirect 在 OpenWrt 上发现 nft 表 inet fw4 时,会自己写 /etc/nftables.d/ 下的放行规则
// (放行进出 tun 网卡的 input / forward 流量)并执行 fw4 reload,停止时删掉再 reload;这是内核自己的行为,
// 面板不参与。纯 tun 没有这一步:OpenWrt 缺省的 forward 策略为 REJECT,tun 网卡不属于任何 fw4 区域时,
// 降级后局域网转发进 tun 的流量会被拒绝,所以 OpenWrt 服务脚本(packaging/openwrt/files/etc/init.d/wayfinder)
// 把 tun 网卡登记进 fw4 的 lan 区域。
//
// # 标记选位(与 fw4 / mwan3 共存)
//
// 上游 sing-tun v0.9.3 按整字写标记(nft `meta mark set <常量>`、`ct mark set meta mark`),按整字比较
// (`meta mark == X`、`ct mark == X`),策略路由 `fwmark X` 不带掩码,内核自身出站的 SO_MARK 就是 output 标记。
// 所以 input / output / reset 三个标记只能落在其他组件都不用的位上,别人按自己的掩码取位时读到 0:
//   - 避开 mwan3 的 mmx_mask:读 /etc/config/mwan3 的 `option mmx_mask`(十六进制或十进制,可带引号),
//     文件不存在或取值不合法时按 mwan3 的默认掩码 0x3F00;
//   - 避开其他已知标记用户:GL.iNet 0xF000、PBR / Tailscale 0xFF0000、ctinfo(SQM、qosify)0xFC000000 与
//     0x01000000,以及放行位 0x02000000;
//   - 默认掩码下只剩低 8 位可用,取 0x23 / 0x24 / 0x25(上游默认 0x2023 / 0x2024 / 0x2025 去掉落在 mwan3
//     默认掩码里的 0x2000 位);这三个值不可用时按数值从小到大取只由空闲位组成的值;
//     空闲位凑不出三个值时配置生成失败(conflict),提示缩小 mmx_mask 或改用纯 tun。
//
// 整字写入与比较带来的残留问题需要内核扩展:别的组件(如 mwan3 在 mangle 链上给本机出站按掩码打标)
// 往内核自身出站的包上写了位,output 标记的整字比较就不再相等,这些包可能被再次送回内核;整字写入也会抹掉
// 同一个包上别的组件的标记位(包括 mwan3 的连接标记)。根治要内核只按位或写入、按掩码比较。
//
// 放行位:内核声明 model.CapPassMark 能力时,在 tun-in 上经 cfg.Extend 写扩展字段
// `"pass_mark": "0x02000000"`(字符串,写法同 TransparentProxyStatus.PassMark)。语义:连接标记或包标记
// 按位与带有此位的流量,内核的透明代理规则在入口放行、不进内核;内核与其他组件只按位或写入此位,保留其他位。
// 缺能力时不写(上游内核不认这个字段,写了会加载失败),Status 的 PassMark 为空。字段由本仓的内核补丁(kernel/)实现。
//
// 直连应答(settings.DNS.DirectAnswer,需求 8.2):生效方式为 auto_redirect、设置开启、内核同时声明
// model.CapDirectAnswer 与 model.CapPassMark 时,在 tun-in 上经 cfg.Extend 写内核扩展选项
// `"direct_answer": {"servers": [...], "state_path": "...", "key": "..."}`;内核只在同时配了 auto_redirect 与 pass_mark
// 时接受它(放行集靠入口的放行位起作用),所以纯 tun、降级后、缺任一能力时都不写:
//   - servers:dns 分段(kconfig.StageDNS,在本分段之前)已生成的直连 DNS,即 dns-direct 与它的 __alt。节点专用 DNS
//     不列:节点服务器地址的去向由分流决定,不一定直连。一个都没有时不写(内核拒绝空的 servers);
//   - state_path:内核工作目录(ports.Paths.KernelDir)下的 direct-answer.state,内核退出时把未到期的放行地址存进去、
//     下次启动按剩余时间恢复;没有内核工作目录时不写(不存档);
//   - key:分流与 DNS 设置,加上最近一次清空放行集的时刻(内核工作目录下的 direct-answer.cleared,由
//     MarkDirectAnswerCleared 写)合起来的指纹(sha256 前 16 字节的十六进制)。分流与 DNS 设置决定哪些域名由直连 DNS
//     回答,改过之后存档里的地址可能已经该走代理;清空之前的地址正是用户要清掉的。内核看到 key 与存档里的不同就不恢复,
//     所以内核没在运行时清空(收不到清空通知)也能作废旧存档。清空之后 key 变了,下一次下发即使只改了出站,也要整体
//     重新部署一次(内核管理模块只在出站以外都没变时热替换);记录读不出时 key 取固定值,宁可不恢复存档。
//
// DNS 服务器对象上不写任何扩展字段:内核读 DNS 服务器时不认 direct_answer,写了整份配置加载失败。放行集与清空的
// 约定见 dns 的 doc.go「直连应答」。
//
// # 退避与降级
//
// 模块 "tproxy" 订阅 ports.Bus,看 kernel.state 与 apply.done(Error)。kernel.state 看两种情形:state 为 failed 时的
// Error;state 为 running 而内核跑着直连兜底时的 Error。内核管理模块的启动、重启、开机自启与下发遇到启动后失败时
// 不进 failed,改起直连兜底:Error 为改用兜底的原因(正常配置在跑时为空),原因里没有下面的原文时再看 LastOperation
// 为回退直连兜底时的 Error。
// 错误原文含下列片段之一即认定为 auto_redirect 规则提交失败,片段取自 sing-tun v0.9.3 autoRedirect.Start
// (redirect_linux.go),上游内核把它们接在 "auto-redirect: " 之后报出:
//   - "missing nftables support":连不上 nftables(内核缺 nf_tables 或权限不足);
//   - "setup nftables":建表、建集合、写 fw4 放行规则或整体提交(flush nftables)失败;
//   - "setup redirect routes":nft 规则已提交,但标记模式的策略路由装不上(上游随即撤掉 nft 规则)。
//
// 纯 tun 也会遇到的失败(tun 网卡建不出、重定向服务监听失败等)不认,不降级。认定后按 5 秒、15 秒、45 秒
// 退避重新部署,共 3 次:内核运行中(包括跑着直连兜底:内核管理模块对它总是全量部署)经 Applier 全量下发;内核启动即失败
// (failed)时 Applier 不部署,改经 KernelController 启动。某次不再是这类失败(成功或别的原因)即停止;3 次仍失败才降级:生效方式改为纯 tun,
// 再部署一次,并发布 tproxy.degraded(data 为 TransparentProxyStatus,DegradedReason 为认出失败的那段错误文字,
// 原样保留、不截短:内核管理模块的启动失败文字是一句说明加内核输出的最后几行,失败原因在最后;接口给全文,长了由界面折行)。
// 退避期间用户保存了透明代理设置或改了方式,本轮作废,由那次保存重新部署。
// 模块启动时先查一次内核状态:内核可能在模块订阅之前就已因 auto_redirect 启动失败或改起了直连兜底(开机自启),
// 也可能已在正常运行(见下文「当前状态」)。
//
// 事件在一个 goroutine 里顺序处理;一轮处理结束前发布的失败事件(包括本模块重试引起的)视为已处理,
// 同一次失败只触发一轮。降级在下列情形清除(随后发布 Degraded 为 false 的同类事件并向运行中的内核全量下发):
// 经接口保存透明代理设置;settings.changed 涉及 tproxy(恢复备份等其他写入途径);上一轮处理结束后内核被成功
// 启动或重启(本模块自己发起的、失败的、回退直连的都不算)。
//
// 降级只记在进程内,面板重启后重新尝试 auto_redirect:路由器上的 nftables 环境可能已经修好,
// 记进设置会让 auto_redirect 再也不被尝试。KernelStatus.TransparentProxy 由内核管理模块据 tproxy.degraded 展示。
//
// 当前状态:内核每起一个以正常配置运行的新进程(kernel.state 为 running、Error 为空,PID 或启动时刻与上次发布时
// 不同),发布一条 tproxy.degraded(data 为 Status,降级与否都发)。内核管理模块每起一个新进程就清空已收到的
// 透明代理状态,收到这条事件才重新显示生效方式、降级原因与放行位;同一进程的状态再次到达(包括内核管理模块收到事件后
// 重发的)不重发,直连兜底的进程不发(内核管理模块对它显示透明代理未生效)。放行位取最近一次生成的配置;预览与诊断
// 导出也按运行中进程的能力生成(internal/kernel 的 previewCaps),写下的放行位与那个进程具备的能力一致。
//
// # 供 dns / diagnose 使用的函数
//
// Status(doc):Configured 为设置里的方式;Effective 为实际生效的方式(降级后为 tun,off 时为 off);
// Degraded / DegradedReason 为降级状态;PassMark 为最近一次生成的配置里写入的放行位(off 时为空)。
// ForceSourceMissing 为最近一次生成时生效方式是 auto_redirect 且内核没报 force_source(off 与纯 tun 时为 false)。
//
// MarkDirectAnswerCleared(paths, at):记下清空直连应答放行集的时刻,写进内核工作目录(先写临时文件再改名,权限 0600;
// 目录不存在时以 0700 建出);没有内核工作目录时什么都不做。dns 的清空接口在设置开着时调用。
//
// PredictEntry 与上游 nft 规则的顺序一致:
//   - 生效方式 off → 旁路;
//   - 纯 tun → 进内核(Via tun);IPv6 关时 IPv6 目标旁路,strict_route 又开着时入口直接拒绝,返回 conflict;
//   - auto_redirect:内核有 force_source 且来源网卡地址或来源地址在强制进入的名单里 → 进内核。
//     这台来源的 IPv6 目标在 IPv6 关着时不进 tun:strict_route 开着返回 conflict(强制链里的不可达),
//     关着则旁路(没有 IPv6 策略路由)。强制匹配不会回到后面的放行规则;
//     直连应答生效(与生成同条件:设置开且内核有 direct_answer 与 pass_mark 能力)、有域名且 DNS 由
//     direct 回答(节点专用 DNS dns-node 的应答除外:direct_answer.servers 只列直连 DNS)→ 旁路
//     (MatchedSet 为直连应答放行集 direct_answer4 / direct_answer6),先于按网卡放行;
//     FakeIP 关闭且来源 MAC 在 exclude_mac_address 里 → 旁路(MatchedSet "exclude_mac_address");
//     没被强制的 IPv6 目标:入口白名单未命中或命中 exclude → 旁路(先于 strict_route 的拒绝),
//     否则与纯 tun 的 IPv6 目标相同;FakeIP 地址(目标地址在开启的 FakeIP 段里,或只有域名且 DNS 由
//     fakeip 回答)→ 进内核;入口白名单下目标不在 include 里 → 旁路,命中时 MatchedSet 为命中的集合;
//     命中 exclude → 旁路,MatchedSet 为命中的集合;其余 → 进内核;
//   - 只有域名、不是 FakeIP 且有入口集合时需要 DNS 应答的地址,没有就回 bad_request(不针对哪个字段,不带 detail);
//     routing 返回的错误原样带出(如节点来源未接线时的 unavailable),规则集文件缺失时原样返回 not_found。
//
// 未纳入推算:上游在入口一律放行发往路由器本机网段(各网卡上的全局单播地址段与回环)的流量,推算不读路由器网卡;
// 端口放行与屏蔽 QUIC 在内核的路由规则里实现,入口一步照常判进内核。
//
// 测试资源:测试端口段里的 3、4 号端口(testenv.Port,本包默认段 2230–2239;只有 5 个端口的段也能跑),
// 只写进配置或由内核在本包自己的网络命名空间里监听,与同段别的包用到同号端口也不冲突;网络命名空间与网卡后缀以 tp 开头;
// 不碰 WSL 默认网络。
package tproxy
