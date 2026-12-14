// Package dns 生成内核配置的 dns 段并提供 DNS 设置接口。
//
// 做了什么:
//   - 接口:EpDNSGet / EpDNSPut 读取与整体保存 settings.DNS(保存前校验、确有变化时在后台 ApplyFull);
//     EpDirectAnswerClear 清空直连应答放行集并通知相关进程。
//   - 配置分段:kconfig.StageDNS「dns.stage」生成 dns.servers / dns.rules(含 DNS 改写)/ dns.final / dns.strategy
//     (只追加或填写这几项,前面阶段在 dns 段里写的其他项原样保留)。
//   - 默认值:settings.SectionDNS(见下文「默认值」)。
//   - 推算:Predict 按与生成一致的规则顺序推算一个域名由哪类 DNS 回答(diagnose 使用)。
//
// 登记全部在 register.go 的 init()。bad_request 的 message 以出错字段开头,如 "proxyServers[1].exit:…"。
//
// # 服务器
//
// 按 v1.14.1 新式服务器格式生成(type 为 udp / tcp / tls / https / quic / h3 / dhcp / local / fakeip;旧格式在 1.14
// 已删除)。标签:直连 dns-direct、代理 dns-proxy、节点专用 dns-node、FakeIP dns-fakeip;同类第 2 个起加 "__alt"
// 与序号(dns-direct__alt1)。settings.DNS.NodeServers 非空就生成 dns-node(internal/outbound 生成的节点出站会引用它),
// 不论有没有订阅开 NodeDNS。
//
// 代理 DNS 的 detour:服务器自己的出口;出口为空时为首个代理组(首个 urltest 组,没有就取首个组;出厂设置里是
// all-auto「自动选择」),一个组都没有时不设 detour,直接查询。不跟随 Routing.Fallback:兜底常是直连(迁移来的设置多是
// 这样),代理 DNS 跟着直连查询就会受境内污染。组里一个成员都没有时 internal/outbound 给它写 direct 一个成员,
// 查询经它直接发出,全新安装还没有订阅时照常可用。
// 引用的节点 / 组 / 链已不存在时 detour 为 reject(拒绝出站),这台服务器的查询直接失败:与 routing 对失效出口的
// 处理一致,宁可查不到也不改走直连,整份配置照常加载。detour 绝不是 direct(内核拒绝经空的直连出站查询,
// 保存时也不接受直连 / 拒绝作代理 DNS 的出口)。直连与节点专用 DNS 不设 detour。
//
// 用域名写的上游不经 detour 时设 domain_resolver,指向引导直连 DNS(首个用 IP 写的直连 DNS,没有时取首个
// dhcp:// / local;都没有时保存即被拒绝),否则内核报缺少 domain_resolver;经 detour 时由出口在远端查询,不设
// domain_resolver(否则会先用可能被污染的直连 DNS 查询)。TLS 类不写 tls 选项:内核以 server 作 SNI,
// IP 写的服务器按证书里的 IP 校验。local 用路由器的系统 DNS(OpenWrt 上是 dnsmasq),dnsmasq 把查询转给内核时会
// 形成回环,默认值不用它,引导 DNS 宜用 IP 或 dhcp://。
//
// 多上游:单个上游一条 route;同类多个上游时并发查询,先到的成功应答为准。做法是每个上游一条带同样条件的
// evaluate(各自的结果标签),随后每个标签一条 race respond(只接受 NOERROR 应答),最后一条带同样条件的 route
// 回到首个上游,在都失败或都不是 NOERROR 时给出它的应答。条件没命中时 evaluate 不发查询,对应的 respond 没有
// 结果、不命中,查询照常落到后面的落点,所以先命中的落点仍然优先。上游的 route 失败不会落到下一条规则,只能这样做。
//
// # 规则顺序(Predict 与此一致)
//
//  0. DNS 改写(settings.DNS.Rewrites 里启用的,按顺序)→ 按设置直接回答(见下文「DNS 改写」)。用户为具体域名写下的
//     回答最优先,排在本地域名、节点专用 DNS 与分流条目之前。
//  1. 本地域名与私有地址反查 → dns-lan(路由器自己的 DNS,见下文「本地域名与私有地址反查」)。
//  2. 节点专用 DNS:rule_set local-node-dns → dns-node。名单由 routing 算出并写成文件:开了 NodeDNS 的启用订阅的节点
//     服务器域名(精确,IP 不进);只有这些域名,普通网站与局域网查询都不会落到 dns-node(需求 8.4)。
//  3. 直连名单:rule_set local-direct-domain(routing 写的订阅地址主机与节点服务器域名)→ dns-direct。
//     这两步只在 routing 定义了对应标签时生成(见下文「随节点变化的名单」)。
//  4. 目标分流条目(启用的、按顺序):只取域名类匹配(domain / domain_suffix / domain_keyword / domain_regex
//     与 routing 会定义的 geosite 规则集;geoip 与 IP 段不进 DNS)。出口直连 → dns-direct;出口拒绝 → 空应答;
//     出口为节点 / 组 / 链 → FakeIP 生效时 HTTPS / SVCB 查询回空应答(predefined NOERROR)、A / AAAA 走 dns-fakeip、
//     其余查询类型走 dns-proxy,否则走 dns-proxy。HTTPS / SVCB 记录里的 ipv4hint / ipv6hint 是真实地址,客户端可以
//     直接拿来连接,绕过 FakeIP(入口白名单下这些地址不在进内核集合里,在入口就被放行);记录里的 ech 会让浏览器用
//     ECH,嗅探到的只是外层的公共名,按域名分流就会错配。空应答之后客户端照常用 A / AAAA。直连类落点不拦:
//     应答本来就是真实地址。
//  5. 兜底(Routing.Fallback):直连 → dns-direct;拒绝 → 空应答;否则同第 4 条的代理规则。兜底规则不带条件,
//     总会命中;dns.final 为同一类上游的首个(拒绝时为 dns-direct),只作内核的后备。
//
// 规则一律 type default、动作显式写出(route 也写,否则上游编码时丢掉 server);不在规则上写 strategy
// (规则里有 query_type、evaluate 等时内核进入新模式,规则上的 strategy 会被拒绝)。
// 域名类项与 routing 生成 route 规则时同样规范化:去空白、转小写、去掉末尾的点、非 ASCII 换成 Punycode,
// 写法不合法的项与不合法的正则跳过(内核只把查询名转小写,不改规则里的写法)。同一落点的域名类项合成一条
// 规则(内核里同组取或),每个规则集单独一条(同一条规则里规则集与域名项是且的关系)。规则集只引用 routing 会
// 写进 route.rule_set 的:启用条目引用、公共规则集写法、RuleSetDir 下已有非空的「<名>.srs」,否则内核找不到它、
// 整份配置加载失败。拒绝 → predefined,rcode NOERROR、没有记录(对任何查询类型都给空应答)。
//
// FakeIP 生效 = 设置开启且 TProxy.Mode 不为 off(没有透明代理时,发给终端的假地址没人接)。查询不分来源终端:
// 终端策略为全部直连的终端查询走代理的域名,拿到的同样是 FakeIP 地址,要进内核换回域名后再直连(所以 tproxy 在
// FakeIP 生效时不按 MAC 在入口放行终端)。dns-fakeip 只在生效时生成;IPv6 段只在透明代理开了 IPv6 时写。
// dns.strategy 取设置里的值;透明代理开着(Mode 不为 off)却没开 IPv6 时一律为 ipv4_only:这时 IPv6 流量不进内核,
// 终端拿到 IPv6 地址就会绕开代理直连(该走代理的网站打不开或泄漏),所以 AAAA 回空应答、只给 IPv4。保存 DNS 之后
// 才关掉透明代理 IPv6 的,生成时同样收成 ipv4_only。
//
// 不开 dns.reverse_mapping:它让内核按查询过的地址反推出域名,再拿这个域名匹配路由规则,routing 的推算
// 看不到这一层,两边的判断会对不上。
//
// 本段不设 route 段:route.default_domain_resolver 由 routing 设为 dns-direct。本段只决定怎么回答,不改 dnsmasq 的
// 配置与角色(需求 8.2 / 8.3)。
//
// # DNS 改写
//
// settings.DNS.Rewrites 每条为域名(domain)、匹配方式(match:exact 只匹配这个域名,suffix 连同它的所有子域名)、
// 回答的地址(addresses,IPv4 / IPv6,1–8 个)与开关(enabled);最多 256 条,按顺序取第一条命中的启用条目。
// 只支持「域名 → 地址」:按另一个域名的地址回答需要内核替终端查询那个域名,上游内核做不到(predefined 只回固定写下的
// 记录,写 CNAME 时不会接着查询),要新的内核补丁,列为后续(需求 8.7)。
// 用上游 v1.14.1 的 predefined 规则动作生成,每条改写的每个匹配条件三条规则,都排在其余规则之前:
//   - query_type A → 回答其中的 IPv4 地址,query_type AAAA → 回答其中的 IPv6 地址,没有这种地址时空应答(NOERROR);
//   - 不带 query_type 的一条 → 其余类型一律空应答:HTTPS / SVCB 记录里的地址提示会让终端绕过改写,MX、TXT 等也不该
//     再拿这个域名去问上游;
//   - 应答记录 TTL 60 秒(改了设置之后终端最多过这么久就用上新地址);查询策略只取一种地址时另一种不回答,与上游应答
//     一致(透明代理没开 IPv6 时 AAAA 一律空应答)。
//
// 不用 hosts 类服务器:它只认完整域名,A / AAAA 以外的查询与没命中的名字都回 NXDOMAIN(终端会当作整个域名不存在),
// path 为空时还会读系统 hosts 文件。上游 predefined 的两个特点决定了写法:应答记录不按查询类型筛选,所以 A、AAAA 与
// 其余类型分开写;记录名以「*」开头时换成查询名,所以完整匹配写一条 domain 条件、记录名就是这个域名,后缀匹配另加一条
// 「.域名」的 domain_suffix 条件(只命中子域名)、记录名写成「*.域名」。上游换名时按查询名原样比较后缀(区分大小写),
// 大小写混写的查询拿到的子域名应答记录名对不上,多数设备会丢弃;设备一般按小写查询。
//
// 改写只回答经 DNS 规则的查询:终端经劫持(或经 dns-in 手动转发)进内核的查询。内核拨号时的域名查询指定了服务器
// (domain_resolver),不经规则,不受改写影响;劫持关闭时终端的查询由 dnsmasq 回答,改写同样不生效。终端拿到改写的地址
// 后照常连接,经过内核时按嗅探到的域名与这个地址分流(嗅探不改写目标地址)。
//
// # DNS 劫持与 dnsmasq
//
// DNS.Hijack 开着(出厂默认)时,局域网发往 53 端口的查询在透明代理入口改指内核(tproxy 的 dns_mode hijack,routing
// 生成 protocol dns → hijack-dns),由本段的规则回答。劫持关闭时终端的查询照常由 dnsmasq 回答、不进内核:面板与
// 安装包都不改 dnsmasq 的上游,dns-in 入站只接手动配置的转发。这时 FakeIP、节点专用 DNS 与本段的分流都不对终端
// 生效,按域名分流只靠内核嗅探出的域名;所以入口白名单要求劫持开着(见「保存校验」)。
//
// # 本地域名与私有地址反查
//
// 劫持开着时终端发给 dnsmasq 的查询也被内核拿走,DHCP 主机名、dnsmasq 的本地域、/etc/hosts 与私有地址的反查(PTR)
// 只有路由器自己的 DNS 答得出。所以规则第 1 条把这两类查询交给 dns-lan(UDP 127.0.0.1:53,即 dnsmasq,不经出站),
// 其余查询照旧由内核回答,不改 dnsmasq 的配置(需求 8.2):
//   - 本地域:读 /etc/config/dhcp(只读)里第一个 dnsmasq 段的 option domain;文件不存在或没有 dnsmasq 段时按 OpenWrt
//     缺省的 lan,段里没写 domain 时不加。dnsmasq 缺省 local=/lan/,对本地域不外转,不会成环;
//   - 私有地址反查区:10、172.16–31、192.168、169.254 的 in-addr.arpa,fd00::/8 与 fe80::/10 的 ip6.arpa,都在 dnsmasq
//     bogus-priv 自己回答的范围里。dnsmasq 段写了 option boguspriv '0' 时不加:dnsmasq 会把它们转给上游,经劫持又回到
//     内核,形成回环;
//   - 内核的 DNS 入站就在 127.0.0.1:53(Kernel.DNSInboundPort 为 53)时整条不生成:dns-lan 会指回内核自己。
//
// Predict 对这类域名给 Resolver system、Server dns-lan。
//
// # 保存校验
//
// DNS 改写(停用的条目也核对):域名按 routing.NormalizeDomain 规范化,不接受通配符与 IP;匹配方式为 exact / suffix;
// 地址 1–8 个,都是不带区域的 IP 字面量(IPv4 映射的 IPv6 地址要写成 IPv4),同一条里不重复;域名与匹配方式都相同的
// 条目只能有一条(后面那条永远命中不了);最多 256 条。字段路径如 "rewrites[2].addresses"。
// 地址写法(见 settings.DNSServer:前缀、IP、域名、端口、路径都核对;dhcp:// 与 local 只用于直连 DNS;代理 DNS
// 不能用本机或局域网地址;直连与节点专用 DNS 不能指向内核自己的 DNS 入站)、每类最多 8 个且不重复、直连与代理
// 至少各一个、域名写的上游有引导 DNS、代理 DNS 的出口存在(组、链查设置,节点经 NodeSource 在 Store.Update
// 之外取;停用的链不行)、FakeIP 地址段合法且不与局域网常用段、回环、组播、保留段及 TUN 地址重叠(只在开启 FakeIP 时
// 核对,保存与生成都一样:关着时留着的旧地址段不生效,开启时再核对)、Strategy 取值。
// 与 routing 对称:透明代理开着且目标分流的入口模式为白名单时不能关闭 FakeIP(fakeip.enabled 回 bad_request,
// 提示先把入口模式改成黑名单),也不能关闭 DNS 劫持(hijack 回 bad_request),因为入口白名单下按域名走代理的网站
// 要拿到 FakeIP 地址才会进内核,而劫持关闭时终端的查询拿不到 FakeIP(见上文「DNS 劫持与 dnsmasq」)。
// bad_request 的消息为「字段:原因」,detail 为 model.FieldDetail(字段的 JSON 路径,如 "fakeip.inet4Range";
// routing、tproxy 同一写法)。
//
// # 随节点变化的名单
//
// 节点专用 DNS 与直连名单随节点变化,本段只引用 routing 写出的本地规则集文件的标签(local-node-dns、local-direct-domain),
// 不把名单写进规则:节点增删、换服务器时 DNS 段不变,内核管理只热替换出站,内核按文件变化重新加载名单(见 routing 的
// doc.go)。是否引用只看 routing.LocalSets 是否定义了这个标签(名单为空也定义)。引用的两份文件只有域名:DNS 规则引用含
// IP 段的规则集时,内核在没有 query_type 等条件的配置里会进入旧模式,按预匹配把查询先发给直连 DNS 再看地址,泄漏查询,
// 所以直连名单的 IP 另成一份(local-direct-ip),只给 route 规则用。Predict 经 routing.InRuleSet 按同一份名单判断。
//
// # 直连应答(内核 direct_answer 能力)
//
// 配置字段是 tun 入站上的 "direct_answer" 选项,由 tproxy 分段写(条件与写法见 tproxy 的 doc.go),servers 取本段
// 生成的直连 DNS(dns-direct 与它的 __alt)。本段不在 DNS 服务器对象上写任何扩展字段:内核读 DNS 服务器时不认
// direct_answer,写了整份配置加载失败。节点专用 DNS 不在 servers 里:节点服务器地址的去向由分流决定,不一定直连。
//
// EpDirectAnswerClear:非 Linux 回 not_supported;设置未开时 Enabled 为 false、什么都不做。设置开着时先记下这次清空的
// 时刻(tproxy.MarkDirectAnswerCleared,内核工作目录下的 direct-answer.cleared),之后生成的 tun 入站 direct_answer.key
// 随之改变:内核没在运行、或没有处理清空通知时,下次按新配置启动也不按旧存档恢复放行集;记不下时 Errors 写明。再经
// ports.Clash 读内核能力,缺 direct_answer 或读不到时不再往下做、Errors 写明原因(不发信号,不报成已清空)。
// 有能力时扫描 /proc 按进程特征精确找进程,逐个发信号,一步失败不影响其余步骤:
//   - 内核:exe 指向 ports.Paths.KernelBin(解开符号链接后的真实路径)且参数里有 run 子命令,发 SIGUSR1,
//     Signaled 记「<内核文件名>[pid]」。信号送达不等于已清空:通知前后各读一次两个放行集
//     (`nft -j list set inet wayfinder <集合>`,只读,不写任何规则),2 秒内某一次读到「通知之前就在的地址一个都不剩」,
//     该集合才记入 Flushed;清空之后新的直连应答写进来的地址照常保留,不影响结论。到时限仍有旧地址、集合不存在
//     (内核没有建立放行集)或读不出来时,Errors 写「放行集 <集合> 未确认已清空:<原因>」;
//   - dnsmasq:comm 与 exe 基名都是 dnsmasq,发 SIGHUP 清空它的缓存,让终端重新查询,Signaled 记 "dnsmasq[pid]";
//   - 排除僵尸与正在退出的进程;pidfd_open 固定进程后复核启动时刻、exe、comm 与命令行都没变,再 pidfd_send_signal;
//     内核没有 pidfd(ENOSYS)时复核后用 kill。不用 killall,不按名字批量发。
//
// 与内核扩展的约定:
//   - 放行集为 nft 表 inet wayfinder 下的集合 direct_answer4 / direct_answer6,由内核建立和删除;
//   - 清空放行集的约定信号为 SIGUSR1:内核登记处理,收到后清空这两个集合。上游 v1.14.1 的 run 只登记
//     SIGINT、SIGTERM、SIGHUP,Go 运行时对没人登记的 SIGUSR1 什么都不做,所以面板只在内核声明 direct_answer
//     能力时发它;绝不给内核发 SIGHUP(run 收到 SIGHUP 会在进程内重新加载配置)。内核还没登记 SIGUSR1 时,
//     集合里的旧地址都还在,上面的核对如实回报未确认。
//
// # 默认值
//
// 面向中国大陆旁路由:
//   - 直连 DNS:阿里 223.5.5.5 与腾讯 DNSPod 119.29.29.29,明文 UDP,境内查询快,两家并发互为冗余;都用 IP 写,
//     也就是引导 DNS;
//   - 代理 DNS:Google 的 DoH,用 IP 写(https://8.8.8.8/dns-query),经默认节点组查询,不受境内污染;用 IP 写,
//     出口无论能否在远端查询域名(如 WireGuard 节点)都不必先查询 DoH 主机的地址。出口取首个 urltest 组
//     (internal/outbound 登记的出厂默认组里是 all-auto「自动选择」),没有就取首个组;一个组都没有时出口留空,
//     生成时按出口为空处理(见上文「服务器」);
//   - FakeIP 开启,IPv4 段 198.18.0.0/15(RFC 2544 基准测试保留段,不承载真实流量);不预设 IPv6 段(透明代理
//     默认不开 IPv6),需要时可填 fc00::/18(本地唯一地址空间,避开 OpenWrt 局域网常用的 fd00::/8);
//   - Hijack 开启:把局域网 DNS 劫持进内核统一分流;
//   - Strategy prefer_ipv4(透明代理没开 IPv6 时生成为 ipv4_only);
//   - DirectAnswer 关闭:依赖内核扩展能力,上游内核不具备;
//   - 节点专用 DNS 为空。
//
// # 推算
//
// Predict(ctx, in, t):t.Domain 为空时 Resolver none;命中 DNS 改写时 Resolver rewrite、没有 Server,Answers 为按查询
// 策略回答的地址(「A <地址>」「AAAA <地址>」);否则按上面的顺序找第一个命中的落点(域名按同样的规范化
// 比较,规则集经 routing.InRuleSet,它的错误原样返回):直连 → direct / dns-direct;节点专用 → direct / dns-node;
// 代理 → FakeIP 生效时 fakeip / dns-fakeip(指 A / AAAA 查询),否则 proxy / dns-proxy;拒绝 → none、没有 Server。
// 多上游时 Server 为该类首个上游的标签。
//
// # 与其他模块的衔接
//
//   - internal/outbound:开了 NodeDNS 的订阅,其节点出站设拨号 domain_resolver: dns-node(仅当 NodeServers 非空)。
//     节点服务器域名的拨号查询经 domain_resolver 直接交给 dns-node、不经 DNS 规则,需求 8.4 要靠这一步;本段第 2 条
//     只管局域网与内核里其他经规则的查询。
//   - internal/kconfig 的 kernel.experimental:cache_file 开 store_fakeip,FakeIP 映射在内核重启后不丢。
//   - routing:规则里域名的规范化直接用 routing 导出的 NormalizeDomain / NormalizeSuffix / NormalizeKeyword(与 routing、
//     diagnose 同一份);「哪些公共规则集写进配置」本包按 routing 的规则另写了一份(match.go 的 ruleSetDefined),
//     routing 的写入条件变了,这里要跟着改。
//   - tproxy:PredictEntry 判「直连应答旁路」时不认节点专用 DNS(dns-node 及其 __alt)的结论:它回答的 Resolver
//     也是 direct,但它不在 direct_answer 的 servers 里。tproxy 保存 TUN 地址时核对不与开启的 FakeIP 段重叠,本包保存
//     FakeIP 时做反方向的核对;两者仍重叠时本段生成报 fakeip.inet4Range / inet6Range 的 bad_request。
//   - 内核扩展:上面「直连应答」一节的放行集与信号契约。
//
// # 测试资源
//
// 端口 testenv.Port(t, 2..3),网络命名空间后缀以 dn 开头;不碰 WSL 默认网络。kernel_check_test.go 经
// test/wsl/run.sh 用上游内核 check 几份样例配置,再在本包的网络命名空间里(只有回环)真正启动一次并查询。
// directanswer_linux_test.go 在网络命名空间里建与内核同形状的放行集,核对只读读取与清空结论(不起内核)。
package dns
