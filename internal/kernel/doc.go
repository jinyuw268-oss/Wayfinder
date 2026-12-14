// Package kernel 内核对接:内核管理接口(Clash API)客户端、内核进程管理、配置下发与热替换。
//
// 模块 "kernel"(ports.OrderKernel,module.go)启动时组装 kconfig.Generator、ClashClient、Manager 与 Applier,
// 登记 ports.Clash、ports.KernelController、ports.Applier、ports.ConfigGenerator;内核设置有空着的项时补齐并落盘
// (密钥为空、只有空白或是去敏占位值时换新的随机密钥,每次生成要交给内核的配置前也会检查);开机自启打开时,
// 等配置能生成(其他模块都已登记接口)再启动内核。面板退出时停内核,不改开机自启。
//
// 接口(handlers.go):EpKernelStatus / Start / Stop / Restart / Deploy / Autostart / Conflicts / SettingsGet /
// SettingsPut / Config。内核操作不随浏览器断开而中断;保存内核设置不改开机自启,影响内核配置的改动随后按 full 下发。
//
// 管理接口客户端(clash*.go):HTTP 与 WebSocket,Bearer 鉴权,每次请求取当前进程启动时所用的地址与密钥。
// 连不上报 kernel_unreachable,非 2xx 报 kernel_rejected(带状态码与抹去密钥的原文摘要),超时报 timeout;
// 不静默失败,也不给替代数据。
//
// 内核扩展能力(由本仓库构建的内核提供;上游内核一项都没有,面板照常工作并降级):
//  1. GET /wayfinder/capabilities 回 2xx 且为 JSON 字符串数组(如 ["expected_status","probe_queue"],一项都没有时
//     为 [])时以它为准,取值即 model.KernelCapability,不认识的值忽略;
//  2. 回 404 时逐项探测:GET /wayfinder/outbounds 不是 404 即有 hot_replace_outbounds;GET /wayfinder/probes 回 2xx
//     即有 probe_queue;/memory 实时流的消息带 rss 即有 memory_rss;expected_status 另以 check 一份带
//     expected_status 的 urltest 配置离线探测;其余能力只认声明;
//  3. 扩展接口的形态:PUT /wayfinder/outbounds,请求体 ports.OutboundReplace,应答 ports.OutboundReplaceResult;
//     GET /wayfinder/probes 原文透传;测速接口(/proxies/{name}/delay、/group/{name}/delay)加查询参数
//     expected=<可接受状态码>,应答可带 status;/memory 的消息在 inuse 之外带 rss(字节)。
//
// 缺少能力时:出站变化改为重新部署,测速排队与 http:// 测速地址返回 not_supported,可接受状态码不下发。
// 能力集按内核文件指纹(大小、修改时间、SHA-256)缓存在内核工作目录的 capabilities.json。
//
// 进程管理(manager.go、deploy.go、supervise.go、caps.go、conflicts.go 等):
//   - 操作串行;启动前查冲突服务(在运行的拒绝启动)与端口;新配置先 check,通过才换上;
//   - 就绪 = 管理接口 /version 能答且 /proxies 里有配置中的全部出站与 endpoint;重启须换成新 PID 才算成功;
//   - 生成或 check 失败时原来的内核照跑;启动后失败就停掉它,改起直连兜底(不接管流量,DNS 入站照常应答);
//   - 崩溃后按 1s、2s、5s、10s、30s 退避自动拉起;启动后不久连续崩溃 3 次改起直连兜底,兜底连续崩溃 3 次进入 failed;
//   - 启动成功即打开开机自启,停止即关闭,运行中的重启与部署不改;
//   - 正常配置起来后删掉换过 FakeIP 地址段而不再使用的缓存文件。
//
// 下发(apply.go):合并 300ms 内的请求;只有出站变化且内核具备 hot_replace_outbounds 时热替换,否则重新部署;
// 重新部署时新生成的配置与运行中的正常配置相同就不重启(手动的 deploy 照旧重启);内核未运行时不下发。
//
// 配置引用的本地文件(kconfig.File,如 routing 随节点变化的名单):部署与热替换都经 GenerateWithFiles 与配置一起生成,
// 在规划、check 与启动之前写进内核工作目录(只接受这个目录里的路径;内容没变的不写;先写同目录临时文件再改名),
// 写不了按生成失败处理。运行中的内核按文件变化自己重新加载,所以只有这些文件变了时配置相同、不重启,只有出站另有
// 变化时照常热替换。预览与诊断导出不写这些文件。
//
// 内核工作目录(ports.Paths.KernelDir,权限 0700)里面板写的文件:config.json(运行中)、config.next.json(候选)、
// config.fallback.json(直连兜底)、capabilities.json 与上面的本地文件,权限 0600;内核自己的缓存文件是 cache.db 或
// cache-fakeip-<摘要>.db。
//
// 测试资源:端口 2210–2219,本包只用测试端口段的 0–4 号(只有 5 个端口的测试端口段也能跑),internal/kconfig 用段里
// 最后 3 个端口,两个包并行时不相撞;网络命名空间前缀 wf-k-。需要真内核的测试经 test/wsl/run.sh 运行
// (WAYFINDER_TEST_KERNEL_BIN 指向内核文件)。TestModuleNodeChangeKeepsKernel 另用系统分配的探测端口(节点变化后:带热替换
// 能力的内核 PID 不变,上游内核重新部署;名单都生效)。
package kernel
