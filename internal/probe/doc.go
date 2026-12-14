// Package probe 测速与故障转移调度。测速本身由内核执行(ports.Clash 的 NodeDelay / GroupDelay),
// 本包负责调度、参数与结果判定:
//
//   - 模块 "probe"(ports.OrderProbe):Provide ports.Prober 与 ports.ConnectivityChecker,启动后台定时测速与故障转移调度;
//   - 额度:所有测速共用一份并发额度与最小发起间隔,按 critical > interactive > background 取名额、同档先来先测,
//     interactive 与 background 合计不占 critical 的保留名额,background 再不占 interactive 的保留名额;
//   - 去重:同一 (内核标签, 地址, 超时, 可接受状态码) 在排队或在测时不再新建,低档排队项遇到高档请求时提档,
//     同步等待者共享结果;
//   - 判定:出错不记结论(保留上一次的结论);状态码不在可接受集合里为 unexpected,内核报失败为 failed,
//     延迟达到阈值为 slow,其余为 ok;内核不具备 expected_status 能力时不判状态码;
//   - 失败复查:正在被某组使用的标签测速失败后延迟以 critical 复查,仍失败才让 urltest 组经 GroupDelay 重新择优、
//     让故障转移组立即判定,手动选择的组不动;
//   - 故障转移:设置里 failover 类型的组按页签优先级切换(Clash.Select),发 model.EventFailoverSwitched,
//     回切前延迟再确认一次;
//   - 内核测速队列:每次请求带上排队所在的档位(ports.DelayParams.Priority);目标内核有 probe_queue 能力时,
//     并发额度不超过内核的 limit、后台档不超过 limit − 1,组测速不另设本面板的截止时间、在测期间不发起别的测速
//     (理由见 kernelqueue.go);
//   - 网络检测:国内测速地址经内核的直连出站、全局测速地址经内核的默认出口(全局组的当前选择,即 route.final)
//     各测一次,按 interactive 排队、共用额度,不记节点结论、不触发复查;同一时刻的同键检测合并为一次,
//     两项都得出内核结论的结果复用 60 秒,内核重启、测速地址或出口变了即不复用;出口展开停在还没有选定成员的组上时
//     (内核刚启动或刚换过出站),这一项带 UnselectedGroup(组名),可达与否照常判定,这样的结果也不复用(见 connectivity.go);
//   - 接口:EpProbesStart(202 受理)、EpProbesQueue、EpProbeSettingsGet / Put、EpConnectivityCheck;
//     登记 settings.SectionProbe 的默认值;
//   - 读取失败如实报错,不给替代数据。
//
// 取值范围:保存测速设置与恢复备份时由 CheckSettings 校验,发起测速时由 checkRequest 与 checkParams(合并后的
// 有效参数)校验;保存节点组(internal/outbound)、前端表单用同一张表。超时上限 30 秒,因为上游内核单节点测速接口按 16 位整数读取超时。
//
//	timeoutMs                               500–30000 毫秒(全局设置、请求、组参数合并后;请求与组里 0 表示沿用)
//	concurrency                             1–32
//	reservedCritical / reservedInteractive  各 0–31,两项之和 ≤ concurrency − 1(后台测速至少留 1 个名额)
//	minIntervalMs                           0–10000 毫秒
//	slowThresholdMs                         1–60000 毫秒
//	recheckDelaySec                         1–3600 秒
//	backgroundIntervalSec                   0(不做后台测速)或 60–86400 秒
//	url / domesticUrl                       带主机名的 http / https 地址,至多 2048 字符;全局设置里必填,请求与组里空表示沿用
//	acceptStatus                            空(任意应答都算通),或以 / 分隔的 NNN、NNN-MMM(100–599,前小后大)
//
// 组的有效参数(请求 > 组 > 全局)不合法时(如恢复备份带进来的组超时 100 毫秒):手动测这个组回 400 并写明原因;
// 后台测速本轮跳过该组并记一条带原因的 warn;故障转移组每到检查间隔记一条带原因的 warn,不测页签、不切换,
// 同时 Latest(组名) 返回 failed 与原因(每次读设置时重算,参数改好即撤掉)。
//
// 测试资源:端口 2240–2249 里测试端口段的 3、4 号(0–2 号归 internal/runtime),网络命名空间前缀 wf-p-。
package probe
