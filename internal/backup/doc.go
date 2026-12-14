// Package backup 面板设置、备份导出与恢复、诊断导出。
//
// 接口:EpPanelSettingsGet / Put、EpBackupExport / Import、EpDiagnosticsExport。设置一律经 settings.Store 读写,
// 其他模块的能力(Applier、KernelController、ConfigGenerator、LogHistory、NodeSource)在用到时经 ports 查找。
// 模块 "backup"(Order 为 ports.OrderShare)在 Start 里只记下运行目录,供诊断导出读数据目录所在文件系统的用量。
//
// 面板设置:font ∈ {system, serif, mono},theme ∈ {system, light, dark},timeZone 为空(系统时区)或 IANA 时区名;
// PUT 整体替换。出厂默认值经 settings.RegisterDefaults(settings.SectionPanel) 登记:系统字体、随系统配色、系统时区。
// 面板设置只影响界面,变化后不下发内核。
//
// 备份文件(model.BackupFile):format 固定 "wayfinder-backup",version 1。settings 是一个 JSON 对象,
// 键为 settings.Document 的字段名,外加 "schemaVersion":
//   - 总是包含:groups、routing、dns、tproxy、probe、kernel(clashApiSecret 置空)、panel;
//   - 按勾选包含:subscriptions(连同 shareLinks,订阅分享依附于订阅)、chains、terminals、sharedServers;
//   - 永不包含:auth、revision。
//
// 备份里的订阅地址、节点内容、共享网络的用户名与密码、终端的 MAC 与主机名等原样保留,否则恢复后不能用;
// 备份是用户自己保存的文件,只经需要登录的接口导出。
//
// 恢复(model.BackupImportRequest):先校验 format、version 与 schemaVersion,高于本机支持的版本一律拒绝;
// 旧版本经 formatUpgrades / schemaUpgrades 逐版升级(备份格式仍是第 1 版;设置结构从第 1 版升到当前版)。settings 里出现未知的键、
// 未勾选的可选部分或 auth 时回 400;各部分按 settings.Document 对应字段的类型严格解码,未知字段一律拒绝。
//   - replace:备份里有的部分整体覆盖现有部分,备份里没有的部分不动;
//   - append:以 id 为键的列表(subscriptions、groups、terminals、chains、sharedServers、shareLinks、routing.entries)
//     逐个追加。与现有对象 id 相同、或名称相同(去首尾空白、大小写不敏感)的跳过并计入 skipped;因同名跳过的
//     节点组 / 链式代理 / 订阅,备份里引用它旧 id 的地方改指现有同名对象;要追加的对象若 id 已被文档里任何对象
//     占用,换一个 16 位十六进制的随机 id 并同步改写备份内对它的引用。引用节点的地方不改写(节点 id 由订阅与
//     节点原始名决定)。非列表的部分(dns、tproxy、probe、kernel、panel,以及 routing 的标量项)保持现状。
//
// 两种方式写入前都先检查备份里的订阅 id:为空、写法不安全(须匹配 ^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$,与迁移相同;
// 订阅模块拿 id 作缓存目录名)或与备份里前面的订阅重复时,换一个 16 位十六进制的随机 id,并改写备份内按订阅 id
// 引用它的地方(节点组与故障转移页签的来源订阅、订阅分享的订阅选择);重复的 id 第一个保留,引用仍指向它。
// 节点 id 由订阅 id 与节点原始名算出,原始名只在订阅内容里(远程订阅恢复时还没拉取),所以备份里指向这些订阅
// 节点的引用不改写,恢复后失效。
//
// 备份里的节点组按节点组接口(internal/outbound)保存时的同一套规则校验(groups.go):名称去首尾空白后不能为空、至多 64 个字符、
// 不含控制字符、不是内核保留名,备份里的组之间不重名(大小写不敏感);类型、成员取法与成员写法、包含 / 排除规则、
// 故障转移页签(至少两个,页签名与挑选方式),以及测速参数(超时 500–30000 毫秒、检查间隔 10–86400 秒、
// 切换容差 0–10000 毫秒、测速地址与可接受状态码的写法)。组参数没有安全的替换值,有一个组不合法就整个恢复回 400,
// 写明是第几个组、哪一项;名称、页签名与测速地址去首尾空白,可接受状态码写成规范形式。引用的对象是否存在、
// 组名是否与链式代理或节点相同、组与链是否成环不在这里查(节点要等订阅拉取后才有),由下发时的配置生成器把关。
//
// 备份里的测速设置(probe)按测速设置接口保存时的规则校验(probe.CheckSettings,取值范围见 internal/probe 的
// 包文档):同样不夹值、不换默认值,不合法就整个恢复回 400 并写明是哪一项;地址去首尾空白,可接受状态码写成规范形式。
// append 不改本机的测速设置,但备份里的测速设置不合法时同样拒绝:那是备份文件本身有问题。
//
// 两种方式都保留本机的鉴权数据与 kernel.clashApiSecret,全部写入在一次 Store.Update 里完成。
// imported / skipped 按部分计数(键为 settings.Section 的取值):列表为对象数,分流为条目数,
// replace 下其余部分记 1。写入成功后经 ports.Applier.Apply(ApplyFull) 下发,使用不随请求取消的 context
// (2 分钟时限)。Applier 未接线时结果里不带 apply 并记 warn 日志。下发报错时恢复仍算成功:apply 沿用 Applier
// 返回的结果,mode 为空时填 none,ok 为 false,error 为 apiregistry.AsError 规整后的错误。
//
// 诊断导出(model.DiagnosticsBundle):
//   - kernel 经 KernelController.Status 取,取不到时留零值并在 system 里记 "kernel.error"。错误(error、
//     lastOperation.error)的 message 与 detail 里的字符串、透明代理的降级原因(transparentProxy.degradedReason)
//     带内核原文(内核检查的输出、内核退出前的最后几行日志、规则提交失败的原文),与 logs 段的正文同样去敏(见下);
//     detail 换成按 JSON 解出的通用值(内容不变,对象的键按字典序)。其余字段原样;
//   - settings 为 settings.Redact 后的完整文档,auth 整段置零,revision 保留;另外逐项抹去终端策略的 MAC 与主机名
//     (match.macs、match.names,条数不变)、订阅的停用节点列表(subscriptions[].disabledNodes,条数不变:停用的节点
//     不在下面的地址表里,默认节点名「trojan 203.0.113.1:443」嵌着服务器地址)和共享网络用户的用户名(users[].name,
//     非空的换成 settings.Redacted)。
//     最后每个字符串都过 kernelConfig 段的地址表(见下):整个等于其中任一地址的(任何写法)换成 settings.Redacted,
//     其余字符串里嵌着的地址逐段换掉(规则同 logs 段的地址表一步),用户写进分流条目、DNS、共享网络、订阅名等处的
//     节点与订阅地址因此都换掉。DNS 改写的域名与地址和分流条目里用户写的域名、IP 同样处理:局域网主机名与地址、
//     用户指定的公网地址保留(排查改写要看,它们本来就是用户自己写的分流依据,不是节点或订阅凭据),等于节点或订阅
//     地址的照样换掉;logs 段里出现的公网地址照常打码(见下)。
//     终端的 IP / CIDR 与共享网络的监听地址保留(局域网地址,诊断终端分流要用),除非它就是某个节点的地址。
//     读不到时记 "settings.error";
//   - kernelConfig 经 ConfigGenerator.Generate(Redact: true) 取,再兜底清洗,防生成器漏抹(字段名以上游 sing-box
//     v1.14.1 为准):任意一层的密码、密钥、令牌类键(含证书自动签发、DNS 服务商与 openvpn / openconnect / snell /
//     tailscale 的凭据)、username、规则里的 auth_user,以及按终端 MAC / 主机名匹配的字段(规则的 source_mac_address、
//     source_hostname,tun 入站的 include_mac_address、exclude_mac_address 与强制进内核的 force_mac_address),
//     字符串值换成 settings.Redacted,字符串数组逐项替换;inbounds 条目 users 列表里的用户名(name);
//     outbounds / endpoints 条目里的服务器地址、TLS 名、主机头与 SSH 用户名(user);WireGuard 条目的对端公钥
//     (peers[].public_key、旧式的 peer_public_key)与任意一层 reality 对象(tls 里的)的服务器公钥 public_key 和
//     short_id:它们认得出用户的服务器,配置预览同样抹去。键名都不分大小写。DNS 服务器地址、按 IP 匹配的字段
//     (如 source_ip_cidr、tun 入站的 force_source_address)、规则里的本机进程用户(user)与别处的 name(标签、
//     网卡名)保留。最后按地址表(kconfig.NewAddressTable:设置里订阅地址的
//     主机名与节点来源的节点服务器地址,来源与比较方式都与生成器的去敏相同)把整份配置里等于其中任一地址的字符串
//     换成 settings.Redacted(字符串数组逐项),分流与 DNS 分段写进内联规则集与 DNS 规则的地址也在其中;其余字符串里嵌着的
//     地址逐段换掉(规则同 logs 段的地址表一步):节点的出站标签就是节点名,默认节点名(如「trojan [2001:db8::7]:443」)
//     嵌着服务器地址,标签与引用它的地方换法相同,引用仍对得上。设置或节点列表取不到时只用取得到的那样(那时生成器
//     也取不到,生成不出配置)。取不到时省略并记 "kernelConfig.error";
//   - logs 经 ports.LogHistory(实时态模块提供)取最近日志:info 及以上、最后 500 条,与「最近日志」接口
//     EpLogsRecent 的缺省值一致。先把内核按邻居表识别终端时记的「found neighbor: <MAC>, hostname: <主机名>」与
//     「found neighbor hostname: <主机名>」里的主机名换成 settings.Redacted,不论是否配了终端策略(主机名和 MAC
//     一样认得出设备):主机名从「hostname: 」之后到第一个空白字符为止(内核把它写在行末,它又是租约文件里按空白
//     分开的一列,见 maskNeighborHostnames),字样区分大小写,别处的 hostname 字样不动。
//     再把正文里出现的敏感原文换成 settings.Redacted,范围与上面两段一致:设置里带
//     wf:"secret" 的值(订阅地址与内联内容、订阅分享令牌、共享网络用户的密码、内核管理接口密钥、鉴权数据)、
//     订阅地址里的主机名(经内核代理拉取订阅时内核日志里只有它)、终端的 MAC 与主机名、共享网络用户的用户名,
//     以及当前节点的服务器地址、分享链接与出站定义里按 kernelConfig 的规则会抹去的值。按原文逐字比对(多行的值
//     另按 8 字节以上的行;也比对 strconv.Quote 转义后的写法),长的先抹;再用 kernelConfig 段的地址表把正文里的
//     地址换掉,不分 ASCII 大小写,按 IP 的规范写法与域名的 Punycode 写法找,前后紧挨着字母、数字、- 或 _ 的不算
//     (见 kconfig.AddressTable.MaskText)。再把剩下的公网 IP 地址(IPv4 与 IPv6,带方括号、带端口的写法都算)
//     换成 settings.Redacted:节点域名经 DNS 查询得到的地址不在地址表里,内核日志的应答与拨号记录里却有。私有网段、
//     回环、链路本地、组播、未指定与广播地址、CGNAT(100.64.0.0/10)与生效中的 FakeIP 地址段保留,排查要用
//     (见 publicIPMasker);地址表里的地址属于这些网段也照样换,地址表一步按规范写法找不到的写法(没压缩的 IPv6、
//     IPv4 映射)在这里补上。settings 段原样给出的 DNS 服务器 IP(代理、直连与节点专用 DNS 里用 IP 写的地址,带端口、
//     带前缀等写法都算,见 dnsServerIPs)也保留:那一段本来就给出它们,留着才看得出是哪个上游超时;settings 段里已换成
//     占位值的(如与节点地址相同的)不算,照样打码。用域名写的 DNS 服务器经 DNS 查询得到的地址照样打码。
//     反查名按换算出的地址判断,规则同上(保留的地址留着,公网地址与地址表里的地址换掉):IPv4 反查名
//     (「d.c.b.a.in-addr.arpa」)按四段倒过来的地址 a.b.c.d 判断,要打码时换掉写出来的四段(「******.in-addr.arpa」);
//     IPv6 反查名(32 段半字节从最低位起倒着写,接「.ip6.arpa」)换算成地址判断,要打码时换掉写出来的 32 段
//     (「******.ip6.arpa」)。两种都不分大小写,末尾可带点。不足四段 / 32 段的网段反查(如 168.192.in-addr.arpa、
//     8.b.d.0.1.0.0.2.ip6.arpa)原样。
//     最后把所有 MAC 地址字面量换成 settings.Redacted,不论是否配了终端策略(内核按 MAC 识别终端时每条连接都记
//     「router: found neighbor: <MAC>」,没配策略的终端也记;排查用不到 MAC,终端策略的结构在 settings 段):6 组、
//     每组 2 位十六进制,组间用同一个冒号或连字符,不分大小写,只换地址本身。前后紧挨着十六进制位、前后再接一组
//     (7 组及以上的序列、EUI-64 写法、IPv6 地址)或紧挨着 :: 的不算;时刻(12:34:56)与 5 组的序列不是这种写法
//     (见 maskMACs)。
//     设置、节点列表(ports.NodeSource)或最近日志取不到时整段省略并记 "logs.error",不导出没去敏的日志。
//     测速结论(NodeProbe.Reason 带内核原始报错,可能有节点地址)不进诊断包;
//   - system:Linux 上读 /etc/openwrt_release、/proc/sys/kernel/osrelease、/proc/meminfo、/proc/uptime、
//     /proc/self/status 与数据目录所在文件系统的用量;各平台都有 Go 运行时信息。读不到的项跳过;
//     不收集主机名、MAC、IP。各段取不到的原因(*.error,可能带节点名或内核原文)与 logs 段的正文同样去敏,
//     再截到 200 字。
//
// kernel 段与各 *.error 在设置或节点列表取不到时照样导出,只按取得到的那样去敏;logs 段这时整段省略(见上)。
//
// 已知限制:
//   - 恢复只校验结构、面板设置、节点组与测速设置(见上)。其他部分(枚举取值、引用的对象是否存在等)不在这里校验,
//     由下发时的配置生成器把关:不合法时 apply.ok 为 false,原因随 apply.error 带回前端;
//   - append 不改写对节点的引用(见上);
//   - 日志去敏只认当前设置与节点列表里的原文:已删掉或换掉的旧值(旧订阅地址、换过的令牌),以及改写后才出现的
//     形态(去掉密码的链接、节点域名经 DNS 查询得到的非公网地址、终端主机名通配写法匹配到的实际名字,found
//     neighbor 那两种写法里的除外)抹不到;反过来,很短的值(如两个字符的用户名)会把日志里相同的片段一并抹去。
//     kernel 段与各 *.error 同此;
//   - 公网地址只按 IP 字面量与反查名找:带前导零的写法、嵌在名字里的(前后紧挨着字母或下划线,如 go1.2.3.4、1.2.3.4ms)
//     不算;反过来,四段数字的版本号也会被当成地址换掉。DNS 服务器以外用户自己写的公网地址(如测速地址、分流条目里的
//     IP)在自由文本里同样换掉,要看它们查 settings 与 kernelConfig 段(这两段不做这一步);
//   - 反查名只认写全了地址的:不足四段 / 32 段的网段反查原样,哪怕网段里有节点地址。后面还接着名字的(如
//     <32 段>.ip6.arpa.example.com)不算反查名:IPv4 的按写出来的四段当地址字面量判断,IPv6 的半字节不换算、不打码;
//   - MAC 只认冒号与连字符的 6 组写法:点分写法(0277.0000.0051)与不带分隔符的 12 位十六进制不认(内核用
//     net.HardwareAddr 写出 MAC,是小写冒号写法)。7 组及以上的序列(如 DHCP 的客户端标识 01:02:77:…)与 IPv6 地址里
//     按 EUI-64 由 MAC 算出的接口标识(如 fe80::77:ff:fe00:51)嵌着 MAC,不换;反过来,别的 6 组 2 位十六进制序列
//     (如写成 26-11-06-09-30-00 的日期时间)也会被换掉。settings 与 kernelConfig 段不做这一步(终端策略与内核规则里的
//     MAC 按结构抹去,见上);
//   - 终端主机名只在内核 found neighbor 的那两种写法里认,到第一个空白为止:上游从别的租约格式(ISC dhcpd、Kea、
//     macOS bootpd)读到的名字可能带空格,只换得掉第一个空格之前的部分(面板生成的配置只给 /tmp/dhcp.leases,
//     不读它们);内核输出被截短时(启动失败的原因只留最后 300 字),截在这两种写法字样中间的那一行认不出;
//   - settings 段只按地址表找地址:正则里转义过的地址(如包含规则 203\.0\.113\.1)和嵌在文本里、写法与规范写法
//     不同的地址(没压缩的 IPv6、原样的 Unicode 域名)抹不到;
//   - 地址表里的节点只有节点来源给出的在用节点:停用或被包含 / 排除规则筛掉的节点的服务器地址不在其中。settings 段
//     的停用列表因此整列换掉(见上);这类节点不写进内核配置,面板日志里若带着它们的地址,logs 段抹不到。
//
// 测试资源:端口 2256–2257(单测用 httptest,不占固定端口),网络命名空间前缀 wf-a-(本包不用)。
package backup
