// Package routing 目标分流(按目的地)、终端分流(按来源终端)与链式代理。
//
// # 接口
//
// register.go 为下列接口挂实现;请求与响应类型见 apiregistry/endpoints.go。
//
//   - EpRoutingGet / Put / EntryPatch / Reset:目标分流设置。PUT 整体替换并校验:条目 id 唯一(不填则生成)、
//     名称非空、匹配条件按内核写法(规则集名为 geosite- / geoip- 开头的公共规则集,正则为 RE2)、出口存在
//     (节点出口经 NodeSource 核对,拿不到时如实报 unavailable)。内置条目不得删除、改名或改匹配条件,
//     可改出口、开关与顺序,需要原样时恢复默认;builtin 标记以已保存的为准,客户端给的不采用。
//     EntryPatch 只改开关与出口;Reset 对 settings.SectionRouting 重新填默认值后保存。
//   - EpRuleSetsList / Update:规则集的本地状态(被条目引用的在前,其后是目录里其他已下载的公共规则集),
//     最近一次下载失败的标出来源里没有(missing)或原因与时间(立即更新、定时更新与后台补下载都算,下载成功即清空;
//     只记在内存里,面板重启后从下一次下载重新记);立即下载被启用条目引用的全部公共规则集,逐个汇报。立即下载总时限 90 秒:境外地址丢包时每个地址都要等到
//     60 秒超时,一批会拖十几分钟;到期没下载完的记为失败(原因「超时」),照常返回,还没有文件的由后台下载补上。
//   - EpTerminalsList / Create / Update / Delete / Reorder:终端策略,数组顺序即优先级;Reorder 须列出全部 id。
//   - EpLanClients:局域网终端及其生效策略,来源为 dnsmasq 租约(/tmp/dhcp.leases)与 IPv4 邻居表(/proc/net/arp)。
//     旁路由上 DHCP 由主路由发放、本机没有租约,终端只来自邻居表、没有主机名,照常列出。
//   - EpChainsList / Create / Update / Delete、EpChainTest:链式代理。删除仍被引用的链回 409:message 列出前 5 处
//     引用方的称呼(如「分流条目「国外网站」、终端策略「客厅电视」 等 7 处」,与删除节点组的写法一致),
//     detail 为 ReferencesDetail(分流条目、兜底出口、终端策略、组成员、其他链的跳点、共享网络、DNS 服务器;每项带
//     section、id、name、field 与给人看的 label,DNS 服务器的 label 不带地址);
//     EpChainTest 经 ports.Prober 以交互优先级同步测一次。
//
// bad_request 的消息为「字段:原因」,detail 为 model.FieldDetail(出错字段的 JSON 路径,如 "entries[2].match.domains[0]";
// dns、tproxy 同一写法)。
// 保存后在后台下发:链式代理用 ApplyOutbounds(改了名、且被分流 / 终端策略 / 共享网络 / DNS 引用时用 ApplyFull),
// 其余用 ApplyFull;设置实际没有变化时不下发。
//
// # 配置分段
//
// kconfig.StageChains "routing.chains":第一跳直接引用它现有的标签;之后每一跳复制节点出站定义、detour 指向上一跳,
// 最后一跳以链名为标签,中间跳点的标签为「<链名> · <跳序号>」。节点出站经本包只含节点类型的小登记表读回,
// 同时有 tcp 与 udp 的 network 写成空。停用的链、跳点失效(节点已删、不是节点、WireGuard 或自带 detour 的节点
// 不在第一跳、成环)的链
// 生成同名的 block 出站:引用它的流量被断开,不会错走别的出口,整份配置照常加载。
//
// kconfig.StageRoute "routing.route":只追加或填写 rules、rule_set、final、default_domain_resolver(dns-direct)、
// find_neighbor 与 dhcp_lease_files,前面阶段已设的字段原样保留。规则顺序固定(Explain 按同一顺序推算):
//
//  1. {"action":"sniff"};
//  2. Kernel.DNSInboundPort > 0 时 dns-in 入站 → hijack-dns;DNS.Hijack 开启时 protocol dns → hijack-dns;
//  3. 私有与保留地址段(内核 ip_is_private 认作私有的全部地址,加上 0.0.0.0/8、100.64.0.0/10、192.0.0.0/24、
//     240.0.0.0/4)扣掉必须进内核的段(FakeIP 地址池、走代理 / 拒绝的自定义 IP 段)后的 ip_cidr → direct:与入口旁路
//     local-bypass 用同一份保留段、同一种扣法,纯 tun 或降级后这些目标也直连。不写无条件的 ip_is_private:它会吞掉
//     用户在私有段里写的走代理、拒绝条目(如公司内网经某个节点),扣掉之后这些段按目标分流条目处理;
//  4. network udp、port 123(NTP 对时)→ direct:经代理的 UDP 要节点支持,路由器断电久了时钟偏差大,TLS 类节点
//     又因证书校验失败而不通,对时走代理就再也校不准;排在终端策略之前,被拒绝或走代理的终端也能对时;
//  5. 启用的终端策略(按顺序):IP 段、MAC、主机名任一命中;direct → direct,exit → 出口标签,reject → 拒绝。
//     全部直连的终端进了内核就由这条直连:按 IP / 主机名识别的一律如此;按 MAC 识别的在 FakeIP 生效时也是
//     (它们拿到的是 FakeIP 地址,要进内核换回域名),FakeIP 关闭时 tproxy 让它们在入口放行(exclude_mac_address);
//  6. TProxy.BlockQUIC:protocol quic 或 udp 443 → 拒绝;
//  7. TProxy.PortFilter:上游 tun 不能按端口放行,用路由规则实现:blacklist 所列端口、whitelist 不在所列端口里的
//     连接直连出去;这类连接仍经过内核,只是不走代理;
//  8. 直连名单 local-direct-domain、local-direct-ip → direct(「订阅和节点站点直连」开启时,名单为空也写);
//  9. 启用的目标分流条目(按顺序);
//  10. final = 兜底出口标签。
//
// 匹配语义与取舍:
//
//   - 条目内任一条件命中即命中:域名类与 IP 段合成一条子规则(内核里同组取或),规则集、端口各成一条子规则,
//     多于一条时用 logical or。只填端口的条目对任何目标的这些端口都生效。
//   - 出口引用的对象已删除时,该条目(或兜底)按拒绝处理并记警告:宁可断开,也不让流量错走。
//   - 内核的 source_hostname 只做精确比较,主机名只能从本机 DHCP 租约得到。带 * 的主机名在生成配置时按租约里的
//     主机名展开(不区分大小写),展开为空时这部分条件不生成;租约变化要等下一次生成配置才生效。旁路由上没有租约,
//     请按 IP 或 MAC 写终端策略。有 MAC 或主机名条件时写上 find_neighbor 与租约文件。
//   - 直连名单:「订阅和节点站点直连」开启时为订阅地址的主机与节点服务器,域名(精确)与 IP 各写一份本地规则集文件
//     (见下文「随节点变化的名单」),dns 包只引用域名那份。
//   - 透明代理入口的地址集合(EntrySets):local-bypass 为私有与保留地址段,加上(「直连不进内核」开启时)直连条目的
//     自定义 IP 段,并扣掉必须进内核的段;「直连不进内核」开启时 exclude 另有直连条目引用的 geoip 规则集,
//     「订阅和节点站点直连」也开着时还有 local-node-bypass(节点服务器 IP 扣掉必须进内核的段,文件);local-kernel
//     为 FakeIP 地址池与走代理 / 拒绝条目的自定义 IP 段。返回的标签都保证在 route.rule_set 里有定义。
//   - 入口白名单要靠 FakeIP:按域名走代理的网站只有拿到 FakeIP 地址才会落进 local-kernel。所以透明代理开着时,
//     FakeIP 关闭就不能保存入口白名单(entryMode 回 bad_request);dns 包在入口白名单下同样拒绝关闭 FakeIP。
//     终端的查询还要经 DNS 劫持才进内核、拿到 FakeIP(劫持关闭时由 dnsmasq 照常回答,见 dns 的 doc.go),
//     所以 DNS 劫持关闭也不能保存入口白名单;dns 包在入口白名单下同样拒绝关闭劫持。
//     设置绕过这两处校验进来(恢复备份、迁移)而 include 为空时,tproxy 不写 route_address_set,即全部进内核:
//     由内核的路由规则分流,不会把该走代理的流量在入口放行。
//
// # 随节点变化的名单
//
// 直连名单(local-direct-domain、local-direct-ip)、节点专用 DNS 的名单(local-node-dns,dns 包引用)与入口旁路的节点 IP
// (local-node-bypass)随节点变化,由文件产出方「routing.local-files」(kconfig.FileProducer,与 routing.route 用同一份
// 输入)写成内核工作目录(ports.Paths.KernelDir)里的「<标签>.json」(上游 source 格式、当前版本),route.rule_set 里
// 只有 type local、format source 与这个路径。写不写进配置只看设置(LocalSets.Direct / NodeDNS / NodeBypass),名单为空
// 也写(没有规则的规则集,什么都不命中):节点增删、换服务器时配置除出站外逐字节不变,内核管理只热替换出站、不重启内核
// (需求 2.6)。内核管理在 check、启动与热替换之前写出这些文件(内容没变的不写,先写同目录临时文件再改名)。上游 v1.14.1
// 的本地规则集监视文件所在目录,文件被写入或改名替换后约 100 毫秒重新加载;加载失败记「reload rule-set <标签>」并保留
// 旧规则;启动时文件缺失则整份配置加载失败。DNS 规则引用的两份(local-direct-domain、local-node-dns)只放域名:DNS 规则
// 引用的规则集一旦有 IP 段,内核就改按应答地址匹配的旧做法,运行中改出这样的内容会被拒绝。只看设置的 local-bypass、
// local-kernel 照旧写成 inline 规则集。
//
// auto_redirect 的 nft 集合随规则集重新加载更新。纯 tun(含降级到纯 tun)时 tun 入站只在启动时读 route_exclude_address_set:
// 节点 IP 变了要到下一次重新部署才在入口放行,这之间去往新节点 IP 的连接进内核后由 local-direct-ip 直连,去向相同,
// 只是多经一次内核。
//
// # 规则集
//
// 公共规则集为上游发布的二进制规则集。主来源是 SagerNet/sing-geosite 与 SagerNet/sing-geoip 两个仓库的 rule-set 分支
// (文件名即规则集名);主来源里没有、第二来源 MetaCubeX/meta-rules-dat 的 sing 分支里有的(second_source.txt,
// 如 geoip-telegram、geosite-gfw)从第二来源取,geosite-<x> 对应 geo/geosite/<x>.srs、geoip-<x> 对应 geo/geoip/<x>.srs。
// 两个来源都是官方地址失败时依次换 jsDelivr 的 testingcf 与 fastly 节点;Routing.RuleSetSource 非空时全部规则集只用
// 这个地址模板。名单由 packaging/migrate/gen_rulesets.py 按两个来源的文件列表生成、随版本发布,上游之后新增的名字
// 要等名单更新;规则集列表的「来源」写出每个规则集实际的出处。
// 文件存为 ports.Paths.RuleSetDir/<名>.srs:先写临时文件,读一遍确认是有效规则集再改名替换,坏内容不替换旧文件;
// 直连下载都失败、内核在跑且回环混合入站可用时,经内核再试一次官方地址;来源的每个下载地址都回 404 时记为
// 「来源里没有这个规则集」(原因里列出各地址),404 是服务器的明确答复,不再经内核重试。被引用但还没下载的规则集
// 不写进配置(内核找不到文件会整体起不来),条目的其余条件照常生成,列表里显示为未下载。模块启动后与分流设置变化后
// 在后台下载缺的规则集,失败按 1 分钟起翻倍、最长 1 小时重试;来源里没有的不在这里重试(定时更新、立即更新与设置
// 变化后照常再试),日志里另记一条只有名字的警告。有新文件时 ApplyFull,已在配置里的文件被替换后内核自己重读。
// 每个规则集最近一次下载失败的原因、时间与是否来源里没有记在 runtimeState.failures(下载成功即去掉),规则集列表
// 据此标出失败,不必等手动更新。
// 定时更新按面板时区(Panel.TimeZone,本机没有该时区数据时用系统时区);interval 方式不少于 60 分钟。
// 数据来源与许可登记在 provenance/lanes/r.json;数据在运行时下载,不随仓库与发布包分发。
//
// # 默认值
//
// SectionTerminals、SectionChains 为空列表。SectionRouting 的内置条目(defaults.go,规则集名都在上游 rule-set 分支里
// 核对过):私有网络直连、广告拦截(默认关闭)、AI 服务、谷歌、Telegram、社交媒体、国外媒体、开发者站点走代理,
// 国内网站直连,测速站点走代理,国外网站走代理,国内 IP 直连。代理类条目与兜底出口用首个 urltest 组(internal/outbound
// 登记的出厂默认组里是 all-auto「自动选择」),没有就用首个组;一个组都没有时代理类条目先关闭、出口暂填直连,兜底为直连。
// 入口黑名单(旁路由上最可预期:除私有与保留地址外都进内核,由规则判定);「订阅和节点站点直连」开启(代理断了也能
// 更新订阅、连上节点);「直连不进内核」关闭(每条连接都经内核,终端策略与连接列表完整,需要省 CPU 时再开);
// 规则集用默认来源,每天 04:30 更新(上游每天发布一次,凌晨用网最少)。
//
// # 共享约定与测试
//
// shared.go 是本包与 dns / tproxy / diagnose 之间的共享约定。测试资源:端口 testenv.Port(t, 0..1),
// 网络命名空间后缀 kernrt(不以 l、r 开头:端口段 i 的前缀是 wf-it-,wf-it-l-*、wf-it-r-* 留给 packaging/test 功能测试
// 另开的长时间运行实例);kernel_test.go 经 test/wsl/run.sh 用上游内核 check 并真正启动一份完整样例配置。
package routing
