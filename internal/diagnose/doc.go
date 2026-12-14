// Package diagnose 规则页推算与真实路由诊断。两者的结果都用 model.RouteTrace 表示:
// DNS(直连 / 代理 / FakeIP / 命中缓存 / 系统 / DNS 改写 / 无需查询)→ 入口(进内核 / 入口旁路)→ 规则 → 出口。
//
// # 接口
//
//   - EpRulesLookup(POST /rules/lookup):推算一个域名、IP(可带端口)、带协议的 URL 或关键字会怎么走;
//   - EpRouteDiagnose(POST /diagnose/route):真实访问一次并观察内核,三种方式见下文。
//
// 输入规范化:去空白、转小写、去掉末尾的点,国际化域名经 golang.org/x/net/idna 转成 ASCII(不检查连字符位置,
// 允许下划线);每段 1–63 字节、总长不超过 253,最后一段全是数字的不算域名;IP 可带方括号,不接受区域标识;
// 端口 1–65535;整个输入不超过 2048 字节。不合法时回 bad_request,message 以出错的字段(query / target / method /
// mode)开头。
//
// 输入快照:设置经 ports.Use[settings.Store];内核能力经 ports.Use[ports.Clash] 的 Capabilities,能力探测回
// kernel_unreachable 或 unavailable 时视为内核不在跑(按无扩展能力推算并加 kernel_stopped),其他错误原样返回;
// 运行目录取本包模块启动时的 env.Paths(模块没启动时回 unavailable)。三者经 kconfig.NewInput 组成推算输入。
// 另经 ports.KernelController(有就用,没有不报错)读内核状态:正跑着直连兜底(state running 且带 Error)时管理接口
// 照常应答,推算加 kernel_fallback 说明透明代理没有生效。
//
// # 规则页推算
//
// DNS 一步取 dns.Predict,入口一步取 tproxy.PredictEntry,规则一步取 routing.Explain;出口为推算的出口,出口是组
// 且内核在跑时按 Clash.Proxies 的 Now 逐级展开 Chain(组 → … → 节点,最多 16 层,遇环即停),不在跑时只给出口本身。
// 入口旁路时不进内核、规则不参与,出口为直连。
//
// 推算不发起真实连接,唯一的例外:目标是域名、推算为直连 DNS 且内核在跑时,经内核的 DNS 路由(Clash.DNSQuery)
// 做一次真实查询,拿到的地址用来判入口(入口集合按地址判定),应答写进 DNS 一步,拿到应答时加 dns_queried;查询失败或
// 没有地址时原样记在 DNS 一步的 Error 里(没有地址为 not_found;查询失败时不加 dns_queried),推算照常继续。
// 推算命中 DNS 改写时(dns.Predict 给出 rewrite 与改写的地址),地址就在设置里,不查询,入口按其中第一个地址判定。
//
// 拿不到地址时(关键字;代理 DNS 在远端查询,推算不替终端去查;DNS 拒绝给空应答;直连查询失败或内核不在跑),
// tproxy.PredictEntry 只要入口有地址集合就无从判定,按它的约定回 bad_request。这不是请求的错:入口一步留空并加
// entry_needs_address,规则与出口按进内核给出。目标是生效的 FakeIP 段里的地址时,内核会把它换回当初查询的域名
// 再按域名分流(没有记录时断开连接),推算不知道是哪个域名,按地址推出的规则是错的:只给入口一步,加 fakeip_address。
// 命中劫持 DNS 的规则(目标端口 53 且开了 DNS 劫持)时查询由内核的 DNS 回答、不经出站:没有出口一步,加 dns_hijacked。
//
// 其余错误原样返回,如规则集文件缺失时 routing 的 not_found、节点来源未接线时的 unavailable、只接管 IPv4 又开了
// strict_route 时 tproxy 对 IPv6 目标的 conflict。
//
// 来源终端(RuleLookupRequest.Source,可选):给了才按终端策略推算。IP 为单个地址(不能写网段或带网卡区域),MAC 为
// 6 字节的以太网地址,至少给一个,写错回 bad_request(消息「字段:原因」,detail 为 FieldDetail:source、source.ip 或
// source.mac)。主机名按 IP 或 MAC 从本机 DHCP 租约里取(routing.LeaseHostname;内核的 source_hostname 也只认租约),
// 旁路由上没有租约,按主机名写的终端策略推算时不会命中。来源填进 routing.Target 后,routing.Explain 按与生成配置同一份
// 规则顺序判定(命中的终端策略排在目标分流条目之前,覆盖它们),tproxy.PredictEntry 按 MAC 判入口旁路(只在 FakeIP
// 关闭时有这一步:FakeIP 生效时按 MAC 直连的终端也进内核,FakeIP 换回域名后由终端策略直连);不给来源时
// 只按目标分流推算,终端策略不参与。
//
// # 真实路由诊断
//
// 请求:target 为域名、IP 或完整 URL,只给主机时按 https:// 访问,只允许 http / https,不得带用户名与密码;method 为
// GET(默认)或 HEAD;mode 为下面三种之一。整个诊断限时 20 秒,其中 DNS 查询 5 秒、访问(拨号到拿到应答头)10 秒,
// 访问超时后仍有时间读连接表、推算与组装。结果带 StartedAt 与 DurationMs。
//
// 三种方式共用同一套探测,差别只在 DNS 问谁、访问从哪里发起:
//
//  1. DNS 一步(目标是域名时):真实查询,按 settings.DNS.Strategy 查 A / AAAA(模拟终端只查 A)。判定:应答地址
//     落在生效的 FakeIP 段(与 dns 包一致:设置开启且透明代理不为 off,IPv6 段要透明代理开了 IPv6)→ fakeip
//     (服务器 dns-fakeip);内核不在跑 → system(服务器为查询对象);推算为 DNS 改写时不等日志(改写不向上游查询,
//     没有查询记录):应答里的地址都在改写的地址之中 → rewrite,对不上(别处回答的,如 dnsmasq 缓存里的旧应答)→ system;
//     否则订阅内核日志流(Clash.Stream(StreamLogs),level 为 debug)找这次查询的应答记录:cached / optimistic → cache,
//     exchanged → 按 dns.Predict 给出 direct / proxy 与服务器;等不到(或日志流出错)→ 按推算给出并加
//     log_stream_timeout(日志流出错时参数 error 为原因)。日志流订阅后先等第一条消息(最多 300 毫秒)再查询,
//     只认查询之后的记录,第一条结论为准;拿到应答后最多再等 1.5 秒。查询失败时按推算标、Error 带原因(超时为
//     timeout,其余 unavailable)。没拿到地址时真实终端也访问不了,结果停在 DNS 一步。
//  2. 访问:按域名访问时只拨 DNS 一步给出的地址(按应答顺序逐个回退,剩余时间均分给没拨的地址,每个至少 2 秒),
//     不让 HTTP 客户端自己再查一次。访问期间每 200 毫秒读一次内核连接表(Clash.Connections),每拨通一条连接立即
//     读一次,拿到应答头后(连接仍开着)再读一次。只等到应答头,不读应答体,不跟随跳转,原样给出首个应答;状态码、
//     延迟与错误(超时为 timeout;经回环入站却一条连接都没拨通为 kernel_unreachable;其余如拒绝连接、重置、证书不对
//     为 unavailable,原文进 message)写进出口一步。连接表一次都没读成功时返回那次的错误,不把「没读到」当成「没找到」。
//  3. 组装入口、规则与出口,观察优先(见下)。
//
// 组装:
//
//   - 内核不在跑:透明代理入口随内核撤掉,入口旁路、直接出去,不推算;
//   - 连接表里找到这次访问:进内核,入口的方式与集合取推算(推算为旁路时取透明代理的生效方式),规则文字与出站链
//     取内核原样;出口与推算一致时沿用推算的条目归属,不一致时加 prediction_mismatch,规则来源记为目标分流(内核
//     规则为 final 时为兜底);
//   - 拿到应答而表里没有:入口旁路(进了内核的连接在访问结束前一直在表里),集合取推算;推算进内核时加
//     connection_not_observed;
//   - 访问失败且表里没有:分不清是内核断开了连接(拒绝、出站失败)还是入口放行后失败,按推算给出入口、规则与出口
//     (出口是组时按内核当前的选择展开),推算进内核时加 connection_not_observed。
//
// 推算对象:目标地址取终端实际连上的地址(多地址回退时不一定是第一个),FakeIP 地址不带(内核会换回域名),内核诊断
// 不带(内核看到的是域名)。来源取这次连接的源地址(内核诊断为回环入站上的 127.0.0.1),模拟终端取它的租约地址并带上
// MAC:终端策略按来源匹配,不带来源时命中终端策略的访问会被误判为与推算不一致。
//
// 认连接:只认源地址与源端口是这次访问某条连接的本地端点、且目标端口一致的连接。本地端点在本机(或模拟终端的命名空间)
// 里同一时刻唯一,透明代理与回环入站都原样保留源地址与源端口;不比对目标主机或目标地址,免得把别的终端访问同一网站的
// 连接认成这一次。访问的连接一直留到组装结束才关:HTTP 客户端关连接时只把截止时间设到过去(打断读写,TLS 握手因此
// 能按时取消),套接字由本包最后统一关掉,访问出错后连接仍在内核连接表里,便于观察。
//
// 证书校验:与浏览器一致,按系统根证书校验(OpenWrt 上由 ca-bundle 提供,上游 urltest 也校验)。不校验会把被劫持、
// 伪造证书的应答当成访问成功;证书不对时如实报访问错误(unavailable,原文进 message)。
//
// # 三种方式与各自的局限
//
//   - self 面板自测:从路由器本机发起,向本机 LAN DNS(127.0.0.1:53,通常是 dnsmasq)查询。局限:本机自身的流量与
//     局域网终端的入口路径不同。auto_redirect 下本机连接经 nft output 链进内核,终端经 prerouting;按 MAC 放行(FakeIP
//     关闭时才有)只对终端生效;纯 tun 下本机连接经策略路由进 tun。所以入口一步代表「本机视角」,要看终端视角用
//     virtual_client。
//   - kernel 内核诊断:经内核的回环混合入站(127.0.0.1 + settings.Kernel.LocalInboundPort,为 0 时回 not_supported;
//     内核不在跑时回能力探测的错误)以 HTTP 代理方式访问,主机名交给内核,DNS 由内核完成;DNS 一步经 Clash.DNSQuery
//     补充,没有地址也照常访问。一律进内核并加 kernel_mode_no_entry:这种方式不经过透明代理入口,看不到入口旁路。
//   - virtual_client 模拟局域网终端:只在 Linux 上可用(其他平台回 not_supported),见下一节。它最接近真实终端,
//     局限是只用 IPv4、要临时接进 LAN 网桥,旁路由上要改指本机(结果不代表某台按主路由上网的真实终端)。
//
// # 模拟局域网终端
//
// 同一时刻只允许一个,并发请求回 conflict。步骤:
//
//  1. 找 LAN 网桥:候选依次为 ubus call network.interface.lan status 给的 l3_device 与 device(OpenWrt),最后是 br-lan;
//     只认 ip -o link show type bridge 列出的网桥。DSA 下 l3_device 可能是 br-lan.1 这类 VLAN 网卡(不是网桥),
//     这时落到 br-lan;网桥开了 VLAN 过滤时新接入的端口进网桥的默认 PVID,局域网不在默认 VLAN 时取不到地址(DHCP 超时)。
//     WSL 这类没有 ubus、也没有 br-lan 的系统回 not_supported。
//  2. 建临时网络命名空间与一对 veth:一端接到网桥并启用,另一端直接建进命名空间,用随机的本地管理单播 MAC。命名空间里
//     关掉 IPv6(主路由的 RA 会给终端一条绕开本机的 IPv6 默认路由,而改指只管 IPv4)与反向路径过滤(拿到地址前没有路由,
//     DHCP 应答会被当成来源不可达而丢掉)。所以模拟终端只用 IPv4:DNS 只查 A,IPv6 目标访问不通。
//     名字:生产用 wf-vc(命名空间)与 wf-vc-h / wf-vc-c(veth 两端),开始前先删掉上次异常退出留下的同名网卡与命名空间;
//     测试经包内参数换成 testenv.Netns / IfName 给的名字(前缀 wf-r-,后缀 dg)。
//  3. DHCP 入网:本包自写的最小客户端(DISCOVER / OFFER / REQUEST / ACK,按 0.5、1、2、4 秒退避重发,整轮限时 6 秒且
//     不超过诊断时限),UDP 套接字绑定终端网卡,在命名空间里收发。不用 OpenWrt 自带的 udhcpc:「有就用它、没有用自写的」
//     是两套实现,而 udhcpc 还要靠外部脚本交回租约参数;自写客户端的时限、错误与 RELEASE 都由诊断自己控制,在 WSL 里同样能测。
//  4. 改指:DHCP 给的网关不是本机(或没给网关)时,把终端的默认路由与 DNS 改指本机在终端网段里的地址(旁路由形态),
//     VirtualClient.Repointed 为真并加 gateway_repointed;本机在终端网段里没有地址时回 not_supported。没改指时 DNS 用
//     DHCP 下发的;DHCP 没下发 DNS 时不退到网关,DNS 一步报 unavailable(真实终端同样没有 DNS)。
//  5. 在命名空间里做 DNS 查询与访问,判入口与出口的方法同 self。
//  6. 清理,无论成败都做,按建立的逆序撤销:发过 REQUEST 就发 RELEASE(终端已配好地址且服务器标识在终端网段里时单播,
//     其余广播,单播出错也改广播),再停掉命名空间线程、删 veth 与命名空间。清理用的命令不受诊断时限约束(每条最多 10 秒),
//     失败只记日志。
//
// 在命名空间里执行:runtime.LockOSThread + unix.Setns 把一条锁定的线程切进命名空间,DHCP、DNS 与 HTTP 的套接字都在这条
// 线程上创建(套接字属于创建时线程所在的命名空间)。选它而不选「ip netns exec 跑隐藏的辅助子命令」:不必登记子命令、不必
// 把结果序列化回传,访问与连接表观察用同一套代码。这条线程锁定后不再解锁,goroutine 结束时运行时随之销毁线程,切过命名空间
// 的线程不会回到调度器里。拨号只接受 IP 字面量地址:按主机名拨号时标准库会在别的线程上查 DNS,那些线程在默认命名空间里。
//
// 缺少 ip 命令(OpenWrt 上需要 ip-full)、建不出命名空间或 veth(需要 kmod-veth)、找不到 LAN 网桥、本机不在终端网段时回
// not_supported,detail 为 {"notes":[{"code":"virtual_client_unsupported"}]};其他系统操作失败为 internal,DHCP 等不到
// 应答为 timeout,服务器回 NAK 为 unavailable。
//
// # 说明码
//
// model 里的 gateway_repointed(参数 dhcpGateway / dhcpDns / repointedTo)、log_stream_timeout、kernel_mode_no_entry、
// kernel_stopped、virtual_client_unsupported;本包新增的(文案由前端按 Code 映射):
//
//   - kernel_fallback:规则页推算时内核正跑着直连兜底配置(内核状态为 running 且带 Error):透明代理没有生效,
//     局域网流量不进内核,推算按当前设置给出;参数 reason 为改用兜底的原因;
//   - dns_queried:规则页推算为了判入口,经内核做了一次真实的直连 DNS 查询,DNS 一步的应答来自这次查询
//     (查询失败时不加,原因看 DNS 一步的 Error);
//   - connection_not_observed:推算应进内核,但访问期间内核连接表里没有这次访问(被拒绝、内核没登记,或其实在入口放行了);
//     参数 rule / exit 为推算的规则与出口;
//   - prediction_mismatch:内核实际选择的出口与按当前设置推算的不一致(设置可能还没下发到内核);参数 predicted / actual
//     为两边的出口标签;
//   - entry_needs_address:规则页推算拿不到目标地址,而透明代理入口要按地址判定,入口一步留空,规则与出口按进内核给出;
//   - fakeip_address:规则页推算的目标是 FakeIP 地址,内核按它对应的域名分流,推算只给入口一步(请改用域名推算);
//   - dns_hijacked:规则页推算命中劫持 DNS 的规则,查询由内核的 DNS 回答,不经出站,没有出口一步。
//
// 同一个码在一条结果里只出现一次。
//
// # 依赖
//
// 本包 import routing / dns / tproxy,只用 routing.Explain、dns.Predict、tproxy.PredictEntry 与 tproxy.Status,经 service
// 的函数字段调用,单元测试换成替身。其他模块的能力(settings.Store、ports.Clash)在用到的那一刻 ports.Use,拿不到就如实返回它的
// unavailable 错误。
//
// # 测试资源
//
// 端口 testenv.Port(t, 0..4)(只写进配置或在本包的网络命名空间里监听,与同段别的包用到同号端口也不冲突),网络命名空间 /
// 网卡后缀以 dg 开头;集成测试的拓扑全部在 wf-r-dg* 命名空间里,不在 WSL 默认网络里建任何东西。单元测试里的回环服务用
// 系统分配的端口。
//
// 跨包测试(crosspkg_test.go、crosspkg_kernel_test.go):规则页推算与真实路由诊断接真实的 routing / dns / tproxy(设置、
// 节点来源与内核管理接口用替身,公共规则集为测试写出的 .srs),核对典型目标的每一步与三个包之间的结论;再跑全部已登记的
// 配置分段(出站分段在 internal/outbound,本包不 import,用测试里登记的 diagnose.standin.outbounds 替身)生成完整配置,
// 经上游内核 check,并在命名空间里以 auto_redirect 启动,核对 nft 表与策略路由装上、停止后清掉。
// crosspkg_terminal_linux_test.go 再接上一台局域网终端(MAC 为全部直连的电视)与上游的网站、直连 DNS:FakeIP 生效时
// 终端拿 FakeIP 地址经内核直连打开走代理的网站,FakeIP 关闭时在入口放行。
package diagnose
