# 安装和维护寻路

本文适用于 x86-64 OpenWrt 主插件。请先阅读[构建与版本说明](../README.md)。下载或自行构建后，使用同一次构建的主包、同名 `.sha256` 文件和 `install.sh`。校验失败请停止安装。

全新安装的主插件已内置手机管理组件。升级、重装、迁移或已有独立管理配置时，安装器会保留原有接入方式。已有独立管理扩展的管理员请先按[管理组件说明](openwrt-remote-product/OWNER.md)处理授权库和待确认操作。严格设备的独立保护设置请按[接入指南](../docs/strict-proxy.md)另行保存。

## 安装后的布局

```
/opt/wayfinder/bin/wayfinder       面板
/opt/wayfinder/bin/kernel          内核(由面板管理,init 不单独起它)
/opt/wayfinder/data/               持久数据;升级不动,卸载默认保留(--purge 才删)
/opt/wayfinder/share/licenses/     许可文件
/opt/wayfinder/share/phone-owner.tar.gz  主包内校验过的手机管理组件
/opt/wayfinder/install.sh          已装版本的安装器(升级、卸载、状态都用它)
/opt/wayfinder/manifest.json       已装版本的包描述
/opt/wayfinder/SHA256SUMS          已装版本的文件清单
/etc/init.d/wayfinder              procd 服务(服务名 wayfinder)
/etc/config/wayfinder              uci 配置(端口等)
/usr/share/luci/menu.d/luci-app-wayfinder.json
/usr/share/rpcd/acl.d/luci-app-wayfinder.json
/www/luci-static/resources/view/wayfinder/main.js
/usr/bin/wayfinder -> /opt/wayfinder/bin/wayfinder
```

## 安装

1. 从可信渠道取得主包和配套文件，在电脑上按实际版本核对 `sha256sum -c wayfinder-<版本>-linux-amd64.tar.gz.sha256` 的结果。
2. 用受信的本地连接把这三个文件放到路由器上一个空目录。若路由器的 Dropbear 只支持旧版 SCP 协议，可使用 `scp -O`。
3. 登录路由器，在该目录中运行安装器。

   ```
   sh install.sh install                 # 自动用同目录里的安装包
   # 或指定安装包、端口：
   sh install.sh install --package wayfinder-<版本>-linux-amd64.tar.gz --port 2026
   ```

   可选参数：`--port N`（面板端口，缺省 2026）、`--force`（把同名的外来 `/opt/wayfinder` 整体挪开再装）、
   `--install-deps`（允许联网装缺少的依赖）、`--migrate-from <旧数据目录>`（首次启动前从旧面板导入数据）。
   安装完成后会打印访问地址 `http://<LAN 地址>:<端口>/`、卸载与升级命令。

### 绑定管理手机

1. 让手机连上家庭 Wi-Fi。用浏览器通过旁路由的局域网 IPv4 地址打开寻路，在首次设置页、登录页或「设置 → 远程管理」选择 **绑定管理手机**。二维码只含定位信息，地址不变就可以一直保留。
2. 在已签名的寻路 App 里点 **扫码绑定**，按提示验证 OpenWrt 管理员身份。只在 App 输入这次验证使用的管理密码。绑定不需要先设置网页面板密码。
3. 首次开启外网管理时，在手机上授权 Cloudflare 并选择域名。确认账户和组织适用免费档，再确认启用和本机权限。完整步骤见[手机远程管理与恢复手册](../docs/remote-management.md)。

管理手机与终端分流分别设置。同一部手机可以同时用于管理和代理上网。安装器只准备局域网验证，不登录 Cloudflare，也不修改域名或隧道。

依赖：面板需要 TUN（`/dev/net/tun` 或 tun 模块）与 nftables（nftables-json）。缺少时安装器会列出 `opkg` / `apk`
的安装命令；默认绝不联网，只有加 `--install-deps` 才自动安装。`ip-full`、`kmod-veth` 仅供诊断，可选。

安装器会先把包解到与 `/opt/wayfinder` 同一分区的暂存目录，核对外层校验、`SHA256SUMS`、包描述与架构，并冒烟（暂存目录里 `bin/wayfinder version` 与包描述一致、`bin/kernel version` 能运行），全部通过才换入；任何一项不过都拒绝，
安装目录、系统文件与服务状态都不变。

装好后怎么接入设备、怎么确认生效与常见的坑，见 [docs/guide.md](../docs/guide.md)。

## 升级与回退

把新版三件套拷到路由器同一目录，运行：

```
sh /opt/wayfinder/install.sh upgrade --package <新版安装包>
```

