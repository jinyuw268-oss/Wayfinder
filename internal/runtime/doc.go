// Package runtime 实时态:概览、连接、日志、内存(RSS 优先)与流量,经内核管理接口(ports.Clash)实时获取,
// 以 REST 与 WebSocket 实时流提供给前端。包名与标准库 runtime 同名,本包内用到标准库时起别名 goruntime "runtime"。
//
// 模块 "runtime"(ports.OrderRuntime)启动时在 Hub 里登记本包的实例(按未导出的接口类型登记,只有本包取得到),
// 接口实现经请求 context 里的 Hub 取实例,取不到时回 unavailable「实时态模块未就绪」。
//
// 接口:EpOverview、EpConnectionsList / EpConnectionsClose / EpConnectionsCloseAll、EpLogsRecent、EpMemoryGet;
// 实时流 EpTrafficStream、EpMemoryStream、EpConnectionsStream、EpLogsStream。
//
// 上游订阅中枢:traffic、memory、logs 各开一条 Clash.Stream,connections 按快照间隔各开一条,扇出给全部订阅者。
// logs 在模块运行期间常开(写最近日志);traffic 与 memory 也常开,概览与内存接口直接取最新样本;
// connections 只在有订阅者时连接,最后一个订阅者离开即断开。连接前内核管理接口客户端未接线时记下该错误,
// 内核进程管理可用而内核不在运行时记为「内核未运行」;失败后按 1 s 起翻倍、封顶 15 s 的间隔重连,
// 收到消息后复位,内核转为运行时(事件总线上的 kernel.state)立即重连。
// 失败期间实时流发 error 消息说明原因(刚订阅、失败开始与原因变化时发,持续失败每 30 s 重发),恢复后继续发 data;
// 没有数据就不发 data,绝不以替代数据顶替。每个订阅者的缓冲有界:流量、内存、连接表只留最新一条;
// 日志留 256 条,溢出丢最旧的,追上后补发一条面板来源、warning 级别的日志说明丢了多少条。
//
// 换算:流量总量为内核本次运行的累计值,(重)连时以连接表的累计值为基数,累加每秒增量,每 30 s 用连接表校准;
// 内存优先用内核消息里的 rss,没有时在 Linux 上读 /proc/<内核进程号>/status 的 VmRSS,都没有时只给 inuse;
// 上游每条内存连接的第一条消息 inuse 为 0(图表起点),不当作读数发出。
// 日志级别 warn → warning、trace → debug、fatal / panic → error,未知按 info;正文去掉终端控制序列与首尾空白,超长截断。
// 连接表按开始时间从新到旧、再按 id 排序,入站取内核「类型/标签」里的标签,出口为出站链的第一个。
//
// 最近日志:环形缓冲 2000 条,内核日志来自 logs 中枢,面板日志来自 NewLogTee 的包装(info 及以上以面板来源写入
// 并推给日志实时流)。main 在 serve 时用 NewLogTee 包住 env.Logger 并设为 slog 默认 logger,所以直接持有
// env.Logger 的模块日志、默认 logger 的日志与标准库 log 包的输出(slog.SetDefault 把它转给默认 logger)都进缓冲;
// 默认 logger 不是包出来的(如单测)时,模块启动时自己包一层、停止时恢复。
// 模块启动时把实例以 ports.LogHistory 登记,诊断导出经它取最近日志。
//
// 面板日志的输出流:NewLogTee 包出来的 handler(只用于 serve)把 debug 与 info 以文本格式写到标准输出,warn 与 error
// 交给 main 给的 handler(文本格式,写标准错误),级别门槛按后者;OpenWrt 的 procd 把标准输出记为 daemon.info、
// 标准错误记为 daemon.err,系统日志(logread)里的级别因此与面板日志的级别对得上。模块启动时自己包的那一层只转发,不分流。
//
// 测试资源:端口 2240–2249 里测试端口段的 0–2 号(3、4 号归 internal/probe),网络命名空间前缀 wf-p-。
package runtime
