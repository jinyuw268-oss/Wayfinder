// Package outbound 节点与节点组:urltest / selector / 故障转移组的配置与校验、代理页的运行时视图与手动选择,
// 以及节点与组在内核配置里的那一段。
//
// 与其他模块只经 internal/ports 与 settings.Store 交互;节点来自 ports.NodeSource。
//
// # 接口
//
//   - EpNodesList:全部有效节点(按订阅顺序与节点顺序),测速状态取 ports.Prober.Latest(显示名);
//     NodeSource 未接线回 unavailable,Prober 未接线时状态一律 untested。
//   - EpGroupsList / Create / Update / Delete / Reorder:节点组配置(settings.SectionGroups)。
//     id 由后端生成(新增时忽略请求里的 id,修改以路径 id 为准)。保存前校验:名称(去空白后非空、
//     不超过 64 个字符、不含控制字符、不是 kconfig 保留名)、类型、成员取法与引用(组、链式代理按设置,
//     节点按 NodeSource;直连 / 拒绝不带 id;修改时原本就有的引用即使对象暂时不在也保留)、来源订阅、
//     组之间的引用环(含故障转移页签与经链式代理的跳点)、Include / Exclude(RE2)与测速参数。
//     与其他组、节点显示名或链式代理名相同(去首尾空白、大小写不敏感,与 routing 保存链式代理时的比法相同)回 409;
//     删除仍被引用的组回 409,message 列出引用方;排序的 ids 须恰好是现有全部组 id 的一个排列,否则 400。
//     新增 / 修改 / 删除后在后台调 ports.Applier.Apply(ApplyOutbounds)(排序不下发);
//     Applier 未接线或下发失败只记日志,不影响接口结果。
//   - EpProxiesGet:代理页。组按配置顺序(Hidden 不出现),成员按最终顺序;Now / Selected 取
//     ports.Clash.Proxies,读取失败(未接线、内核未运行、不可达、拒绝、超时)时 KernelRunning 为 false、
//     KernelError 为读取失败的原因、Now 为空,其余照常返回;
//     Alive 为状态 ok / slow 的成员数;成员 Type 为节点协议、组类型、chain、direct 或 reject;
//     Probe 为合并全局 settings.Probe 后的生效参数:URL / AcceptStatus / TimeoutMs 未设置时取全局值;
//     urltest 与故障转移组的检查间隔未设置时取全局后台测速间隔(限在 10–86400 秒;全局为 0 时取上游默认
//     180 秒),切换容差未设置时取上游默认 50 毫秒;selector 组不带这两项。
//     故障转移组的 Members 为各页签成员依页签顺序合并去重。Nodes 为全部节点。
//   - EpProxiesSelect:selector 组直接 Clash.Select(组名, 成员名);故障转移组在包含该成员的手动页签外壳里选,
//     优先当前生效页签;urltest 组与只在自动页签里的成员回 409;成员不在组里回 400;
//     内核错误原样上抛(kernel_unreachable 等)。返回该组的 GroupView。
//
// # 默认组
//
// settings.SectionGroups 的出厂默认值:DefaultAutoGroupID("all-auto",「自动选择」,urltest)与
// DefaultManualGroupID("all-manual",「手动选择」,selector),均为动态成员、来源为全部订阅。
// routing 与 dns 的出厂默认出口取首个 urltest 组,出厂设置里就是 all-auto。
//
// # 配置分段
//
// ContributorName("outbound.nodes-groups",kconfig.StageOutbounds)依次写出:
//
//   - 节点:每个 ports.NodeDefinition.Outbound 用 format.Context 读回 option.Outbound
//     (Endpoint 为 true 时读成 option.Endpoint,如 WireGuard),标签为节点显示名;读不回的节点跳过并记日志。
//   - 节点专用 DNS:订阅开了 NodeDNS 且 settings.DNS.NodeServers 非空时,该订阅节点的拨号选项写
//     domain_resolver = kconfig.TagDNSNode(dns 包在 NodeServers 非空时写出该 DNS 服务器);
//     NodeDefinition.Outbound 本身不带它,分享出去的内容保持可移植。
//   - 组:按依赖排序,被引用的组(含经链式代理间接引用的)在前,其余按配置顺序;故障转移组的页签外壳
//     紧挨在该组之前。urltest 组写 urltest 出站,url / interval / tolerance 取生效测速参数
//     (interval 超过 30 分钟时同时写 idle_timeout,满足上游 interval ≤ idle_timeout 的要求);
//     selector 组写 selector 出站;故障转移组见下一节。
//   - 可接受状态码:只在 Input.Has(model.CapExpectedStatus) 时经 kconfig.Extension 给 urltest 出站
//     (含自动页签外壳)写 expected_status,值为规整后的写法(如 "200-299/302");没有该能力时上游 urltest
//     把任何应答都算通。http:// 测速地址原样写进 urltest:上游 urltest 出站按该地址直接发 HEAD 请求;
//     model.CapHTTPProbe 只影响内核管理接口的测速(上游会把 http:// 换成默认地址),由测速调度方处理。
//   - 成员 = Refs(按序)+ 动态模式筛出的节点(按订阅与节点顺序;SubscriptionIDs 为空表示全部订阅,
//     Include / Exclude 按显示名),按标签去重。链式代理不论启用与否都按链名引用:routing 给每条链写出
//     同名出站,停用或跳点失效的链是 block 出站;引用的节点、组或链已不存在时换成 kconfig.TagReject。
//     两种情况经该成员的流量都被断开,与 routing 的分流出口、share 的共享网络出口一致,不会改走直连;
//     代理页照样列出这些成员(已不存在的显示为 reject)。一个成员都没有(没有成员引用,动态模式也没筛出
//     节点,如全新安装还没有订阅)时写 kconfig.TagDirect 一个成员:网络照常可用,配置也能加载
//     (代理页该组 Total 为 0,Now 照内核所报为 direct)。
//   - 只追加,不改前面阶段写出的内容;同样的输入得到逐字节相同的输出。出站标签与 direct / reject、
//     前面阶段已写出的标签或本段内其他标签重复,组之间成环,存量正则不合法时返回 bad_request。
//
// # 故障转移组
//
// 内核里是标签为组名的 selector,其 outbounds 依页签顺序各是一个页签外壳:auto 页签为 urltest,
// manual 页签为 selector,即 selector 的第 i 个成员对应 Group.Lanes[i]。外壳标签为
// "<组名> · 页签<i+1>"(如「故障转移 · 页签1」,中间是 U+00B7);与已有标签(节点、组、链式代理、
// direct / reject、先分配的外壳)相同时依次加后缀 " 2"、" 3"……。调度方(internal/probe)按下标切换页签时,
// 以内核 /proxies 里该组 All 的第 i 项为准,经 ports.Clash.Select(组名, All[i]) 切换。
// 代理页的 ActiveLane 是该 selector 当前成员在 All 里的下标(内核没报该组、或当前成员不在 All 里时不带),
// Now 是生效页签外壳当前选中的成员。
//
// selector 组、手动页签外壳与故障转移组的当前选择由内核缓存文件保存与恢复(缓存文件由 kconfig 的
// kernel.experimental 打开)。
//
// 测试资源:测试端口段(本包默认 2220–2229,网络命名空间前缀 wf-n-),需要固定端口时只用 testenv.Port 的 0–1 号。
package outbound