安装器按 `buildCode` 判断版本。数值更大才属于升级，相同数值须显式指定 `--reinstall`，数值较小须显式指定 `--allow-downgrade`。请按实际要安装的包核对编号和文件摘要。跨设置格式回退前先备好旧版可读取的设置。
升级先独立备份原配置和数据并核实可恢复性。开始事务前须确认 wayfinder 配置无未提交的暂存修改且原开机自启状态可核实；已有暂存或查询状态不明先由维护端处理，安装器不会自动清理。记录服务实际运行与开机自启状态，停服务并确认面板与内核进程均已退出；核实非外来安装的数据原状态，已存在目录完成数据快照后才公布可用，再核实并备份 UCI 配置，换入程序文件，按需逐项备份、更新系统文件（包括移除新版不再包含的旧文件），更新链接并合并 UCI。
正常升级保留数据（`/opt/wayfinder/data`）及已有 UCI 设置，只补缺少的非空默认配置项（已有端口仅显式 `--port` 才覆盖；缺项会补非空默认端口），核实开机自启动作及目标状态；原来未运行的服务保持停止，配置未启用也不启动，需启动时须同时确认启动命令及健康检查，清理前再复核状态。

变更前检查拒绝（未进入事务）与变更后脚本处理的失败必须区分。进入事务后遇到脚本能够捕获并处理的失败，按完整且相符的程序、系统文件记录与已完成备份恢复已触及对象；UCI 只有核实为本轮所属的暂存项才允许提交或撤销，归属不明时不自动覆盖。数据与配置各按独立原态及写意图恢复，原自启和运行状态须确认，未确认完整回退不自动启动不确定版本。退出码 1 可能是变更前拒绝，也可能是成功回退，须结合日志核实实际配置、数据、原运行和自启状态，不代表升级成功，服务健康也不能单独证明数据和配置恢复。
若回退未完全成功或恢复依据不足，退出码 4 表示需要人工处理；保留材料，仅使用经确认完整、仍存在且已核实可恢复的备份，依据日志与现状按已审核的方案处理。意外断电或进程被强制终止等任意中断，并不保证触发或完成自动回退；此处仅说明候选脚本逻辑，不代表真实升级与回退已验收，也不证明已交付的旧包安全。

## 卸载

```
sh /opt/wayfinder/install.sh uninstall            # 删程序、init、LuCI、软链接与防火墙登记;保留 data 与 /etc/config/wayfinder
sh /opt/wayfinder/install.sh uninstall --purge    # 连 data 与 uci 配置一起删
```

默认保留数据与配置，重新安装后数据还在。防火墙 `lan` 区域里本服务登记的 tun 网卡（见「防火墙」）两种卸载都会删掉。

卸载同时停止主插件托管的手机接入服务并关闭其开机自启。`--purge` 的范围是主插件数据和主配置。两种卸载方式都会保留独立管理组件、路由器身份、专用账号及隧道凭据。卸载不会撤销云端资源。永久停用前请按[管理组件说明](openwrt-remote-product/OWNER.md)处理授权和凭据。

## 状态

```
sh /opt/wayfinder/install.sh status
```

打印已装版本与 buildCode、服务状态与 PID、端口、数据目录与其挂载点、健康检查结果。

## LuCI

安装后在 LuCI 的「服务 → Wayfinder（寻路）」（`admin/services/wayfinder`）可以：看服务状态、已装版本与端口，
启动 / 停止 / 重启服务、开关开机自启、在新标签页打开面板，以及修改端口（校验后保存并应用，服务按新端口重启）。
页面上没有检查更新或在线升级的入口。

## 开机顺序与数据盘

面板数据在 `/opt/wayfinder/data`。如果数据盘是单独的分区（不在根文件系统上），安装器会把它的挂载点写进
`/etc/config/wayfinder` 的 `data_mount`。init 脚本 `START=95`，晚于挂载 fstab 的 init；启动前会先确认 `data_mount`
已经挂上（没挂上就调用一次 `block mount`，再在 `mount_wait` 秒内轮询），并确认数据目录的真实路径就在那个挂载上，
否则记日志并放弃启动，绝不把数据写到别的分区。运行目录 `/var/run/wayfinder` 在内存盘上，每次启动前重建。

## 防火墙

透明代理用 auto_redirect 时，内核自己在 fw4 的 input / forward 链里插放行 tun 网卡的规则。用纯 tun（在面板里选 tun，
或 auto_redirect 的规则提交失败、降级为纯 tun）时没有这一步，而 OpenWrt 缺省的 forward 策略是 REJECT:tun 网卡不在任何
防火墙区域时，局域网经旁路由转发进 tun 的流量会被拒绝。所以 init 脚本每次启动服务时，把 tun 网卡（面板设置里透明代理的
网卡名，读不到时用缺省的 `wayfinder0`）登记进防火墙的 `lan` 区域（区域的 `list device`），只在区域配置有变化时重新加载
一次防火墙。面板本身不写任何防火墙规则。

- 本服务加进去的网卡名记在 `/etc/config/wayfinder` 的 `firewall_device`。在面板里改了网卡名后，要到下次启动服务（`/etc/init.d/wayfinder restart` 或重启路由器）才换成新名字、删掉原来登记的；在那之前新名字的网卡不在 `lan` 区域里，
  纯 tun 下局域网经它的转发会被拒绝。
