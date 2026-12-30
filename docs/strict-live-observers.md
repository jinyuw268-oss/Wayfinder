# 现场统一检测和同出口主备

现场检测、主备和域名审核默认关闭。本文供管理员在独立的 Linux 环境中核对部署条件。请结合[严格设备检查表](strict-proxy.md#隔离环境验收矩阵)使用。仅看到服务启动或一个目标可达，无法确定终端完整路径。

## 部署边界

- 使用带有观察通道的 `wayfinder-kernel`。主服务只监听精确回环地址，开启 `--strict-network-check-local` 并指定 `--strict-network-fixed-profile`。
- 按需另开 `--strict-field-live`、`--strict-pair-live`。固定配置顶层授权一个主设备 Device 及其 Node，附加单出口设备见[多设备配置](#同一服务检测多台设备)，目标由 TargetID、HTTPS4、DNS、STUN、TLSName、Zone、RootsPEM 明确给出。地址端口使用字面量。ExpectedIPv4 为空时，普通单出口只能做比较。主备必须在本机审核明确的预期公网 IPv4。
- 开启 `--strict-field-live` 时，主设备和 `AdditionalDevices` 中的每台设备都必须显式设置 `"UseAtomicLease": true`。任一项缺失或为 false，主服务会拒绝启动。原子租约和主备都依赖 `/dev/wayfinder-pair`，普通端口白名单不变。首次放行创建租约代次。只有受保护实例、授权和配置相同、原截止仍有效且内核成功比较并原子替换截止，才保留代次。执行器缺失、续租未确认、内核时钟或实例失配时停止放行。
- 单出口固定检测要求每一跳都支持 TCP 和 UDP，且节点类型为 `vless`、`vmess`、`trojan`、`shadowsocks`、`hysteria`、`hysteria2` 或 `tuic`。不能为单跳指定 `network`。包含 SOCKS5 末跳的普通链无法直接使用该检测配置。
- 在本地固定配置中用 `DNS` 指定已授权的 IPv4 地址和端口 53。分别为需要进行 UDP DNS 检测的设备设置 `"EnableDNSUDP": true`。只启用 TCP、没有 UDP 授权或 UDP 无应答时，网络必测项不齐全。不能用 STUN 或其他 DNS 记录补齐。
- 原子租约绑定具体设备和出口。手机检查期间临时实例保持阻断。暂停设备检查结束后仍暂停，恢复需要单独批准。远程换出口或换链若与固定配置不符，预览会被拒绝。需要更换时先由本地管理员在隔离环境重新核对配置和保护条件。
- 各观察角色使用不同的特权进程，私钥只通过本机文件路径提供。不要把配置、设备清单、报告或证书加入仓库。路由器、终端和受控端须校时。
- 观察进程重启会改变进程或套接字身份，应按依赖顺序重启其使用者。先停止原有服务并确认无残留进程，再由管理员清理确属旧服务的残留套接字。不要借此放宽保护或转发规则。

## 隔离场地的前台运行与恢复

现场主机、备用终端、受控出口和测试 WAN 均须与日常网络分离。先从独立管理口或串口验证能在测试 WAN 断开后登录并恢复快照。保留上游针对测试设备的防直连、DNS 和 IPv6 约束。没有带外恢复路径时不要开始。

### 准备独立保护和工具

1. 记录原服务运行状态、开机设置、数据盘挂载点和版本。保存可恢复的系统快照，另备份 UCI、实际数据目录和独立阻断文件。含敏感内容的副本仅由本地管理员保管。若有手机管理扩展，先结束或回滚待确认事务，再按其维护流程暂停入口。
2. 确认 `/etc/init.d/wayfinder-strict` 可执行且 `/etc/rc.d/S18wayfinder-strict` 已正确指向它。该服务开机时从 `/etc/wayfinder-strict.nft` 恢复阻断，文件缺失也可能正常返回。对已登记的测试终端，逐项核对文件和 `nft list table inet wayfinder_strict` 中的 IP、MAC 丢弃规则。独立验证上游保护及重启后阻断。设置环境变量本身不会安装或验证保护。
3. 核对管理员 PATH 中的 `ip`、`nft` 和 `sysctl`。使用支持命名空间、macvlan、策略路由和 `ip -j -n <名称> neigh` 的完整 iproute2。内核须支持 nftables 和 TPROXY。主备另需 `conntrack` 及支持 `--net=/proc/self/fd/3` 的 `nsenter`，程序会从 `/usr/bin`、`/bin`、`/usr/sbin`、`/sbin` 依次查找后者。原版 OpenWrt 24.10.8 x86_64 根文件系统中的 BusyBox ip 不足以完成这些操作，原始镜像还缺 conntrack 和 nsenter。
4. 主备和开启 `UseAtomicLease` 的单出口均需要与实际系统内核、配置和架构匹配的 `wayfinder_pair` 模块。`/dev/wayfinder-pair` 须是归 root 所有、组和其他用户无任何权限的字符设备（模块默认 0600），主设备号 10。程序还会核对 ABI `0x57465001` 和所需能力。不能伪造设备节点、强制加载模块或放宽权限。该模块目前只在 OpenWrt 24.10.8 x86_64、Linux 6.6.144、`vermagic=6.6.144 SMP mod_unload` 的无网卡虚拟机中核验过租约和透明转发。其他内核或架构应单独构建并验收。上述结果不能证明实体主备全过程已通过。

### 停止默认面板并准备目录

默认 `/etc/init.d/wayfinder` 由 procd 监管，按 UCI 端口以 `serve --listen :端口` 启动，不带现场检测、主备或域名审核开关。停止时会查找并终止 `/opt/wayfinder/bin/` 下的进程，包括独立观察端。先从带外管理口停止隔离机的默认面板，确认进程完全退出，独立阻断仍有效，再启动任何观察进程。不要并行运行两个主服务，也不要在观察期间重启默认服务。

- 在原版 OpenWrt 24.10.8 上，`/var` 指向 `tmp`，开机时 `/run` 指向 `/var/run`。观察端和主服务要求观察目录使用不含软链接的绝对路径。用 `readlink -f` 核对目录，所有相关进程使用相同的规范路径。可选用独立的 `/tmp/run/wayfinder-live`。核对 `/run/netns` 和 `/var/run/netns` 指向同一处，不改系统软链接。
- 先核实已有数据盘确已挂载。将 `DATA` 设为 `/opt/wayfinder/data` 指向的实际绝对路径，避免读到空目录或写错分区。显式使用相同的 `--kernel-bin /opt/wayfinder/bin/kernel`。
- 由 root 预置私有运行目录和 `<run>/strict-observers`，权限 0700。每个附加设备使用 `<run>/<Device>/strict-observers`。若启用域名控制台，另在持久数据盘预置 root 所有、权限 0700 的真实目录 `<data>/strict-domain-owner`。不得以软链接代替，已有保护标记不得删除。每个角色的独立配置使用 root 所有、权限 0600 的常规文件和绝对路径。临时运行目录在重启后需重新核实。

## 同一服务检测多台设备

需要多台设备并发时，保留顶层主设备，在同一 JSON 对象内通过 `AdditionalDevices` 数组登记其他设备。总计最多 8 台，整个参数长度上限为 4096 字节。设备和出口都使用本机已登记的标识。

- 所有设备使用顶层指定的同一受控服务。每台设备单独指定 16 位小写十六进制 `Device` 和单出口 `Node`，可引用 `node:<节点 ID>` 或 `chain:<链 ID>`。不要重复填写设备。顶层主设备才可申请主备或使用域名控制台，主备须指向主节点。
- 附加设备按需单独填写 `ExpectedIPv4`、`ExpectedIPv6`、`EnableDNSUDP` 和 `EnableProtectionDrills`。主设备的预期值和开关不会自动继承。启用现场检测时，每台设备都必须另填 `"UseAtomicLease": true`。示例中未填写预期 IPv4，该设备只能比对。IPv6 出口测量需配套 `HTTPS6` 与 `ExpectedIPv6`。按阻断策略验收时，不要设置这两个出口字段。
- 启用 `--strict-field-live` 时，为每台设备分别准备 endpoint、intake、gateway 三个进程和私有配置。主设备各进程使用原 `--run <运行目录>`，附加设备使用 `--run <运行目录>/<Device>`。在每个目录下单独预置 `strict-observers`，演练记录也由对应目录中的独立 drills 进程提供。控制端按同一获准的路由器管理身份核验回执。
- 每台受保护终端应有唯一的网关侧 IP、MAC、终端管理链路源 IP 和 Windows 客户端证书。为不同接收器分配不同的监听地址或端口，并在各终端的管理员配置中分别登记。全部观察进程就绪后再启主服务。某一组缺失、目标不符或身份冲突时，先修复配置，禁止合用其他设备的报告或放宽权限。
- 每台设备分别核对范围、取得自己的交接文件，在对应 Windows 上执行并提交。某台的节点或租约变化后请重新核对该台。若变更导致全局配置版本变化，其他受影响的旧轮次也要重新发起。

## 观察进程

命令格式为 `wayfinder strict-observer --run <运行目录> --kernel-bin <内核绝对路径> <角色> <独立配置文件绝对路径>`，每个角色单独运行。观察端配置使用 JSON。角色字段如下。

| 角色 | 配置和职责 |
| --- | --- |
| controlled | 单独部署在受控出口服务器。指定 Target、Zone、Answer、HTTPS、STUN、DNS、Control、AllowedExits、CertFile、KeyFile、CAFile 和 ClientSHA256。各监听地址限明确指定的 IPv4 和端口。HTTPS、STUN 仅对列出的公网出口响应。将受控子域的 DNS 请求转交给该服务器，需覆盖 UDP 和 TCP。仅为受控名字返回固定 A 记录，无递归。Control 只开放给获准的管理端。证书须覆盖 HTTPS 名称和 ControlName。 |
| endpoint | 路由器独立进程。指定 Device、Target、Control、ControlName、CertFile、KeyFile 和 CAFile。使用管理员指定的固定管理连接核对受控端记录。ClientSHA256 在 controlled 端配置为该客户端叶证书的 SHA-256 小写十六进制摘要。 |
| intake | endpoint 就绪后启动。指定 Device、Target、IP、Intake、CertFile、KeyFile、CAFile 和 ClientSHA256。IP 是获准的终端管理链路源地址。Intake 是管理监听的字面 IPv4 和端口，服务证书必须有对应 IP SAN。ClientSHA256 绑定该终端的独立客户端证书。只允许已经批准的管理链路，不新开普通联网例外。 |
| gateway | endpoint 和 intake 都就绪后启动。指定 Device、Target、IP、MAC、Zone。IP 和 MAC 应为设备在严格网关侧的实际身份。核对专属命名空间和有效邻居状态，结合内核收到的随机域名、来源 IP 和已完成的受保护 DoH 交换识别通路。IPv6Policy 只接受空值或 `"block"`，建议明确设置 `"block"`。 |
| drills | 固定配置 `EnableProtectionDrills` 为 true 时启用。角色参数指向独立演练服务写入的 root 私有记录。Device 和 Seal 绑定当前设备及完整保护配置，At 为 UTC 时间，Fallback、Backup、Dual 各记录对应阻断或核验结论，OutageMillis 记录中断时长。未核实的字段应省略。只使用 24 小时内且绑定一致的记录。日常读取不会开始演练。 |
| pair-review | 在受信交互终端运行。配置 Device 和 ApprovalMinutes，后者限 1 至 1440。核对变更前后完整设备、节点版本、端口、阈值及目标，在终端按提示逐字确认当次操作。拒绝重定向输入或过期确认。 |
| pair-witness | 使用独立核准的固定检测配置、同一路由器运行目录及同一内核绝对路径。要求 `WAYFINDER_STRICT_GUARD=1`。核查进程、命名空间、安装配置、防火墙、DNS 和公网出口，不使用网页回执作为通路证明。 |

网关同时核对宿主和设备命名空间内对该 MAC 生效的 IPv6 丢弃规则，检查挂接点、优先级和前置规则。设置 `"IPv6Policy": "block"` 后，读到规则缺失、顺序不符或不能确认丢弃时会报告不符合。无法读取且没有其他明确反证时保留缺项。未声明策略时，只有实际确认两侧的丢弃规则才报告阻断。终端还要提供默认路由状态以及无路由或受控阻断记录。超时、AAAA 应答或一次访问失败都不足以证明阻断。

观察配置的 Target 与主服务 TargetID 一致。受控 DNS 的 Zone 对应 Windows 的 EndpointHost，需要为该名称提供可信 HTTPS 和指向服务的地址，实际部署可使用已批准的专用 DNS 转发区域。控制及文件接收使用 TLS 1.3 双向认证，需预先使管理员管理链路可达。

## 启动观察进程和主服务

进行现场统一检测时，先在独立受控服务器启动 controlled。每台受测设备分别启动 endpoint、intake、gateway，每个角色单独占用进程，依次确认就绪。启用演练记录时还需 drills。附加设备的观察者使用 `--run <run>/<Device>`。启用主备时，另在主设备运行目录启动独立的 pair-review 和 pair-witness。前者独占受信的规范模式控制终端，按当次提示手工输入确认短语。后者须使用同一已核准的内核路径和独立固定配置，在已验证保护的前提下为该进程设置 `WAYFINDER_STRICT_GUARD=1`。不能用管道、预填输入或后台脚本代替人工核对。

以下是单设备现场检测的主服务前台示例。先确认当前 shell 属于隔离机 root，已按上文完成准备。`PROFILE` 是管理员预先核准的 JSON 文本，最多 4096 字节，不能传文件名，主设备及每台附加设备均须包含 `"UseAtomicLease": true`。命令行参数可能被本机进程看到，不要写入凭据或私钥。`DATA`、`RUN` 和 `PROFILE` 缺少任意一项时，示例会拒绝启动。

```sh
WAYFINDER_STRICT_GUARD=1 /opt/wayfinder/bin/wayfinder serve \
  --listen 127.0.0.1:2026 \
  --data "${DATA:?}" --run "${RUN:?}" \
  --kernel-bin /opt/wayfinder/bin/kernel \
  --strict-gateway-preview --strict-network-check-local \
  --strict-network-fixed-profile "${PROFILE:?}" --strict-field-live
```

保持精确回环监听，仅从受信的本机管理入口访问。主备场次在上例末尾追加 `--strict-pair-live`。域名场次使用主设备的单出口，追加 `--strict-domain-console`。同一设备已要求域名保护时，不得以主备或维护模式替换它。切换场次前先完成相应的本地审核和停机核验。

### 审核单出口域名规则

域名控制台要求真实和有效用户均为 root，独占前台控制终端，启用规范输入模式。终端须是归 root 所有、组和其他用户无任何权限（例如 0600）的 `/dev/pts/<编号>`，串口终端不满足这一条件。核对本次设备、规则差异和将要发送的验证查询后，按屏幕提示输入当次确认短语。域名命令在 `domain>` 中输入。

| 输入 | 操作 |
| --- | --- |
| `edit =one.invalid *example.invalid !safe.example.invalid` | 替换完整规则，依次示意精确域名、仅子域、例外。示例保留域名不能充当真实可达性证据 |
| `revoke` | 撤回本次会话最近一次授权，保留阻断并等待实例停止核验 |
| `rollback` | 申请回滚，按提示重新审核 |
| `disable` | 申请停用，等待独立撤销及停机证据 |
| `recover =one.invalid` | 对有持久保护标记且已阻断的设备重新提交完整规则，示例仅演示语法 |
| `exit` | 退出审核会话，不批准停用，也不会停止主服务 |

审核确认后仍需核对实际安装、受保护 DNS 的匹配拒绝和同轮非匹配对照。设备页只统计当前已核准内核送达的拦截事件，不保存查询原文。若观察者退出、租约丢失、终端被替换或证据缺失，保留阻断，按依赖次序重启相关进程并重新取得证据。

## Windows 同轮操作

1. 在 64 位 Windows 的管理员保护注册表下预置 `HKLM\SOFTWARE\Wayfinder\StrictCheck\Controlled`。EndpointHost、UDPAddress、UDPPort 由管理员指定。可另设 IPv6Address 和 IPv6Port。端口为 DWORD。
2. 在同级 LocalBaseline 下预置 ExpectedGateway、ExpectedDns、IntakeIPv4、IntakePort 和 IntakeClientThumbprint。ExpectedDns 为多字符串。客户端证书位于本机个人证书库，选择器为 40 个大写十六进制字符，客户端私钥不可导出。使用动态登记模式时不预置静态 TargetId，存在的 TargetId 将被作为额外约束。脚本校验完整注册表路径权限。
3. 从本机控制台发起现场检测并下载当次交接文件。保持页面打开并在原始两分钟窗口内使用 Windows PowerShell 或 PowerShell，要求系统和运行时支持 TLS 1.3。首次确认只读取管理员指定接收器的本轮公开元数据，第二次确认才开始 DNS、HTTPS、STUN 和已配置的 IPv6 检测。

```powershell
.\strict-device-check.ps1 -RoundFile .\round.json -ControlledRound -UseLocalBaseline -UseLiveIntake -ReportPath .\terminal.json
```

4. 采集脚本只创建本地新报告，不上传。核对报告后使用已授权的独立管理通道提交原始文件。下例所需客户端证书和目标与登记阶段相同，不从交接文件提取目标。应按终端现有权限执行，不跳过证书或主机校验。

```powershell
$base = Get-ItemProperty -LiteralPath 'HKLM:\SOFTWARE\Wayfinder\StrictCheck\LocalBaseline'
$cert = Get-Item -LiteralPath ("Cert:\LocalMachine\My\" + $base.IntakeClientThumbprint)
$url = 'https://{0}:{1}/v1/terminal' -f $base.IntakeIPv4, $base.IntakePort
Invoke-WebRequest -Uri $url -Method Post -Certificate $cert -InFile .\terminal.json -ContentType application/json -MaximumRedirection 0 -NoProxy
```

该命令示例使用 PowerShell 7。成功接收返回 204。重新读取原轮次才会反映关联情况。普通网页导入仍只在浏览器中解释文件。登记服务不会从终端接收新的探测目标，也不返回服务内部交换凭据。失去已观察的租约、设备或回执后请重新开始一轮。证据读取只查询已有记录，不能延期、重试探测或申请联网。

## 核对范围后启动

本机面板先通过 `GET /strict-devices/{id}/checks` 展示本轮设备、活动节点、检测服务和是否仅比对。确认后，面板使用同一路径的空正文 POST 请求，在 `X-Wayfinder-Review` 请求头中带回本次告知的 `review` 值。该值限同一会话使用一次，最长有效两分钟，不写入交接文件。未启用现场模式时，使用普通 nft 续租的单出口约每 4 秒更换代次，旧审核值和结果会失效。检测轮次的有效时间从成功启动时单独计算。

如果在确认时发生主备切换、设备配置或租约代次变化、服务变更或授权失效，原范围不能启动检测。请刷新设备状态并重新核对。请求超时后请勿重放原请求。仅比对模式不能给出通过结论。

健康检查失败、续租未确认或租约换代会使旧结果失效。同一面板会话读取原轮次或提交原审核值时，服务可用 HTTP 409 说明失效原因。其他会话不会获知具体原因。先在设备页核对阻断和授权，恢复有效保护后重新选择「查看本次检测范围」。暂停或阻断期间，可以查看本地保护读数，不能据此确认网络连通或恢复放行。

## 主备维护

固定配置另外指定 PairDoH 和 PairDoHServerName，PairDoH 与 HTTPS4 应为不同的服务端点。主线路必须是 VLESS Reality，备用线路必须是 Hysteria2，要求同一公网服务器。设备页只发起申请，实际授权由独立终端完成。首次失败立即阻断，阈值仅控制何时尝试备用线路。回切必须依据本机确认或已批准的自动策略。线路变更后旧连接可能要重新建立，统一检测需要新一轮。

为主服务和 pair-witness 提供一致的 `DNS` 和 `EnableDNSUDP`。当前业务线路的 TCP 53 与 UDP 53 分别使用受保护实例的固定通道。UDP 单独建立关联并核对回包来源。两种请求均经设备 DNS 处理和当前线路的指定 DoH 服务，记录可核实的网关 DNS A 应答。仅有 DoH 见证不代替协议实测。目标未授权、UDP 未启用或超时均不判通过。主备下单出口域名规则显示「不适用」。

服务重启、批准失效、节点替换或配置变化后必须重新审核。撤回后保持暂停，恢复设备再提交新申请。退出主备后同样保留暂停，普通出口仍需按常规重新核验。缺少独立观察证据、SOCKS5 UDP 关联归属不明、系统工具输出无法识别或校验超时时，均保持阻断。

## 停机及恢复

先结束现场轮次和待确认事务，记录测试设备阻断状态。用前台中断或针对已核实 PID 的 TERM 停止主服务，确认独立内核已退出，再逆序停止各观察者。逐项核对租约撤销、独立 nft 丢弃规则和上游防直连仍有效。按记录恢复原数据盘、配置、服务启用状态和管理入口。原来已停用的服务保持停用。

如失联，通过独立管理口或串口操作，先隔离测试终端，再恢复同一版本的完整快照，核对独立阻断和数据盘挂载后再恢复原服务。保留待核验的持久标记，按实际状态执行受信恢复。不得清空防火墙、删除保护记录或临时改接日常网络。服务重启不会续用旧授权。只有重新核验指定路径、出口和保护后，才可以恢复受测终端。
