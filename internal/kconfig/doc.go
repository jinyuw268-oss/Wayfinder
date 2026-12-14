// Package kconfig 定义内核配置(config.json)的结构形态与分段生成机制。
//
//   - Config:用上游内核的 option 类型(github.com/sagernet/sing-box/option)表达配置,编译期即校验字段;
//     上游类型里没有的内核扩展字段经 Extend 登记,Marshal 时按标签合并,并要求对应的内核能力;
//   - Contributor:各功能包负责配置的一段,在自己包的 init() 里 Register,生成器(generate.go)按 Stage 顺序调用;
//   - 标签约定(tags.go):出站、DNS、入站的保留标签与按 id 求标签的 TagOf。
//
// 分段归属:
//
//	StageBase(100)         kconfig         日志、直连 / 拒绝出站、内核管理接口所需的基础项
//	StageOutbounds(200)    outbound        节点、节点组(urltest / selector / 故障转移的 selector)
//	StageChains(250)       routing         链式代理
//	StageDNS(300)          dns             DNS 服务器与规则、FakeIP、节点专用 DNS
//	StageInbounds(400)     tproxy、share   透明代理入口(tun / auto_redirect)、DNS 入站、回环入站;共享网络入站
//	StageRoute(500)        routing         终端分流(在前)与目标分流规则、规则集、兜底出口
//	StageExperimental(800) kconfig         管理接口、缓存文件
//	StageFinalize(900)     kconfig         补齐默认值与整体校验
//
// 契约文件:doc.go、config.go、contributor.go、tags.go 定义各分段共用的结构与约定,改动需同步 contracts.lock;
// 生成器与本包自己负责的分段写在本目录的其他文件里(如 generate.go、stage_base.go)。
package kconfig
