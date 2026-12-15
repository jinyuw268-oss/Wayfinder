package main

// 全部功能包。各包在自己文件的 init() 里登记接口实现、配置分段、模块与子命令,
// main 只遍历登记表;新增功能包时在这里加一行空导入(契约文件:改动需同步 contracts.lock)。
import (
	_ "wayfinder/internal/auth"         // 鉴权
	_ "wayfinder/internal/backup"       // 面板设置、备份恢复、诊断导出
	_ "wayfinder/internal/diagnose"     // 规则页推算与真实路由诊断
	_ "wayfinder/internal/dns"          // DNS
	_ "wayfinder/internal/kconfig"      // 内核配置的结构与生成器
	_ "wayfinder/internal/kernel"       // 内核进程、管理接口客户端与下发
	_ "wayfinder/internal/outbound"     // 节点、节点组与代理页
	_ "wayfinder/internal/probe"        // 测速、故障转移与网络检测
	_ "wayfinder/internal/routing"      // 目标分流、终端分流与链式代理
	_ "wayfinder/internal/runtime"      // 实时态
	_ "wayfinder/internal/settings"     // 设置存储
	_ "wayfinder/internal/share"        // 共享网络
	_ "wayfinder/internal/strictproxy"  // 独立严格代理设备
	_ "wayfinder/internal/subscription" // 订阅与订阅分享
	_ "wayfinder/internal/tproxy"       // 透明代理
	_ "wayfinder/packaging/migrate"     // 旧数据迁移(子命令)
)
