// Package ports 定义模块之间的服务接口与接线机制:
//
//   - 服务接口:KernelController / Applier / ConfigGenerator / Clash(internal/kernel 实现)、
//     NodeSource(internal/subscription)、Prober 与 ConnectivityChecker(internal/probe)、
//     LogHistory(internal/runtime)、settings.Store(internal/settings),以及本包自带的事件总线 Bus;
//   - Hub:按接口类型登记与查找实现(Provide / Lookup);
//   - Module:后台模块的启动 / 停止登记(RegisterModule),main 按 Order 依次启动;
//   - Command:命令行子命令登记(RegisterCommand),如重置密码、导入旧数据。
//
// 用法:功能包在自己文件的 init() 里 RegisterModule;模块 Start 时用 Provide 登记自己实现的接口;
// 需要别的模块的能力时在用到的那一刻 Lookup(不要在 Start 里缓存查找失败的结果)。
// 一个功能包对另一个功能包的依赖只能经这里的接口,不得 import 对方的包。
//
// 契约文件:改动需同步 contracts.lock。
package ports
