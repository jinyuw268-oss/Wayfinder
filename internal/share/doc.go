// Package share 共享网络:路由器上开给其他设备连入的代理服务(model.SharedServer),
// 连入的流量按分流规则或指定的出口走。
//
// 订阅分享(给其他设备或代理软件用的订阅链接:接口 EpShareLinksList / Create / Update / Delete、
// EpShareFetch 与设置部分 settings.SectionShareLinks)在 internal/subscription/sharelink 实现。
// 本包不登记那几个接口(重复登记启动即 panic),也不读写 shareLinks。
//
// 接口(设置一律经 settings.Store 读写;请求体经 apiregistry.DecodeJSON 读取;错误为 *model.Error):
//   - EpSharedServersList:按保存顺序返回全部共享网络;
//   - EpSharedServersCreate(201):不用请求里的 id,由后端生成 16 位十六进制随机 id,校验后追加到末尾;
//   - EpSharedServersUpdate:整体替换,id 以路径为准;用户密码为 settings.Redacted 占位值时沿用同名用户原来的
//     密码,原设置里没有同名用户时回 400;不存在回 404;
//   - EpSharedServersDelete(204):不存在回 404。
//
// 响应里的用户密码一律经 settings.Redact 抹去。每次保存成功后经 ports.Applier.Apply(ApplyFull,原因
// "shared servers changed")下发,用不随请求取消的 context(2 分钟时限),下发结束才回应;内容没有变化时
// 是否需要部署由 Applier 判断。Applier 未接线时只记 warn 日志,下发报错也只记日志,两者都不影响保存结果。
//
// 校验(validate.go;不合法回 400 并指出字段,冲突回 409):
//   - name 去首尾空白后保存:非空、不超过 64 个字符、不含控制字符;在共享网络里唯一(大小写不敏感),
//     重名回 409;
//   - type 为 shadowsocks、socks、http 或 mixed;
//   - listen 为空时存为 0.0.0.0;否则须为 IP 字面量(不接受主机名),按规范写法保存
//     (IPv4 映射的 IPv6 地址存为 IPv4);
//   - port 在 1–65535 之间。本条启用时检查端口冲突(409):与其他已启用的共享网络端口相同且监听地址重叠
//     (0.0.0.0 只占全部 IPv4 地址,:: 为双栈、占全部地址,具体地址只与相同的地址重叠),或与
//     kernel.localInboundPort、kernel.dnsInboundPort、kernel.clashApiListen 的端口相同。停用的共享网络
//     不占端口,改为启用时再检查;
//   - shadowsocks:method 为上游内核 sing-box v1.14.1 的 shadowsocks 入站支持的方式之一(不含 none);恰好
//     一个用户,它的密码就是连接密码,不能为空;2022 系列的密码须为 16 字节(2022-blake3-aes-128-gcm)或
//     32 字节(另两种)随机密钥的标准 base64;
//   - socks / http / mixed:用户可以为空(不鉴权);有用户时用户名非空且互不相同,密码非空;method 须为空;
//   - exit 为空表示按分流规则走;否则 kind 为 group / chain / node / direct / reject。group 的 id 须在当前
//     设置里存在;chain 的 id 须存在且该链式代理已启用,停用的视同不存在,回 400「引用的链式代理已停用」
//     (节点组没有停用开关,Hidden 只影响代理页展示);node 的 id 经 ports.NodeSource 核对(取不到节点数据时
//     跳过这一项,不让保存失败);direct / reject 不带 id。
//
// 内核配置(inbounds.go):登记 kconfig 分段 "share.inbounds"(kconfig.StageInbounds),不需要内核扩展能力。
// 按保存顺序为每个启用的共享网络追加一个入站,标签为 kconfig.PrefixShared + name,用上游 option 类型构造;
// exit 非空时在 route.rules 末尾追加一条「入站为该标签 → kconfig.TagOf 换算出的出口」的规则(route 为空时
// 新建),本阶段早于 routing 写分流规则的 kconfig.StageRoute,所以这些规则排在分流规则之前;exit 为空时不加规则。只追加,
// 不删改别的分段写下的内容。
//   - 备份恢复不校验这一部分的语义,设置里可能有不合法或互相冲突的条目:生成时对启用的条目再做一遍字段、
//     名称与端口的校验,先保存的优先,不合格的跳过并记 warn 日志,其余照常生成;
//   - exit 引用的节点组 / 链式代理 / 节点已不存在,或引用的链式代理已停用(视同不存在,不依赖 routing 是否为
//     停用的链生成出站)时,这个入站的规则改为指向 kconfig.TagReject 并记 warn 日志,不让整份配置生成失败,
//     也不让流量落到意外的出口;
//   - exit 是节点而节点数据取不到(NodeSource 未接线或报错)时返回该错误,不自行编造。
//
// 出厂默认值:sharedServers 为空列表。本包没有后台工作,不登记模块。
//
// 已知限制:socks / http / mixed 入站的用户用上游 auth.User 编码,它没有 JSON 标签,配置里的键是首字母大写的
// Username / Password(内核照常读取);内核配置的去敏(预览、诊断导出)须按不区分大小写比较键名,否则这些
// 密码会漏出。
//
// 测试资源:端口 2258–2259(单测用 httptest,不占固定端口),网络命名空间前缀 wf-a-(本包不用)。
package share