- `lan` 区域里原本就有这个网卡名（你自己加的）时不记下，卸载时也不删。
- 卸载（含 `--purge`）时删掉本服务登记的那一项并重新加载防火墙；升级失败回退时，新版改过这项登记的也一并撤销。
- 防火墙里没有名为 `lan` 的区域时不登记，只在系统日志里记一条（`logread -e wayfinder`）。
- `firewall` 或 `wayfinder` 的 uci 配置里有用 `uci` 命令暂存而未提交的改动（`uci changes` 列得出）时这次不改，
  只记一条日志（卸载时打印警告），免得 `uci commit` 把它们一起提交；提交或 `uci revert` 之后再启动服务即可。
  LuCI 里暂存的改动不在其列（LuCI 另存一处）。

## 时区

面板设置里的时区留空（缺省）时，面板按系统时区算定时任务（订阅每天定点更新、规则集定时更新等）。init 脚本把系统时区（LuCI「系统 → 系统 → 时区」，即 uci 的 `system.@system[0].zonename`，如 `Asia/Shanghai`；LuCI 写入时以空格代替下划线，
init 换回下划线）作为环境变量 `TZ` 交给面板，面板再交给内核。面板内嵌了时区数据，路由器上不用装 zoneinfo。

取不到时区名时不设 `TZ`，面板按 UTC 运行：没有设 `zonename`，或时区只写在 `/etc/TZ` / `system.@system[0].timezone` 里（`CST-8` 这类 POSIX 写法，Go 不认）。改了系统时区并保存应用后，procd 会按新时区换一个面板进程（内核随之重启）；
在命令行里用 `uci` 改的，`/etc/init.d/wayfinder restart` 后生效。

界面上显示的时间与定时任务用同一个时区：面板设置里选了时区就是它，留空时是路由器的系统时区（面板设置的时区一节会写出
当前是哪个）。OpenWrt 出厂的系统时区是 UTC，在国内用时界面上的时间与定时任务都比北京时间慢 8 小时（例如规则集「每天 04:30」
是北京时间 12:30）；在面板设置里选 `Asia/Shanghai`，或在 LuCI 里把系统时区改过来即可。

## 改端口

在 LuCI 页面里改；或在命令行：

```
uci set wayfinder.main.port=<端口>; uci commit wayfinder; /etc/init.d/wayfinder restart
```

安装 / 升级时也可以用 `--port` 指定。

## 升级策略：只接受离线安装包

`--package` 只接受本机上的文件；`http://`、`https://`、`ftp://` 等在线地址一律拒绝，并提示受控的离线办法。
安装后的系统里没有任何自动更新入口（无 cron、uci 里无更新地址、LuCI 无更新按钮）。受控的升级办法：

1. 在电脑上下载新版三件套；
2. 核对 SHA-256:`sha256sum -c wayfinder-<版本>-linux-amd64.tar.gz.sha256`；
3. 用 `scp -O` 拷到路由器数据盘上的同一目录；
4. `sh /opt/wayfinder/install.sh upgrade --package <安装包>`。

## 退出码

| 码 | 含义 |
| --- | --- |
| 0 | 成功 |
| 1 | 失败（没有改动，或已回退到原状）|
| 2 | 用法错误（含在线地址被拒绝）|
| 3 | 安装成功，但迁移没有成功 |
| 4 | 回退失败，需要手动处理 |

每行输出以 `[wayfinder] ` 开头，错误以 `[wayfinder] 错误:` 开头，并同时记一份到 syslog（`logread -e wayfinder-install` 查看）。

## 排错

- 健康检查没通过：`logread -e wayfinder` 看面板日志；确认端口没被别的程序占用，TUN 与 nftables 都在。面板的 debug 与 info
  日志在系统日志里记为 `daemon.info`，warn 与 error 记为 `daemon.err`（面板分别写标准输出与标准错误，procd 按此记级别）；
  日志级别由 `/etc/config/wayfinder` 的 `log_level` 决定（debug / info / warn / error，缺省 info）。
- 升级失败并已回退：系统仍是原版本；按屏幕上打印的原因修好后再试。
- 数据盘没挂上导致不启动：确认该分区在 fstab 里配好，或把 `wayfinder.main.data_mount` 改成正确的挂载点后
  `/etc/init.d/wayfinder restart`。
- 想确认没有任何自动更新入口：`uci show wayfinder` 只应有缺省几项与 `firewall_device`，`/etc/crontabs`、`/etc/rc.local`
  里没有 wayfinder 条目。
- 纯 tun 时局域网设备上不了网：`uci show firewall | grep device` 看 tun 网卡是否在 `lan` 区域里；改过网卡名就
  `/etc/init.d/wayfinder restart`。
